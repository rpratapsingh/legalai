package threads

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/research/internal/answer"
)

// perThread is how many of a named thread's answers are read, the latest ones.
const perThread = 4

// ReadFrom says how many answers were read from a thread the lawyer named.
type ReadFrom struct {
	ID      uuid.UUID `json:"id"`
	Answers int       `json:"answers"`
}

// named reads the threads a lawyer named. One of another matter is not found, also
// when this person can open that matter: nothing crosses from one to the other. A thread
// that read a second matter can be named only where that same matter is read too.
func named(ctx context.Context, tx pgx.Tx, matter, second uuid.UUID, ids []uuid.UUID) ([]answer.Exchange, []ReadFrom, error) {
	from := make([]ReadFrom, len(ids))
	if len(ids) == 0 {
		return nil, from, nil
	}
	var known int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM research.threads WHERE id = ANY ($1) AND matter_id = $2 AND (second_matter_id IS NULL OR second_matter_id = $3)`, ids, matter, second).Scan(&known); err != nil {
		return nil, nil, err
	}
	if known != len(ids) {
		return nil, nil, pgx.ErrNoRows
	}
	for i, id := range ids {
		from[i].ID = id
	}
	rows, err := tx.Query(ctx, `SELECT t.id, x.body, x.answer, x.sources FROM unnest($1::uuid[]) WITH ORDINALITY t(id, place) CROSS JOIN LATERAL (
		SELECT q.body, q.asked_at, string_agg(p.body, E'\n' ORDER BY p.ordinal) AS answer, jsonb_agg(p.sources ORDER BY p.ordinal) AS sources
		FROM research.questions q JOIN research.paragraphs p ON p.question_id = q.id
		WHERE q.thread_id = t.id AND q.matter_id = $2 AND q.status = 'answered' GROUP BY q.id ORDER BY q.asked_at DESC LIMIT $3) x ORDER BY t.place, x.asked_at`, ids, matter, perThread)
	if err != nil {
		return nil, nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e answer.Exchange, err error) {
		var thread uuid.UUID
		var sources [][]Source
		if err := row.Scan(&thread, &e.Question, &e.Answer, &sources); err != nil {
			return e, err
		}
		from[slices.Index(ids, thread)].Answers++
		for _, s := range slices.Concat(sources...) {
			if s.PassageID != "" { // empty once the file was erased
				e.Cited = append(e.Cited, answer.Cited{Kind: answer.Kind(s.Kind), ID: s.PassageID, Matter: s.MatterID})
			}
		}
		return e, nil
	})
	return all, from, err
}
