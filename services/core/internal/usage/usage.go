// Package usage is a firm's use of the AI models: the admin's Usage screen and
// the monthly limit.
//
// Who may see what is still decided by the database: only an admin of the firm
// may read its usage rows or change its limit, and core.admin_matters never
// names a matter behind a wall against that admin. A search never finds such a
// matter by its name, because the view gives it none.
//
// Usage is recorded by Record, which runs with no person signed in, and checked
// against the limit by Check, which research reaches through core's API.
package usage

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// PageSize is how many people, and how many matters, one page shows.
const PageSize = 50

// Row is one line of the report. By says which list it belongs to: job,
// person, matter, no-matter for work that belongs to none, or person-found and
// matter-found, which count what matches a search and add up what is not on this
// page.
type Row struct {
	By, Name, Client string
	Restricted       bool
	Calls, Tokens    int64
	More             int64
}

// Query is one request for the report.
type Query struct {
	Month                   time.Time // any day of the month
	People, Matters         string    // searches, as typed
	PeoplePage, MattersPage int       // from 1
}

// Admin says whether the person asking is an active admin of the firm.
func Admin(ctx context.Context, tx pgx.Tx) (bool, error) {
	var yes bool
	err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&yes)
	return yes, err
}

// Report sends each line of one month's report to each. Anyone but an admin
// gets rpcerr.ErrNotFound.
func Report(ctx context.Context, tx pgx.Tx, q Query, each func(Row) error) error {
	if ok, err := Admin(ctx, tx); err != nil {
		return err
	} else if !ok {
		return rpcerr.ErrNotFound
	}
	// Postgres compiles a query it guesses to be costly (JIT); for an earlier
	// version of this one that took 478 ms of 618 in the load test.
	if _, err := tx.Exec(ctx, `SET LOCAL jit = off`); err != nil {
		return err
	}
	first := time.Date(q.Month.Year(), q.Month.Month(), 1, 0, 0, 0, 0, time.UTC)
	peopleFrom, mattersFrom := (max(q.PeoplePage, 1)-1)*PageSize, (max(q.MattersPage, 1)-1)*PageSize
	wholeList := q.Matters == "" && max(q.MattersPage, 1) == 1
	rows, err := tx.Query(ctx, report, first, first.AddDate(0, 1, 0), like(q.People), peopleFrom, like(q.Matters), mattersFrom, wholeList, PageSize)
	if err != nil {
		return err
	}
	var r Row
	_, err = pgx.ForEachRow(rows, []any{&r.By, &r.Name, &r.Client, &r.Restricted, &r.Calls, &r.Tokens, &r.More}, func() error { return each(r) })
	return err
}

// The month adds up first; then each list is ranked, most used first, and cut
// to one page, with a "found" line for the rest. Matters come from
// core.admin_matters, so a walled one has no name and a deleted one no row.
const report = `
WITH u AS (
  SELECT x.job, x.person_id, x.matter_id, x.calls, x.input_tokens + x.output_tokens AS tokens FROM core.usage x
  WHERE x.firm_id = core.my_firm() AND x.day >= $1::date AND x.day < $2::date),
people AS (
  SELECT coalesce(nullif(p.name, ''), p.email) AS name, sum(u.calls)::bigint AS calls, sum(u.tokens)::bigint AS tokens,
    row_number() OVER (ORDER BY sum(u.tokens) DESC, p.id) AS n
  FROM u JOIN core.people p ON p.firm_id = core.my_firm() AND p.id = u.person_id
  WHERE p.name ILIKE $3 OR p.email ILIKE $3 GROUP BY p.firm_id, p.id),
per_matter AS (SELECT u.matter_id, sum(u.calls)::bigint AS calls, sum(u.tokens)::bigint AS tokens FROM u GROUP BY u.matter_id),
matters AS (
  SELECT g.matter_id = '00000000-0000-0000-0000-000000000000' AS none, g.calls, g.tokens, a.name, a.client, a.id IS NULL AS gone, coalesce(a.restricted, false) AS hidden
  FROM per_matter g LEFT JOIN core.admin_matters a ON a.id = g.matter_id),
named AS (
  SELECT m.name, m.client, m.calls, m.tokens, row_number() OVER (ORDER BY m.tokens DESC, m.name, m.client) AS n
  FROM matters m WHERE NOT m.hidden AND NOT m.gone AND (m.name ILIKE $5 OR m.client ILIKE $5))
SELECT 'job', u.job, '', false, sum(u.calls)::bigint, sum(u.tokens)::bigint, 0::bigint FROM u GROUP BY u.job
UNION ALL SELECT 'person', p.name, '', false, p.calls, p.tokens, 0 FROM people p WHERE p.n > $4 AND p.n <= $4 + $8
UNION ALL SELECT 'person-found', '', '', false, coalesce(sum(p.calls) FILTER (WHERE p.n <= $4 OR p.n > $4 + $8), 0)::bigint,
  coalesce(sum(p.tokens) FILTER (WHERE p.n <= $4 OR p.n > $4 + $8), 0)::bigint, count(*) FROM people p
UNION ALL SELECT 'matter', m.name, m.client, false, m.calls, m.tokens, 0 FROM named m WHERE m.n > $6 AND m.n <= $6 + $8
UNION ALL SELECT 'matter-found', '', '', false, coalesce(sum(m.calls) FILTER (WHERE m.n <= $6 OR m.n > $6 + $8), 0)::bigint,
  coalesce(sum(m.tokens) FILTER (WHERE m.n <= $6 OR m.n > $6 + $8), 0)::bigint, count(*) FROM named m
UNION ALL SELECT 'matter', '', '', true, sum(m.calls)::bigint, sum(m.tokens)::bigint, 0 FROM matters m WHERE $7 AND m.hidden HAVING count(*) > 0
UNION ALL SELECT 'matter', '', '', false, sum(m.calls)::bigint, sum(m.tokens)::bigint, 0 FROM matters m WHERE $7 AND m.gone AND NOT m.hidden AND NOT m.none HAVING count(*) > 0
UNION ALL SELECT 'no-matter', '', '', false, m.calls, m.tokens, 0 FROM matters m WHERE $7 AND m.none
ORDER BY 1, 6 DESC, 2`

