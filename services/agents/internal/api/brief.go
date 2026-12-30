package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/libs/go/writer"
)

// GetBrief is the matter's dashboard. The summary is the last one finished; the
// state says whether another is being written.
func (s *server) GetBrief(ctx context.Context, req GetBriefRequestObject) (GetBriefResponseObject, error) {
	who := authz.From(ctx)
	out := Brief{State: BriefStateNone, Paragraphs: []BriefParagraph{}, Deadlines: []Deadline{}}
	var given []string // files given for papers that were missing
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := visible(ctx, tx, req.MatterId); err != nil {
			return err
		}
		var state string
		var asked bool
		var started time.Time
		var finished *time.Time
		err := tx.QueryRow(ctx, `SELECT status, asked, created_at, finished_at FROM agents.briefs WHERE matter_id=$1 AND status<>'skipped' ORDER BY created_at DESC LIMIT 1`, req.MatterId).Scan(&state, &asked, &started, &finished)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			out.State, out.Asked, out.StartedAt, out.FinishedAt = BriefState(state), &asked, &started, finished
		}
		var raw []byte
		err = tx.QueryRow(ctx, `SELECT paragraphs, removed, finished_at FROM agents.briefs WHERE matter_id=$1 AND status='done' ORDER BY created_at DESC LIMIT 1`, req.MatterId).Scan(&raw, &out.Removed, &finished)
		if err == nil {
			err = json.Unmarshal(raw, &out.Paragraphs)
			if out.State != BriefStateDone {
				out.FinishedAt = finished // when the summary shown was written
			}
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, kind, day, sentence, file_id, file_name, page, passage_id, review FROM (
			SELECT id, 'date' AS kind, day, sentence, file_id, file_name, page, passage_id, review FROM agents.dates
				WHERE matter_id=$1 AND kind='deadline' AND NOT no_year AND review<>'dismissed' AND day >= (now() AT TIME ZONE 'Asia/Kolkata')::date
			UNION ALL SELECT id, 'time_limit', ends, sentence, file_id, file_name, page, passage_id, review FROM agents.time_limits
				WHERE matter_id=$1 AND ends IS NOT NULL AND review<>'dismissed' AND ends >= (now() AT TIME ZONE 'Asia/Kolkata')::date) d
			ORDER BY day, id LIMIT 5`, req.MatterId)
		if err != nil {
			return err
		}
		if out.Deadlines, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d Deadline, err error) {
			var day time.Time
			err = row.Scan(&d.Id, &d.Kind, &day, &d.Sentence, &d.FileId, &d.FileName, &d.Page, &d.PassageId, &d.Review)
			d.Day.Time = day
			return d, err
		}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind='contradiction' AND review='open'), count(*) FILTER (WHERE kind='missing_paper'), count(*) FILTER (WHERE kind='risk' AND review='open'),
			(SELECT count(*) FROM agents.dates WHERE matter_id=$1 AND review<>'dismissed'), (SELECT count(*) FROM agents.drafts WHERE matter_id=$1), coalesce(array_agg(answered_by::text) FILTER (WHERE answered_by IS NOT NULL), '{}')
			FROM agents.problems WHERE matter_id=$1 AND review<>'dismissed'`, req.MatterId).Scan(&out.Counts.Disagreements, &out.Counts.Missing, &out.Counts.Risks, &out.Counts.Dates, &out.Counts.Drafts, &given)
	})
	if err != nil {
		return nil, err
	}
	// A file in the trash is gone from every source at once, and a paper it was
	// given for is missing again.
	ready, err := s.usable(ctx, req.MatterId, len(out.Paragraphs)+len(given) > 0)
	if err != nil {
		return nil, err
	}
	for _, f := range given {
		if _, here := ready[f]; here {
			out.Counts.Missing--
		}
	}
	out.Paragraphs = slices.DeleteFunc(out.Paragraphs, func(p BriefParagraph) bool {
		gone := slices.ContainsFunc(p.Sources, func(s BriefSource) bool {
			_, here := ready[s.FileId.String()]
			return !here
		})
		if gone {
			out.Hidden++
		}
		return gone
	})
	return GetBrief200JSONResponse(out), nil
}

