package api

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/agents/internal/facts"
)

const factSQL = `SELECT f.id, f.text, f.state, f.sources, f.task_id IS NOT NULL, coalesce(f.saved_by = core.me(), false), f.changed_at,
	EXISTS (SELECT 1 FROM agents.facts_left_out o WHERE o.fact_id = f.id AND o.thread_id = $2) FROM agents.facts f `

func scanFact(row pgx.CollectableRow) (f Fact, err error) {
	return f, row.Scan(&f.Id, &f.Text, &f.State, &f.Sources, &f.FromAgent, &f.Mine, &f.ChangedAt, &f.LeftOut)
}

func (s *server) ListFacts(ctx context.Context, r ListFactsRequestObject) (ListFactsResponseObject, error) {
	out := FactList{Facts: []Fact{}, Most: facts.Most}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, factSQL+`WHERE f.matter_id = $1 ORDER BY f.state, f.created_at, f.id`, r.MatterId, r.Params.ThreadId)
		if err != nil {
			return err
		}
		out.Facts, err = pgx.CollectRows(rows, scanFact)
		return err
	})
	return ListFacts200JSONResponse(out), err
}

// room refuses one fact more than an answer can carry. People who save at the same
// time take turns, so two cannot both take the last place.
func room(ctx context.Context, tx pgx.Tx, matter, but uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('facts'||$1::text, 0))`, matter); err != nil {
		return err
	}
	var saved int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM agents.facts WHERE matter_id=$1 AND state='saved' AND id<>$2`, matter, but).Scan(&saved); err != nil {
		return err
	}
	if saved >= facts.Most {
		return errInvalid
	}
	return nil
}

// compared holds a fact against the saved ones the lawyer has not settled yet. It
// makes a model call, so no transaction may be open. When the model cannot be
// asked, the fact may still be saved, and the lawyer is told it was not checked.
func (s *server) compared(ctx context.Context, matter, id uuid.UUID, words string, settled []SettledFact) (*Fact, bool, error) {
	who := authz.From(ctx)
	var saved []facts.Fact
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) (err error) {
		saved, err = facts.Saved(ctx, tx, matter, nil)
		return err
	}); err != nil {
		return nil, false, err
	}
	saved = slices.DeleteFunc(saved, func(f facts.Fact) bool {
		return f.ID == id || slices.ContainsFunc(settled, func(x SettledFact) bool { return x.FactId == f.ID })
	})
	models := s.Models
	if _, err := s.Core.CheckLimit(authz.Pass(ctx, who), &corepb.CheckLimitRequest{}); err != nil {
		models = nil // our code still compares them
	}
	asking, cancel := context.WithTimeout(usage.Work(usage.With(ctx, who, matter), "fact", id), 20*time.Second)
	defer cancel()
	at, err := facts.Against(asking, models, words, saved)
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil {
		slog.WarnContext(ctx, "a fact was not held against the others")
		return nil, true, nil
	}
	if at < 0 {
		return nil, false, nil
	}
	var against Fact
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, factSQL+`WHERE f.id = $1`, saved[at].ID, nil)
		if err != nil {
			return err
		}
		against, err = pgx.CollectExactlyOneRow(rows, scanFact)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil // a colleague has just deleted it
	}
	return &against, false, err
}

// found looks the passages up under this person's access. Each must be of a file
// of this matter that is ready, so nothing from elsewhere can stand behind a fact.
func (s *server) found(ctx context.Context, matter uuid.UUID, ids *[]uuid.UUID) ([]facts.Source, error) {
	out := []facts.Source{}
	if ids == nil || len(*ids) == 0 {
		return out, nil
	}
	if len(*ids) > 8 {
		return nil, errInvalid
	}
	pass := authz.Pass(ctx, authz.From(ctx))
	ready, err := s.Core.ListReadyFiles(pass, &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return nil, err
	}
	for _, id := range *ids {
		if slices.ContainsFunc(out, func(x facts.Source) bool { return x.PassageID == id.String() }) {
			continue
		}
		r, err := s.Files.GetContext(pass, &spb.GetContextRequest{Id: id.String()})
		if err != nil {
			return nil, err
		}
		// It comes with its neighbours, in the order of the file.
		at := slices.IndexFunc(r.Passages, func(p *spb.Passage) bool { return p.Id == id.String() })
		if at < 0 || !slices.ContainsFunc(ready.Files, func(f *corepb.ReadyFile) bool { return f.Id == r.Passages[at].FileId }) {
			return nil, pgx.ErrNoRows
		}
		p := r.Passages[at]
		out = append(out, facts.Source{PassageID: p.Id, Title: p.FileName, Page: int(p.Page)})
	}
	return out, nil
}