// ThisMonth is the firm's limit, if it has one, and the tokens used so far this
// month in India. Only an admin may ask.
func ThisMonth(ctx context.Context, tx pgx.Tx, now time.Time) (limit *int64, used int64, err error) {
	start := now.In(india)
	start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	err = tx.QueryRow(ctx, `SELECT f.monthly_tokens, (SELECT coalesce(sum(input_tokens + output_tokens), 0)::bigint FROM core.usage
		WHERE firm_id = core.my_firm() AND day >= $1::date) FROM core.firms f WHERE f.id = core.my_firm()`, start).Scan(&limit, &used)
	return limit, used, err
}

// SetLimit sets the firm's monthly limit, or removes it when tokens is nil, and
// logs it. Anyone but an admin gets rpcerr.ErrNotFound.
func SetLimit(ctx context.Context, tx pgx.Tx, tokens *int64) error {
	if tokens != nil && *tokens <= 0 {
		return rpcerr.ErrInvalid
	}
	done, err := tx.Exec(ctx, `UPDATE core.firms SET monthly_tokens = $1 WHERE id = core.my_firm()`, tokens)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 { // the row rules let only an admin change it
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "usage.limit", map[string]any{"tokens": tokens})
}

var india = time.FixedZone("IST", 5*3600+1800)

// like makes a search into a pattern in which % and _ mean themselves.
func like(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(s))
	return "%" + s + "%"
}

// Check answers rpcerr.ErrOverLimit when the firm has used up its monthly
// limit. Anyone may ask: core.month_use says only the firm's total and limit,
// never whose use it was.
func Check(ctx context.Context, tx pgx.Tx) error {
	var over bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(used >= monthly_tokens, false) FROM core.month_use`).Scan(&over); err != nil {
		return err
	}
	if over {
		return rpcerr.ErrOverLimit
	}
	return nil
}

// Record adds the model gateway's report to the firm's usage, once for each
// report ID. Nobody is signed in, so it runs as core_usage, a role that logs in
// as no one and that core becomes for this transaction only. It may add to the
// usage counts and the list of reports seen, and nothing else. An entry for a
// person who is not of that firm is left out.
func Record(ctx context.Context, tx pgx.Tx, report uuid.UUID, used []byte) error {
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE core_usage`); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `INSERT INTO core.usage_reports (id) VALUES ($1) ON CONFLICT DO NOTHING`, report)
	if err != nil || done.RowsAffected() == 0 {
		return err // seen before: it counts once
	}
	if _, err := tx.Exec(ctx, `DELETE FROM core.usage_reports WHERE at < now() - interval '7 days'`); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO core.usage (day, firm_id, matter_id, person_id, job, model, calls, input_tokens, output_tokens, cached_tokens)
		SELECT (to_timestamp(u.at) AT TIME ZONE 'Asia/Kolkata')::date, u.firm, u.matter, u.person, u.job, u.model, sum(u.calls), sum(u.input), sum(u.output), sum(u.cached)
		FROM jsonb_to_recordset($1::jsonb) u(at bigint, firm uuid, matter uuid, person uuid, job text, model text, calls bigint, input bigint, output bigint, cached bigint)
		JOIN core.person_firms p ON p.firm_id = u.firm AND p.id = u.person GROUP BY 1, 2, 3, 4, 5, 6 ORDER BY 2, 1, 3, 4, 5, 6
		ON CONFLICT (firm_id, day, matter_id, person_id, job, model) DO UPDATE SET calls = usage.calls + EXCLUDED.calls, input_tokens = usage.input_tokens + EXCLUDED.input_tokens,
			output_tokens = usage.output_tokens + EXCLUDED.output_tokens, cached_tokens = usage.cached_tokens + EXCLUDED.cached_tokens`, used)
	return err
}
