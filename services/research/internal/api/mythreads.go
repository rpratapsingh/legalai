package api

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/lookup"
	"legalai.local/legalai/services/research/internal/threads"
)

func lengthOf(l *Length) (string, bool) {
	if l == nil {
		return string(LengthMedium), true
	}
	return string(*l), *l == LengthShort || *l == LengthMedium || *l == LengthLong
}

// AskLaw asks a question of law outside every matter. The contract has no field for a
// file or another thread, and the database refuses a question that names one.
func (s *server) AskLaw(ctx context.Context, r AskLawRequestObject) (AskLawResponseObject, error) {
	text := strings.TrimSpace(r.Body.Text)
	length, ok := lengthOf(r.Body.Length)
	if !ok || text == "" || utf8.RuneCountInString(text) > 2000 || strings.ContainsRune(text, 0) || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	thread, err := s.threads.Start(ctx, authz.From(ctx), threads.Ask{ID: r.Body.Id, Thread: r.Body.ThreadId, Text: text, LookIn: "law", Length: length, Skill: r.Body.SkillId,
		Confirmed: r.Body.Confirmed != nil && *r.Body.Confirmed})
	return AskLaw202JSONResponse{QuestionId: r.Body.Id, ThreadId: thread}, err
}

// listed is what a list of threads across matters shows. The row rules leave out every
// thread this person cannot open.
const listed = `SELECT t.id, t.matter_id, t.second_matter_id, t.title, p.thread_id IS NOT NULL, coalesce((SELECT max(q.asked_at) FROM research.questions q WHERE q.thread_id = t.id), t.created_at) AS at
	FROM research.threads t LEFT JOIN research.thread_pins p ON p.thread_id = t.id `

func listThreads(ctx context.Context, tx pgx.Tx, rest string, args ...any) ([]ListedThread, error) {
	rows, err := tx.Query(ctx, listed+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t ListedThread, err error) {
		return t, row.Scan(&t.Id, &t.MatterId, &t.SecondMatterId, &t.Title, &t.Pinned, &t.At)
	})
}

// ListMyThreads reads the main database, because a pin is shown right after it is set.
func (s *server) ListMyThreads(ctx context.Context, _ ListMyThreadsRequestObject) (ListMyThreadsResponseObject, error) {
	out := ListedThreads{}
	err := s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) (err error) {
		out.Threads, err = listThreads(ctx, tx, `WHERE t.id IN (SELECT id FROM research.threads WHERE created_by = core.me()
			UNION SELECT thread_id FROM research.questions WHERE asked_by = core.me() UNION SELECT thread_id FROM research.thread_pins)
			ORDER BY p.thread_id IS NOT NULL DESC, at DESC, t.id LIMIT 200`)
		return err
	})
	return ListMyThreads200JSONResponse(out), err
}

// SearchThreads reads the main database, so that access taken away a moment ago counts.
func (s *server) SearchThreads(ctx context.Context, r SearchThreadsRequestObject) (SearchThreadsResponseObject, error) {
	words, ok := lookup.Patterns(r.Body.Query)
	if !ok {
		return nil, errInvalid
	}
	out := ListedThreads{}
	err := s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) (err error) {
		out.Threads, err = listThreads(ctx, tx, `WHERE concat_ws(E'\n', t.title, (SELECT string_agg(q.body, E'\n') FROM research.questions q WHERE q.thread_id = t.id)) ILIKE ALL ($1::text[])
			ORDER BY at DESC, t.id LIMIT 20`, words)
		return err
	})
	return SearchThreads200JSONResponse(out), err
}

func (s *server) PinThread(ctx context.Context, r PinThreadRequestObject) (PinThreadResponseObject, error) {
	who := authz.From(ctx)
	return PinThread204Response{}, s.threads.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM research.threads WHERE id = $1`, r.ThreadId).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO research.thread_pins (thread_id, firm_id, person_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, r.ThreadId, who.FirmID(), who.PersonID())
		return err
	})
}

func (s *server) UnpinThread(ctx context.Context, r UnpinThreadRequestObject) (UnpinThreadResponseObject, error) {
	return UnpinThread204Response{}, s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM research.thread_pins WHERE thread_id = $1`, r.ThreadId)
		return err
	})
}

// DeleteThread reaches only a thread of this person's without a matter: the row rules
// give no right to delete any other. An answer still being written stops by itself.
func (s *server) DeleteThread(ctx context.Context, r DeleteThreadRequestObject) (DeleteThreadResponseObject, error) {
	return DeleteThread204Response{}, s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `DELETE FROM research.threads WHERE id = $1 AND matter_id IS NULL`, r.ThreadId)
		if err == nil && done.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
}
