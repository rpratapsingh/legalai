package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/office"
)

// needsYou is a rule a lawyer has not dealt with: an edit to decide, or a result
// that nobody has looked at. A clause that is only nice to have may be missing.
const needsYou = `(r.settled_by IS NULL AND (r.status IN ('failed','stopped','unclear') OR r.status IN ('differs','missing') AND coalesce(e.decision='open', r.status='differs' OR r.required)))`

func (s *server) ListContractReviews(ctx context.Context, r ListContractReviewsRequestObject) (ListContractReviewsResponseObject, error) {
	out := ContractReviewList{}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id=$1 AND person_id=core.me()`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT c.id, c.file_name, c.playbook, c.created_at, count(*), count(*) FILTER (WHERE r.status NOT IN ('queued','reading')), count(*) FILTER (WHERE `+needsYou+`),
			EXISTS (SELECT 1 FROM agents.contract_runs WHERE review_id=c.id AND status='working')
			FROM agents.contract_reviews c JOIN agents.contract_rules r ON r.review_id=c.id LEFT JOIN agents.contract_edits e ON e.rule_id=r.id WHERE c.matter_id=$1 GROUP BY c.id ORDER BY c.created_at DESC LIMIT 200`, r.MatterId)
		if err != nil {
			return err
		}
		out.Reviews, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x ContractReviewSummary, err error) {
			return x, row.Scan(&x.Id, &x.FileName, &x.Playbook, &x.CreatedAt, &x.Rules, &x.Done, &x.Open, &x.Working)
		})
		return err
	})
	return ListContractReviews200JSONResponse(out), err
}

func (s *server) ReviewContract(ctx context.Context, request ReviewContractRequestObject) (ReviewContractResponseObject, error) {
	who, id := authz.From(ctx), request.Body.Id
	// First of all: a matter this person cannot edit is "not found".
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, request.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, errInvalid
	}
	p, err := s.Library.ReadApproved(authz.Pass(ctx, who), &corepb.ReadApprovedRequest{Id: request.Body.PlaybookId.String()})
	if err != nil {
		return nil, err
	}
	if p.Item.Kind != "playbook" || len(p.Rules) == 0 {
		return nil, errInvalid
	}
	files, err := s.files(ctx, request.MatterId, &[]uuid.UUID{request.Body.FileId}, false)
	if err != nil || len(files) != 1 {
		return nil, firstErr(err, errGone)
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: id.String(), MatterId: request.MatterId.String(), Kind: "contract"}); err != nil {
		return nil, err
	}
	f, unread := files[0], []string{}
	for _, n := range f.UnreadPages {
		unread = append(unread, fmt.Sprint(n))
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		made, err := tx.Exec(ctx, `INSERT INTO agents.contract_reviews (id,firm_id,matter_id,file_id,file_name,pages,unread,item_id,version_id,playbook,recipe_version,started_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (id) DO NOTHING`,
			id, who.FirmID(), request.MatterId, f.Id, f.Name, f.Pages, strings.Join(unread, ", "), p.Item.Id, p.Item.VersionId, p.Item.Title, s.Contract.Version, who.PersonID())
		if err != nil {
			return err
		}
		if made.RowsAffected() == 0 { // the same request again, or an ID that is taken
			var one int
			return tx.QueryRow(ctx, `SELECT 1 FROM agents.contract_reviews WHERE id=$1 AND matter_id=$2`, id, request.MatterId).Scan(&one)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.contract_runs (id,firm_id,matter_id,review_id,started_by) VALUES ($1,$2,$3,$1,$4)`, id, who.FirmID(), request.MatterId, who.PersonID()); err != nil {
			return err
		}
		for i, x := range p.Rules {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.contract_rules (id,firm_id,matter_id,review_id,position,topic,want,fallback,never,clause,required,run_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$4)`,
				uuid.New(), who.FirmID(), request.MatterId, id, i+1, x.Topic, x.Position, x.Fallback, x.Never, x.Clause, x.Required); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return ReviewContract202Response{}, s.Jobs.ReviewContract(ctx, id, s.Contract.Limits.Parallel)
}

