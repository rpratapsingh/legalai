package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/agents/internal/tasks"
)

func (s *server) ListNotes(ctx context.Context, r ListNotesRequestObject) (ListNotesResponseObject, error) {
	out := NoteList{Notes: []Note{}, Most: tasks.MostNotes}
	who := authz.From(ctx)
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.ProjectId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, text, state, task_id IS NOT NULL, coalesce(saved_by=$2,false), changed_at FROM agents.notes WHERE project_id=$1 ORDER BY state, created_at, id`, r.ProjectId, who.UserID())
		if err != nil {
			return err
		}
		out.Notes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (n Note, err error) {
			return n, row.Scan(&n.Id, &n.Text, &n.State, &n.FromAgent, &n.Mine, &n.ChangedAt)
		})
		return err
	})
	return ListNotes200JSONResponse(out), err
}

// room refuses one note more than a task can carry. People who save at the same
// time take turns, so two cannot both take the last place.
func room(ctx context.Context, tx pgx.Tx, project, but uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('notes'||$1::text, 0))`, project); err != nil {
		return err
	}
	var saved int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM agents.notes WHERE project_id=$1 AND state='saved' AND id<>$2`, project, but).Scan(&saved); err != nil {
		return err
	}
	if saved >= tasks.MostNotes {
		return errInvalid
	}
	return nil
}

func (s *server) AddNote(ctx context.Context, r AddNoteRequestObject) (AddNoteResponseObject, error) {
	who := authz.From(ctx)
	return AddNote204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, r.ProjectId).Scan(&one); err != nil {
			return err
		}
		words, err := text(r.Body.Text, 500)
		if err != nil || r.Body.Id == uuid.Nil {
			return errInvalid
		}
		if err := room(ctx, tx, r.ProjectId, r.Body.Id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents.notes (id,firm_id,project_id,text,state,saved_by) VALUES ($1,$2,$3,$4,'saved',$5) ON CONFLICT (id) DO NOTHING`, r.Body.Id, who.FirmID(), r.ProjectId, words, who.UserID())
		return err
	})
}

// SaveNote changes a note, or saves one the agent proposed.
func (s *server) SaveNote(ctx context.Context, r SaveNoteRequestObject) (SaveNoteResponseObject, error) {
	who := authz.From(ctx)
	return SaveNote204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var project uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT project_id FROM agents.notes WHERE id=$1 AND core.can_edit(project_id)`, r.NoteId).Scan(&project); err != nil {
			return err
		}
		words, err := text(r.Body.Text, 500)
		if err != nil {
			return err
		}
		if err := room(ctx, tx, project, r.NoteId); err != nil {
			return err
		}
		var proposed bool
		if err := tx.QueryRow(ctx, `SELECT state <> 'saved' FROM agents.notes WHERE id=$1`, r.NoteId).Scan(&proposed); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE agents.notes SET text=$2, state='saved', saved_by=$3, changed_at=now() WHERE id=$1`, r.NoteId, words, who.UserID()); err != nil {
			return err
		}
		how := "edited"
		if proposed {
			how = "saved"
		}
		return decided(ctx, tx, project, "note", r.NoteId, how, nil)
	})
}

func (s *server) DeleteNote(ctx context.Context, r DeleteNoteRequestObject) (DeleteNoteResponseObject, error) {
	return DeleteNote204Response{}, s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var project uuid.UUID
		if err := tx.QueryRow(ctx, `DELETE FROM agents.notes WHERE id=$1 RETURNING project_id`, r.NoteId).Scan(&project); err != nil {
			return err
		}
		return decided(ctx, tx, project, "note", r.NoteId, "deleted", nil)
	})
}
