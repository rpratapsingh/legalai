package outside

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/people"
)

// Read gives an admin what the firm chose.
func Read(ctx context.Context, tx pgx.Tx) (Settings, error) {
	if err := people.Admin(ctx, tx); err != nil {
		return Settings{}, err
	}
	return settings(ctx, tx)
}

// Choose saves what an admin chose.
func Choose(ctx context.Context, tx pgx.Tx, s Settings) error {
	if err := people.Admin(ctx, tx); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `UPDATE core.firms SET outside_searches = $1, outside_sources = $2 WHERE id = core.my_firm()`, s.On, s.Sources)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "firm.outside_searches", map[string]any{"outside": s.On, "entries": len(s.Sources)})
}

// Kept is a matter kept inside, by name only.
type Kept struct {
	ID           uuid.UUID
	Name, Client string
}

const mostKept = 200

// AllKept lists the matters kept inside, for an admin. One walled from them is left out.
func AllKept(ctx context.Context, tx pgx.Tx) (all []Kept, more bool, err error) {
	rows, err := tx.Query(ctx, `SELECT m.id, m.name, m.client FROM core.matters_kept_inside k JOIN core.admin_matters m ON m.id = k.matter_id
		WHERE k.firm_id = core.my_firm() AND NOT m.restricted ORDER BY m.client, m.name, m.id LIMIT $1`, mostKept+1)
	if err != nil {
		return nil, false, err
	}
	all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (k Kept, err error) { return k, row.Scan(&k.ID, &k.Name, &k.Client) })
	return all[:min(len(all), mostKept)], len(all) > mostKept, err
}

// KeptInside says whether nothing is searched outside for this matter, and whether this
// person may change that back.
func KeptInside(ctx context.Context, tx pgx.Tx, matter uuid.UUID) (on, mayStop bool, err error) {
	return on, mayStop, tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.matters_kept_inside k WHERE k.firm_id = m.firm_id AND k.matter_id = m.id), core.is_owner(m.id) OR core.am_admin()
		FROM core.matters m WHERE m.id = $1`, matter).Scan(&on, &mayStop)
}

// Keep keeps a matter inside. Anyone who can open it may.
func Keep(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	done, err := tx.Exec(ctx, `INSERT INTO core.matters_kept_inside (firm_id, matter_id, person_id) VALUES (core.my_firm(), $1, core.me()) ON CONFLICT DO NOTHING`, matter)
	if err != nil || done.RowsAffected() == 0 {
		return err
	}
	return activity.Note(ctx, tx, &matter, "matter.kept_inside", nil)
}

// StopKeeping lets a matter be searched for outside again. The row rules let only its
// owner or an admin; for anyone else it is not found.
func StopKeeping(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	done, err := tx.Exec(ctx, `DELETE FROM core.matters_kept_inside WHERE firm_id = core.my_firm() AND matter_id = $1`, matter)
	if err != nil {
		return err
	}
	if done.RowsAffected() == 0 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, &matter, "matter.not_kept_inside", nil)
}

// Entry is one search as an admin reads it.
type Entry struct {
	Number                                           int64
	At                                               time.Time
	Who, Matter, Client, Source, Court, Words, State string
	Reason                                           string
	Restricted                                       bool
	Results                                          int
}

const logPage = 50

// Log lists what was sent and held back, newest first. Reading it is itself logged.
func Log(ctx context.Context, tx pgx.Tx, before *int64) (all []Entry, more bool, err error) {
	if err := people.Admin(ctx, tx); err != nil {
		return nil, false, err
	}
	rows, err := tx.Query(ctx, `SELECT number, at, who, matter, client, source, court, words, state, reason, restricted, results FROM core.admin_outside_searches
		WHERE $1::bigint IS NULL OR number < $1 ORDER BY number DESC LIMIT $2`, before, logPage+1)
	if err != nil {
		return nil, false, err
	}
	all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Entry, err error) {
		return e, row.Scan(&e.Number, &e.At, &e.Who, &e.Matter, &e.Client, &e.Source, &e.Court, &e.Words, &e.State, &e.Reason, &e.Restricted, &e.Results)
	})
	if err != nil {
		return nil, false, err
	}
	return all[:min(len(all), logPage)], len(all) > logPage, activity.Use(ctx, tx, nil, "activity.opened", nil)
}