// replaced takes away the saved facts that the lawyer said the new one replaces.
func (s *server) replaced(ctx context.Context, tx pgx.Tx, matter uuid.UUID, settled []SettledFact) error {
	for _, x := range settled {
		if x.How != SettledFactHowReplace {
			continue
		}
		done, err := tx.Exec(ctx, `DELETE FROM agents.facts WHERE id=$1 AND matter_id=$2`, x.FactId, matter)
		if err != nil {
			return err
		}
		if done.RowsAffected() > 0 {
			if err := s.decided(ctx, matter, "fact", x.FactId, "deleted", nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func told(settled *Settled) ([]SettledFact, error) {
	if settled == nil {
		return nil, nil
	}
	for _, x := range *settled {
		if !x.How.Valid() {
			return nil, errInvalid
		}
	}
	return *settled, nil
}

func (s *server) AddFact(ctx context.Context, req AddFactRequestObject) (AddFactResponseObject, error) {
	who := authz.From(ctx)
	saved := false
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, req.MatterId).Scan(&one); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.facts WHERE id=$1 AND matter_id=$2)`, req.Body.Id, req.MatterId).Scan(&saved)
	}); err != nil {
		return nil, err
	}
	words, err := text(req.Body.Text, 500)
	if err != nil || req.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	if saved {
		return AddFact200JSONResponse{Saved: true}, nil // the same request again
	}
	settled, err := told(req.Body.Settled)
	if err != nil {
		return nil, err
	}
	sources, err := s.found(ctx, req.MatterId, req.Body.PassageIds)
	if err != nil {
		return nil, err
	}
	against, unchecked, err := s.compared(ctx, req.MatterId, req.Body.Id, words, settled)
	if err != nil {
		return nil, err
	}
	if against != nil {
		return AddFact200JSONResponse{Against: against}, nil
	}
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := s.replaced(ctx, tx, req.MatterId, settled); err != nil {
			return err
		}
		if err := room(ctx, tx, req.MatterId, req.Body.Id); err != nil {
			return err
		}
		done, err := tx.Exec(ctx, `INSERT INTO agents.facts (id,firm_id,matter_id,text,sources,state,saved_by) VALUES ($1,$2,$3,$4,$5,'saved',$6) ON CONFLICT (id) DO NOTHING`, req.Body.Id, who.FirmID(), req.MatterId, words, sources, who.PersonID())
		if err != nil || done.RowsAffected() == 0 {
			return err
		}
		return s.decided(ctx, req.MatterId, "fact", req.Body.Id, "saved", nil)
	})
	return AddFact200JSONResponse{Saved: true, Unchecked: unchecked}, err
}

// SaveFact changes a fact, or saves one the agent proposed.
func (s *server) SaveFact(ctx context.Context, req SaveFactRequestObject) (SaveFactResponseObject, error) {
	who := authz.From(ctx)
	var matter uuid.UUID
	var proposed bool
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT matter_id, state <> 'saved' FROM agents.facts WHERE id=$1 AND core.can_edit(matter_id)`, req.FactId).Scan(&matter, &proposed)
	}); err != nil {
		return nil, err
	}
	words, err := text(req.Body.Text, 500)
	if err != nil {
		return nil, err
	}
	settled, err := told(req.Body.Settled)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(settled, func(x SettledFact) bool { return x.FactId == req.FactId }) {
		return nil, errInvalid // it cannot replace itself
	}
	against, unchecked, err := s.compared(ctx, matter, req.FactId, words, settled)
	if err != nil {
		return nil, err
	}
	if against != nil {
		return SaveFact200JSONResponse{Against: against}, nil
	}
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := s.replaced(ctx, tx, matter, settled); err != nil {
			return err
		}
		if err := room(ctx, tx, matter, req.FactId); err != nil {
			return err
		}
		done, err := tx.Exec(ctx, `UPDATE agents.facts SET text=$2, state='saved', saved_by=$3, changed_at=now() WHERE id=$1`, req.FactId, words, who.PersonID())
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		how := "edited"
		if proposed {
			how = "saved"
		}
		return s.decided(ctx, matter, "fact", req.FactId, how, nil)
	})
	return SaveFact200JSONResponse{Saved: true, Unchecked: unchecked}, err
}

func (s *server) DeleteFact(ctx context.Context, r DeleteFactRequestObject) (DeleteFactResponseObject, error) {
	return DeleteFact204Response{}, s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `DELETE FROM agents.facts WHERE id=$1 RETURNING matter_id`, r.FactId).Scan(&matter); err != nil {
			return err
		}
		return s.decided(ctx, matter, "fact", r.FactId, "deleted", nil)
	})
}

// LeaveFactOut is each person's own choice, so a viewer may make it too.
func (s *server) LeaveFactOut(ctx context.Context, r LeaveFactOutRequestObject) (LeaveFactOutResponseObject, error) {
	who := authz.From(ctx)
	return LeaveFactOut204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT matter_id FROM agents.facts WHERE id=$1 AND state='saved'`, r.FactId).Scan(&matter); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO agents.facts_left_out (firm_id,matter_id,fact_id,thread_id,person_id) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, who.FirmID(), matter, r.FactId, r.ThreadId, who.PersonID())
		return err
	})
}

func (s *server) UseFactAgain(ctx context.Context, r UseFactAgainRequestObject) (UseFactAgainResponseObject, error) {
	return UseFactAgain204Response{}, s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.facts WHERE id=$1`, r.FactId).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM agents.facts_left_out WHERE fact_id=$1 AND thread_id=$2`, r.FactId, r.ThreadId)
		return err
	})
}
