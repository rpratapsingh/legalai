package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/agents/internal/relations"
)

// ListPapers is the requisition list. A paper is here only while the file given
// for it is read and in the matter, so a file that fails or goes to the trash
// puts the paper back on the list by itself.
func (s *server) ListPapers(ctx context.Context, request ListPapersRequestObject) (ListPapersResponseObject, error) {
	who := authz.From(ctx)
	out := PaperList{Papers: []Paper{}}
	named := map[uuid.UUID][]relations.Place{}
	var known *relations.Known
	if err := s.DB.Read(ctx, who, func(tx pgx.Tx) error {
		if err := visible(ctx, tx, request.MatterId); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.problem_runs WHERE matter_id=$1)`, request.MatterId).Scan(&out.Looked); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, title, serious, sources, found_by, CASE WHEN review='dismissed' THEN 'not_needed' ELSE 'needed' END, answered_by FROM agents.problems
			WHERE matter_id=$1 AND kind='missing_paper' ORDER BY CASE serious WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END, created_at, id LIMIT 500`, request.MatterId)
		if err != nil {
			return err
		}
		out.Papers, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Paper, err error) {
			var raw []byte
			if err := row.Scan(&p.Id, &p.Title, &p.Priority, &raw, &p.FoundBy, &p.State, &p.FileId); err != nil {
				return p, err
			}
			var at []struct{ PassageID, FileID, Quote string }
			if err := json.Unmarshal(raw, &at); err != nil {
				return p, err
			}
			for _, a := range at {
				named[p.Id] = append(named[p.Id], relations.Place{File: a.FileID, Passage: a.PassageID, Quote: a.Quote})
			}
			p.MayBe = []uuid.UUID{}
			return p, json.Unmarshal(raw, &p.Sources)
		})
		if err != nil {
			return err
		}
		known, err = relations.Know(ctx, tx, request.MatterId)
		return err
	}); err != nil {
		return nil, err
	}
	maybe, ask := map[uuid.UUID][]string{}, false
	for _, p := range out.Papers {
		if p.State == PaperStateNeeded && p.FileId == nil {
			maybe[p.Id] = known.MayBe(p.Title, named[p.Id])
		}
		ask = ask || p.FileId != nil || len(maybe[p.Id]) > 0
	}
	ready, err := s.usable(ctx, request.MatterId, ask)
	if err != nil {
		return nil, err
	}
	for i, p := range out.Papers {
		for _, f := range maybe[p.Id] {
			if _, here := ready[f]; here {
				out.Papers[i].MayBe = append(out.Papers[i].MayBe, uuid.MustParse(f))
			}
		}
		if p.FileId == nil {
			continue
		}
		out.Papers[i].State = PaperStateGiven
		if _, here := ready[p.FileId.String()]; here {
			out.Papers[i].State = PaperStateHere
		}
	}
	return ListPapers200JSONResponse(out), nil
}

// usable asks core which files of the matter can be used now, when it matters, and
// since when.
func (s *server) usable(ctx context.Context, matter uuid.UUID, needed bool) (map[string]time.Time, error) {
	ready := map[string]time.Time{}
	if !needed {
		return ready, nil
	}
	files, err := s.Core.ListReadyFiles(authz.Pass(ctx, authz.From(ctx)), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return nil, err
	}
	for _, f := range files.Files {
		ready[f.Id] = time.UnixMicro(f.ReadyAt)
	}
	return ready, nil
}

// AddPaper puts a paper on the list that a lawyer knows is missing.
func (s *server) AddPaper(ctx context.Context, r AddPaperRequestObject) (AddPaperResponseObject, error) {
	title, bad := text(r.Body.Title, 300)
	if bad != nil || r.Body.Id == uuid.Nil || !r.Body.Priority.Valid() {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return AddPaper204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		done, err := tx.Exec(ctx, `INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by) VALUES ($1,$2,$3,'missing_paper',$4,$5,'[]','lawyer') ON CONFLICT DO NOTHING`,
			r.Body.Id, who.FirmID(), r.MatterId, r.Body.Priority, title)
		if err != nil || done.RowsAffected() == 0 { // sent twice
			return err
		}
		return s.decided(ctx, r.MatterId, "problem", r.Body.Id, "paper_added", nil)
	})
}

// MarkPaper says a paper is here, with its file, is not needed, or is needed
// after all. The file is not looked at: one from elsewhere is never among this
// matter's ready files, so it would never count.
func (s *server) MarkPaper(ctx context.Context, r MarkPaperRequestObject) (MarkPaperResponseObject, error) {
	how, ok := map[MarkPaperJSONBodyState]struct{ review, log string }{
		"needed": {"open", "paper_needed"}, "given": {"accepted", "paper_given"}, "not_needed": {"dismissed", "paper_not_needed"}}[r.Body.State]
	if !ok || (r.Body.State == "given") != (r.Body.FileId != nil) || r.Body.FileId != nil && *r.Body.FileId == uuid.Nil {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return MarkPaper204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE agents.problems SET review=$2, answered_by=$3, reviewed_by=CASE WHEN $2='open' THEN NULL ELSE $4::uuid END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END
			WHERE id=$1 AND kind='missing_paper' RETURNING matter_id`, r.ItemId, how.review, r.Body.FileId, who.PersonID()).Scan(&matter); err != nil {
			return err
		}
		return s.decided(ctx, matter, "problem", r.ItemId, how.log, nil)
	})
}
