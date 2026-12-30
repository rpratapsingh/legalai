package threads

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/research/internal/answer"
)

// latest gives the last turns of a thread, oldest first, each with the main point
// of its answer: the first of its conclusion, or its first. No model sums it up, so
// it says only what was checked.
func latest(ctx context.Context, tx pgx.Tx, matter, thread uuid.UUID) ([]answer.Exchange, error) {
	rows, err := tx.Query(ctx, `SELECT x.body, x.point FROM (
		SELECT q.body, q.asked_at, (SELECT p.body FROM research.paragraphs p WHERE p.question_id = q.id ORDER BY p.section = 'conclusion' DESC, p.ordinal LIMIT 1) AS point
		FROM research.questions q WHERE q.thread_id = $1 AND q.matter_id IS NOT DISTINCT FROM $2 AND q.status = 'answered' ORDER BY q.asked_at DESC LIMIT 3) x
		WHERE x.point IS NOT NULL ORDER BY x.asked_at`, thread, ref(matter))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e answer.Exchange, err error) {
		return e, row.Scan(&e.Question, &e.Answer)
	})
}
