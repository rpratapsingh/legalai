package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// decided writes a lawyer's decision on the AI's work to the activity log, in the
// same transaction as the decision, so neither is kept without the other. Only
// IDs and short words go there: what kind of thing, which one, what was decided.
func decided(ctx context.Context, tx pgx.Tx, project uuid.UUID, on string, item uuid.UUID, how string, in *uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT core.log_decision($1,$2,$3,$4,$5)`, project, on, item, how, in)
	return err
}

// again names taking a decision back the same way everywhere.
func again(how string) string {
	if how == "open" {
		return "reopened"
	}
	return how
}
