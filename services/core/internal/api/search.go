package api

import (
	"context"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/lookup"
	"legalai.local/legalai/services/core/internal/activity"
)

// Search finds matters and files by name. The row rules leave out a hidden matter,
// and whatever is in the trash. It reads the main database, so that access taken away a
// moment ago counts.
func (s *server) Search(ctx context.Context, r SearchRequestObject) (SearchResponseObject, error) {
	words, ok := lookup.Patterns(r.Body.Query)
	if !ok {
		return nil, errInvalid
	}
	out := Found{}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.id, p.name, c.name, p.matter_number FROM core.matter_access a
			JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
			WHERE a.person_id = core.me() AND concat_ws(E'\n', p.name, c.name, p.matter_number, p.case_number, p.opposing_party) ILIKE ALL ($1::text[])
			ORDER BY p.created_at DESC, p.id LIMIT 20`, words)
		if err != nil {
			return err
		}
		if out.Matters, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (m FoundMatter, err error) {
			return m, row.Scan(&m.Id, &m.Name, &m.ClientName, &m.MatterNumber)
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT f.id, f.name, coalesce(f.title, ''), p.id, p.name FROM core.matter_access a
			JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id JOIN core.files f ON f.firm_id = p.firm_id AND f.matter_id = p.id
			WHERE a.person_id = core.me() AND f.status = 'ready' AND concat_ws(E'\n', f.name, f.title) ILIKE ALL ($1::text[])
			ORDER BY f.created_at DESC, f.id LIMIT 20`, words)
		if err != nil {
			return err
		}
		out.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f FoundFile, err error) {
			return f, row.Scan(&f.Id, &f.Name, &f.Title, &f.MatterId, &f.MatterName)
		})
		return err
	})
	return Search200JSONResponse(out), err
}

// SignOutEverywhere ends the person's sessions, and with them the keys of the Word
// panel. The row rules reach nobody else's.
func (s *server) SignOutEverywhere(ctx context.Context, _ SignOutEverywhereRequestObject) (SignOutEverywhereResponseObject, error) {
	return SignOutEverywhere204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `DELETE FROM core.sessions WHERE person_id = core.me()`)
		if err != nil {
			return err
		}
		return activity.Note(ctx, tx, nil, "session.ended_everywhere", map[string]any{"sessions": done.RowsAffected()})
	})
}
