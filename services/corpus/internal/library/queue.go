package library

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
)

// Entry is one thing for a reviewer to decide.
type Entry struct {
	Later
	State      string
	Of         Brief // the judgment it happened to
	TimesCited int
}

type Decision struct {
	Decision, Note, Reviewer string
	At                       time.Time
}

// Queue lists entries in one state, those about the most cited judgments first,
// and counts every state.
func (l *Library) Queue(ctx context.Context, state string, limit int) ([]Entry, map[string]int, error) {
	rows, err := l.DB.Query(ctx, `SELECT t.id FROM corpus.treatments t JOIN corpus.judgments j ON j.id=t.cited_id WHERE t.review=$1 AND t.kind=ANY($2)
		ORDER BY j.times_cited DESC, t.cited_id, t.id LIMIT $3`, state, negative, limit)
	if err != nil {
		return nil, nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, nil, err
	}
	out := make([]Entry, 0, len(ids))
	found, err := l.entries(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		out = append(out, found[id])
	}
	rows, err = l.DB.Query(ctx, `SELECT review, count(*) FROM corpus.treatments WHERE kind=ANY($1) GROUP BY 1`, negative)
	if err != nil {
		return nil, nil, err
	}
	counts, name, n := map[string]int{}, "", 0
	_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error { counts[name] = n; return nil })
	return out, counts, err
}

func (l *Library) entries(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Entry, error) {
	found, err := l.later(ctx, `t.id=ANY($1)`, len(ids)+1, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Entry{}
	for _, x := range found {
		out[x.ID] = Entry{Later: x}
	}
	rows, err := l.DB.Query(ctx, `SELECT t.id, t.review, j.times_cited, j.id, j.title, ARRAY(SELECT key FROM corpus.judgment_citations c WHERE c.judgment_id=j.id ORDER BY key), j.decided, j.bench_size
		FROM corpus.treatments t JOIN corpus.judgments j ON j.id=t.cited_id WHERE t.id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var e Entry
	_, err = pgx.ForEachRow(rows, []any{&id, &e.State, &e.TimesCited, &e.Of.ID, &e.Of.Title, &e.Of.Citations, &e.Of.Decided, &e.Of.Bench}, func() error {
		x := out[id]
		x.State, x.TimesCited, x.Of = e.State, e.TimesCited, e.Of
		out[id] = x
		return nil
	})
	return out, err
}

// Open gives one entry with the text around its sentence and what was decided before.
func (l *Library) Open(ctx context.Context, id uuid.UUID) (e Entry, around []*cpb.Passage, history []Decision, err error) {
	found, err := l.entries(ctx, []uuid.UUID{id})
	if err != nil {
		return e, nil, nil, err
	}
	e, ok := found[id]
	if !ok {
		return e, nil, nil, ErrNotFound
	}
	near, err := l.around(ctx, e.Passage)
	if err != nil {
		return e, nil, nil, err
	}
	if around, err = l.Passages(ctx, near); err != nil {
		return e, nil, nil, err
	}
	rows, err := l.DB.Query(ctx, `SELECT decision, note, reviewer, at FROM corpus.decisions WHERE treatment_id=$1 ORDER BY id DESC LIMIT 50`, id)
	if err != nil {
		return e, nil, nil, err
	}
	history, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Decision])
	return e, around, history, err
}

// Decide records what a reviewer decided. "open" takes a decision back. All of
// them are kept.
func (l *Library) Decide(ctx context.Context, id uuid.UUID, decision, note, who string) error {
	if err := sound(decision, who); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `UPDATE corpus.treatments SET review=$2, reviewed_by=CASE WHEN $2='open' THEN '' ELSE $3 END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1`, id, decision, who)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `INSERT INTO corpus.decisions (treatment_id,decision,note,reviewer) VALUES ($1,$2,$3,$4)`, id, decision, note, who)
		return err
	})
}

func sound(decision, who string) error {
	if strings.TrimSpace(who) == "" {
		return errors.New("library: say who reviewed it")
	}
	if decision != "confirmed" && decision != "rejected" && decision != "open" {
		return errors.New("library: decide confirmed, rejected or open")
	}
	return nil
}