// AskBrief goes over the matter now, as the lawyer who asked.
func (s *server) AskBrief(ctx context.Context, r AskBriefRequestObject) (AskBriefResponseObject, error) {
	if r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	if err := s.DB.Read(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, r.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), MatterId: r.MatterId.String(), Kind: "brief"}); err != nil {
		return nil, err
	}
	return AskBrief202Response{}, s.Jobs.Brief(ctx, r.MatterId, r.Body.Id)
}

const formRules = `You read a lawyer's description of a new legal matter and fill in its form.
Use only what the description says. Leave a field empty when it does not say it. Do not invent names, courts or numbers.
kind: litigation for a dispute before a court or tribunal, due_diligence for a review of a company or deal, contract for drafting or reviewing contracts, advisory for advice.
ourSide: the side the firm acts for, in one or two words, such as petitioner, respondent, buyer or seller.
practiceAreas: up to five, such as arbitration, banking, employment or real estate.`

const formSchema = `{"type":"object","additionalProperties":false,"required":["name","clientName","kind","opposingParty","court","caseNumber","clientGoal","practiceAreas","ourSide"],
"properties":{"name":{"type":"string"},"clientName":{"type":"string"},"kind":{"type":"string","enum":["litigation","due_diligence","contract","advisory"]},
"opposingParty":{"type":"string"},"court":{"type":"string"},"caseNumber":{"type":"string"},"clientGoal":{"type":"string"},
"practiceAreas":{"type":"array","items":{"type":"string"}},"ourSide":{"type":"string"}}}`

// FillMatterForm proposes a new matter's fields from the lawyer's own words. The
// description is the lawyer's, so it is the only source; the matter does not
// exist yet, so the call is counted for the firm and no matter.
func (s *server) FillMatterForm(ctx context.Context, r FillMatterFormRequestObject) (FillMatterFormResponseObject, error) {
	about := strings.TrimSpace(r.Body.Description)
	if about == "" || len([]rune(about)) > 4000 || strings.ContainsRune(about, 0) {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	if _, err := s.Core.CheckLimit(authz.Pass(ctx, who), &corepb.CheckLimitRequest{}); err != nil {
		return nil, err
	}
	ctx = usage.With(ctx, who, uuid.Nil)
	reply, err := writer.Ask(ctx, s.Models, "bulk_review", formRules, nil, "The lawyer's description:\n"+about, formSchema)
	if err != nil {
		return nil, err
	}
	var f MatterForm
	if err := json.Unmarshal([]byte(reply), &f); err != nil {
		f = MatterForm{}
	}
	f.Description = about
	if !slices.Contains([]MatterFormKind{MatterFormKindLitigation, MatterFormKindDueDiligence, MatterFormKindContract, MatterFormKindAdvisory}, f.Kind) {
		f.Kind = MatterFormKindLitigation
	}
	trim := func(v *string, n int) {
		*v = strings.TrimSpace(*v)
		if r := []rune(*v); len(r) > n {
			*v = string(r[:n])
		}
	}
	for _, x := range []struct {
		v *string
		n int
	}{{&f.Name, 200}, {&f.ClientName, 200}, {&f.OpposingParty, 200}, {&f.Court, 200}, {&f.CaseNumber, 100}, {&f.ClientGoal, 1000}, {&f.OurSide, 100}} {
		trim(x.v, x.n)
	}
	// Names, courts and numbers only as the lawyer wrote them: our code drops one
	// the description does not contain.
	for _, v := range []*string{&f.ClientName, &f.OpposingParty, &f.Court, &f.CaseNumber} {
		if !strings.Contains(strings.ToLower(about), strings.ToLower(*v)) {
			*v = ""
		}
	}
	areas := []string{}
	for _, a := range f.PracticeAreas {
		trim(&a, 60)
		if a != "" && len(areas) < 5 {
			areas = append(areas, a)
		}
	}
	f.PracticeAreas = areas
	return FillMatterForm200JSONResponse(f), nil
}