func (s *server) GetContractReview(ctx context.Context, request GetContractReviewRequestObject) (GetContractReviewResponseObject, error) {
	out := ContractReview{Id: request.ReviewId}
	who := authz.From(ctx)
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT matter_id, file_id, file_name, pages, unread, playbook, created_at, EXISTS (SELECT 1 FROM agents.contract_runs WHERE review_id=c.id AND status='working') FROM agents.contract_reviews c WHERE id=$1`, request.ReviewId).
			Scan(&out.MatterId, &out.FileId, &out.FileName, &out.Pages, &out.Unread, &out.Playbook, &out.CreatedAt, &out.Working); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.id, r.topic, r.want, r.fallback, r.never, r.clause, r.required, r.status, r.within_fallback, r.reason, r.note, r.left_out, r.settled_by IS NOT NULL, `+needsYou+`,
			e.old_text, e.new_text, e.own_text, e.passage_id::text, e.page, e.decision FROM agents.contract_rules r LEFT JOIN agents.contract_edits e ON e.rule_id=r.id WHERE r.review_id=$1 ORDER BY r.position`, request.ReviewId)
		if err != nil {
			return err
		}
		if out.Rules, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x ContractRule, err error) {
			x.Places, x.Decisions = []RulePlace{}, []RuleDecision{}
			var old, new, decision *string
			e := ProposedEdit{}
			err = row.Scan(&x.Id, &x.Topic, &x.Want, &x.Fallback, &x.Never, &x.Clause, &x.Required, &x.Status, &x.WithinFallback, &x.Reason, &x.Note, &x.LeftOut, &x.Settled, &x.NeedsYou, &old, &new, &e.Own, &e.PassageId, &e.Page, &decision)
			if new != nil {
				e.Old, e.New, e.Decision, e.FromPlaybook = *old, *new, ProposedEditDecision(*decision), *new == x.Clause
				x.Edit = &e
			}
			return x, err
		}); err != nil {
			return err
		}
		at := map[uuid.UUID]*ContractRule{}
		for i := range out.Rules {
			at[out.Rules[i].Id] = &out.Rules[i]
			if out.Rules[i].NeedsYou {
				out.Open++
			}
		}
		if rows, err = tx.Query(ctx, `SELECT rule_id, quote, passage_id::text, page, decides FROM agents.contract_quotes WHERE review_id=$1 ORDER BY decides DESC, number`, request.ReviewId); err != nil {
			return err
		}
		var id uuid.UUID
		var p RulePlace
		if _, err := pgx.ForEachRow(rows, []any{&id, &p.Quote, &p.PassageId, &p.Page, &p.Decides}, func() error {
			at[id].Places = append(at[id].Places, p)
			return nil
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT rule_id, action, text, made_by=$2, made_at FROM agents.contract_decisions WHERE review_id=$1 ORDER BY id DESC`, request.ReviewId, who.PersonID()); err != nil {
			return err
		}
		var d RuleDecision
		_, err = pgx.ForEachRow(rows, []any{&id, &d.Action, &d.Text, &d.Mine, &d.At}, func() error { at[id].Decisions = append(at[id].Decisions, d); return nil })
		return err
	})
	return GetContractReview200JSONResponse(out), err
}

func (s *server) ContinueContractReview(ctx context.Context, r ContinueContractReviewRequestObject) (ContinueContractReviewResponseObject, error) {
	who, run := authz.From(ctx), r.Body.Id
	var matter uuid.UUID
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT matter_id FROM agents.contract_reviews WHERE id=$1 AND core.can_edit(matter_id)`, r.ReviewId).Scan(&matter)
	}); err != nil {
		return nil, err
	}
	if run == uuid.Nil || run == r.ReviewId {
		return nil, errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: run.String(), MatterId: matter.String(), Kind: "contract"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		new, err := tx.Exec(ctx, `INSERT INTO agents.contract_runs (id,firm_id,matter_id,review_id,started_by) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, run, who.FirmID(), matter, r.ReviewId, who.PersonID())
		if err != nil {
			return err
		}
		if new.RowsAffected() == 0 {
			var one int
			return tx.QueryRow(ctx, `SELECT 1 FROM agents.contract_runs WHERE id=$1 AND review_id=$2`, run, r.ReviewId).Scan(&one)
		}
		n, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET status='queued', run_id=$2, note='' WHERE review_id=$1 AND status IN ('failed','stopped') AND settled_by IS NULL`, r.ReviewId, run)
		if err == nil && n.RowsAffected() == 0 {
			return errInvalid
		}
		return err
	}); err != nil {
		return nil, err
	}
	return ContinueContractReview202Response{}, s.Jobs.ReviewContract(ctx, run, s.Contract.Limits.Parallel)
}

