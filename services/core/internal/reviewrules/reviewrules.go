// Package reviewrules keeps how a firm wants every answer written.
package reviewrules

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Most is how many a firm may keep. All of them go into every answer.
const Most = 10

type Rule struct {
	ID   uuid.UUID
	Text string
}

// List gives the firm's rules, oldest first.
func List(ctx context.Context, tx pgx.Tx) ([]Rule, error) {
	rows, err := tx.Query(ctx, `SELECT id, text FROM core.review_rules ORDER BY created_at, id LIMIT $1`, Most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Rule])
}
