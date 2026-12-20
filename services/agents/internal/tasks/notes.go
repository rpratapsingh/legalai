package tasks

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/verifier"
)

// MostNotes is how many a matter may keep. All of them go into every task, so
// they have to stay few.
const MostNotes = 50

// kept gives the notes that people saved for this matter, for the model.
func kept(ctx context.Context, tx pgx.Tx, project uuid.UUID) (string, error) {
	rows, err := tx.Query(ctx, `SELECT text FROM agents.notes WHERE project_id=$1 AND state='saved' ORDER BY created_at, id LIMIT $2`, project, MostNotes)
	if err != nil {
		return "", err
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(all) == 0 {
		return "", err
	}
	return "Notes the lawyers keep about this matter. They guide the work and are not evidence, so never cite them or present them as proven:\n- " + strings.Join(all, "\n- ") + "\n", nil
}

// proposeNote suggests something to remember. It is not used until a person
// saves it, so a hostile document cannot plant one.
func (a *Activities) proposeNote(ctx context.Context, c call) (outcome, error) {
	out := outcome{text: "It is proposed. It counts only after a lawyer saves it.", summary: "Waits for a lawyer under Memory"}
	return out, a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
		labels, err := given(ctx, tx, c.task)
		if err != nil {
			return err
		}
		text := verifier.Note(c.input.Note, labels, 500)
		if text == "" {
			return wrong("Send one short sentence, without naming a case.")
		}
		var same bool
		var waiting int
		if err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(lower(text)=lower($2)), false), count(*) FILTER (WHERE state='proposed') FROM agents.notes WHERE project_id=$1`, c.project, text).Scan(&same, &waiting); err != nil {
			return err
		}
		if same {
			return wrong("That note is already there.")
		}
		if waiting >= 20 {
			return wrong("Many notes already wait for the lawyer. Do not propose more.")
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents.notes (id,firm_id,project_id,text,state,task_id) VALUES ($1,$2,$3,$4,'proposed',$5)`, uuid.Must(uuid.NewV7()), c.who.FirmID(), c.project, text, c.task)
		return err
	})
}
