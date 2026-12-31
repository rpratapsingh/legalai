package modelcalls

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
)

// eraseCalls erases, or counts, the records of a deleted matter, or the words of
// one erased file inside them, also in calls that read it beside another matter. It runs as modelgw_erase (see firmdb.Erase).
func eraseCalls(ctx context.Context, tx pgx.Tx, e firmdb.Erased, passages []string, countOnly bool) (int64, error) {
	var n int64
	if e.File == nil {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM modelgw.model_calls WHERE firm_id = $1 AND (matter_id = $2 OR second_matter_id = $2)`, e.Firm, e.Matter).Scan(&n); err != nil || countOnly {
			return n, err
		}
		_, err := tx.Exec(ctx, `DELETE FROM modelgw.model_calls WHERE firm_id = $1 AND (matter_id = $2 OR second_matter_id = $2)`, e.Firm, e.Matter)
		return n, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM modelgw.model_calls c WHERE c.firm_id = $1 AND (c.matter_id = $2 OR c.second_matter_id = $2) AND c.passages && $3
		AND (c.reply <> '' OR c.turns <> '[]' OR c.reply_calls <> '[]' OR EXISTS (SELECT 1 FROM modelgw.model_call_sources s WHERE s.call_id = c.id AND s.passage_id = ANY ($3) AND s.text <> ''))`,
		e.Firm, e.Matter, passages).Scan(&n); err != nil || countOnly {
		return n, err
	}
	if _, err := tx.Exec(ctx, `UPDATE modelgw.model_call_sources SET text = '', erased = true WHERE firm_id = $1 AND call_id IN (SELECT id FROM modelgw.model_calls WHERE firm_id = $1 AND (matter_id = $2 OR second_matter_id = $2)) AND passage_id = ANY ($3) AND text <> ''`,
		e.Firm, e.Matter, passages); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx, `UPDATE modelgw.model_calls SET reply = '', turns = '[]', reply_calls = '[]', erased = true
		WHERE firm_id = $1 AND (matter_id = $2 OR second_matter_id = $2) AND passages && $3 AND (reply <> '' OR turns <> '[]' OR reply_calls <> '[]' OR NOT erased)`, e.Firm, e.Matter, passages)
	return n, err
}

// Tables are the gateway's tables of a matter. Erasing a matter removes its
// calls, and their sources go with them. A test fails when a table with a
// matter_id is missing here.
var Tables = []string{"model_calls", "model_call_sources"}

// EraseCalls erases, or counts, the gateway's part of a deletion that is being
// erased, as modelgw_erase. It finds nothing for any other deletion.
func EraseCalls(ctx context.Context, db firmdb.Beginner, deletion uuid.UUID, passages []string, countOnly bool) (n int64, err error) {
	_, err = firmdb.Erase(ctx, db, "modelgw_erase", deletion, func(tx pgx.Tx, what firmdb.Erased) error {
		n, err = eraseCalls(ctx, tx, what, passages, countOnly)
		return err
	})
	return n, err
}