func (s *server) StopContractReview(ctx context.Context, r StopContractReviewRequestObject) (StopContractReviewResponseObject, error) {
	var working []uuid.UUID
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.contract_reviews WHERE id=$1 AND core.can_edit(matter_id)`, r.ReviewId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM agents.contract_runs WHERE review_id=$1 AND status='working'`, r.ReviewId)
		if err != nil {
			return err
		}
		working, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		return nil, err
	}
	for _, id := range working {
		if err := s.Jobs.StopContract(ctx, id); err != nil {
			return nil, err
		}
	}
	return StopContractReview202Response{}, nil
}

// rule opens a rule this person can decide about, and keeps what they did.
func (s *server) rule(ctx context.Context, id uuid.UUID, do func(tx pgx.Tx, busy, settled bool) (action, words string, err error)) error {
	who := authz.From(ctx)
	return s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter, review uuid.UUID
		var busy, settled bool
		if err := tx.QueryRow(ctx, `SELECT matter_id, review_id, status IN ('queued','reading'), settled_by IS NOT NULL FROM agents.contract_rules WHERE id=$1 AND core.can_edit(matter_id) FOR UPDATE`, id).Scan(&matter, &review, &busy, &settled); err != nil {
			return err
		}
		action, words, err := do(tx, busy, settled)
		if err != nil || action == "" {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO agents.contract_decisions (firm_id,matter_id,review_id,rule_id,action,text,made_by) VALUES ($1,$2,$3,$4,$5,$6,$7)`, who.FirmID(), matter, review, id, action, words, who.PersonID()); err != nil {
			return err
		}
		on := "edit"
		if action == "settled" || action == "unsettled" {
			on = "rule"
		}
		return decided(ctx, tx, matter, on, id, action, &review)
	})
}

func (s *server) SettleContractRule(ctx context.Context, r SettleContractRuleRequestObject) (SettleContractRuleResponseObject, error) {
	return SettleContractRule204Response{}, s.rule(ctx, r.RuleId, func(tx pgx.Tx, busy, settled bool) (string, string, error) {
		if busy {
			return "", "", errInvalid
		}
		if settled == r.Body.Settled {
			return "", "", nil
		}
		if r.Body.Settled {
			_, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET settled_by=$2, settled_at=now() WHERE id=$1`, r.RuleId, authz.From(ctx).PersonID())
			return "settled", "", err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET settled_by=NULL, settled_at=NULL WHERE id=$1`, r.RuleId)
		return "unsettled", "", err
	})
}

func (s *server) DecideContractEdit(ctx context.Context, r DecideContractEditRequestObject) (DecideContractEditResponseObject, error) {
	return DecideContractEdit204Response{}, s.rule(ctx, r.RuleId, func(tx pgx.Tx, _, _ bool) (string, string, error) {
		var old string
		if err := tx.QueryRow(ctx, `SELECT old_text FROM agents.contract_edits WHERE rule_id=$1 FOR UPDATE`, r.RuleId).Scan(&old); err != nil {
			return "", "", err
		}
		words, decision, own := "", "", (*string)(nil)
		switch r.Body.Action {
		case "accepted":
			decision = "accepted"
		case "rejected":
			decision = "rejected"
		case "changed":
			if r.Body.Text == nil {
				return "", "", errInvalid
			}
			w, err := prose(*r.Body.Text, 5000)
			if err != nil || w == old || strings.Contains(w, "[[") {
				return "", "", errInvalid
			}
			words, decision, own = w, "accepted", &w
		case "reopened":
			_, err := tx.Exec(ctx, `UPDATE agents.contract_edits SET decision='open', decided_by=NULL, decided_at=NULL, own_text=NULL WHERE rule_id=$1`, r.RuleId)
			return "reopened", "", err
		default:
			return "", "", errInvalid
		}
		_, err := tx.Exec(ctx, `UPDATE agents.contract_edits SET decision=$2, own_text=$3, decided_by=$4, decided_at=now() WHERE rule_id=$1`, r.RuleId, decision, own, authz.From(ctx).PersonID())
		return string(r.Body.Action), words, err
	})
}

var ruleStates = map[RuleStatus]string{"queued": "Not checked yet", "reading": "Not checked yet", "fits": "Fits", "differs": "Differs", "missing": "Missing", "unclear": "Unclear", "failed": "Not checked", "stopped": "Not checked"}

func (s *server) ExportContractReview(ctx context.Context, r ExportContractReviewRequestObject) (ExportContractReviewResponseObject, error) {
	got, err := s.GetContractReview(ctx, GetContractReviewRequestObject{ReviewId: r.ReviewId})
	if err != nil {
		return nil, err
	}
	c := ContractReview(got.(GetContractReview200JSONResponse))
	body, size, name, err := s.file(ctx, c.MatterId, "contract", &r.ReviewId, string(r.Params.As), func() (office.Report, error) { return contractReport(c), nil })
	if err != nil {
		return nil, err
	}
	return ExportContractReview200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportContractReview200ResponseHeaders{ContentDisposition: &name}}, nil
}

// contractReport lists every rule with its result, and the edits a lawyer accepted.
func contractReport(contract ContractReview) office.Report {
	results := office.Grid{Name: "Results", Head: []string{"Rule", "Result", "What the contract says", "Where it says so", "Review"}, Widths: []int{24, 14, 36, 46, 20}}
	edits := office.Grid{Name: "Accepted edits", Head: []string{"Rule", "Page", "Replace", "With"}, Widths: []int{22, 8, 42, 42}}
	unread := 0
	for _, r := range contract.Rules {
		if r.Status == "queued" || r.Status == "reading" || r.Status == "failed" || r.Status == "stopped" {
			unread++
		}
		state := ruleStates[r.Status]
		if r.WithinFallback {
			state = "Fits what we can accept"
		}
		var places []string
		for _, p := range r.Places {
			places = append(places, fmt.Sprintf("“%s” (page %d)", p.Quote, p.Page))
		}
		review := "Not reviewed"
		switch {
		case r.Edit != nil && r.Edit.Decision == "accepted":
			review = "Edit accepted by a lawyer"
		case r.Edit != nil && r.Edit.Decision == "rejected":
			review = "Edit rejected by a lawyer"
		case r.Settled:
			review = "Settled by a lawyer"
		}
		results.Rows = append(results.Rows, []office.Cell{office.Text(r.Topic + "\nWe want: " + r.Want), office.Text(state), office.Text(strings.TrimSpace(r.Reason + "\n" + r.Note)), office.Text(strings.Join(places, "\n")), office.Text(review)})
		if r.Edit == nil || r.Edit.Decision != "accepted" {
			continue
		}
		words, page, old := r.Edit.New, "", r.Edit.Old
		if r.Edit.Own != nil {
			words = *r.Edit.Own
		}
		if r.Edit.Page != nil {
			page = fmt.Sprint(*r.Edit.Page)
		}
		if old == "" {
			old = "(a new paragraph)"
		}
		edits.Rows = append(edits.Rows, []office.Cell{office.Text(r.Topic), office.Text(page), office.Text(old), office.Text(words)})
	}
	out := office.Report{Title: contract.FileName, Notes: []string{made(), "Held against the playbook " + contract.Playbook + ". The contract itself was not changed."}, Grids: []office.Grid{results}}
	if contract.Unread != "" {
		out.Notes = append(out.Notes, "These pages could not be read: "+contract.Unread+".")
	}
	if unread > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("Not complete: %d rules had not been checked when this was made.", unread))
	}
	if contract.Open > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d rules still need a lawyer.", contract.Open))
	}
	if len(edits.Rows) > 0 {
		out.Grids = append(out.Grids, edits)
	}
	return out
}
