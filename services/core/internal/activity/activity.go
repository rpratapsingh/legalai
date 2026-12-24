// Package activity writes the firm's activity log from Go, in the same
// transaction as the change it records. Core's role may only add rows to the
// log, and only as the person asking: the database refuses anything else.
//
// An entry holds IDs, counts and fixed words, never words from a matter, so the
// log can be shown to an admin who may not read matters. Note refuses any other
// kind of value.
package activity

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Word is a fixed word chosen by our code, such as the kind of work started.
// Never a name, a title or text from a matter.
type Word string

// Note adds one entry for the person asking. matter is nil for firm-wide changes.
func Note(ctx context.Context, tx pgx.Tx, matter *uuid.UUID, action string, detail map[string]any) error {
	for k, v := range detail {
		switch v.(type) {
		case nil, uuid.UUID, *uuid.UUID, int, int64, *int64, bool, Word:
		default:
			return fmt.Errorf("activity: %s holds a %T; only IDs, counts and fixed words may be logged", k, v)
		}
	}
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail) VALUES (core.my_firm(), core.me(), $1, $2, $3)`,
		matter, action, raw)
	return err
}
