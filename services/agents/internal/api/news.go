package api

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// newsSQL is what this person started that has finished, and the missing papers a
// colleague gave. What an automatic look at the matter started is told once, as its
// summary. The row rules leave out every matter this person cannot open.
const newsSQL = `SELECT kind, id, matter_id, title, failed, at, file FROM (
	SELECT 'task' AS kind, t.thread_id AS id, t.matter_id, left(t.body, 200) AS title, t.status = 'failed' AS failed, t.finished_at AS at, NULL::uuid AS file
		FROM agents.tasks t WHERE t.started_by = core.me() AND t.status IN ('answered', 'nothing_found', 'failed')
	UNION ALL SELECT 'table', b.id, b.matter_id, b.title, r.status = 'failed', r.finished_at, NULL
		FROM agents.table_fills r JOIN agents.tables b ON b.id = r.table_id WHERE r.started_by = core.me() AND r.status IN ('done', 'failed')
	UNION ALL SELECT 'contract_review', c.id, c.matter_id, c.file_name, r.status = 'failed', r.finished_at, c.file_id
		FROM agents.contract_runs r JOIN agents.contract_reviews c ON c.id = r.review_id WHERE r.started_by = core.me() AND r.status IN ('done', 'failed')
	UNION ALL SELECT 'draft', d.id, d.matter_id, d.title, r.status = 'failed', r.finished_at, NULL
		FROM agents.draft_runs r JOIN agents.drafts d ON d.id = r.draft_id WHERE r.started_by = core.me() AND r.paragraph_id IS NULL AND r.status IN ('done', 'failed')
	UNION ALL SELECT 'problems', r.id, r.matter_id, '', r.status = 'failed', r.finished_at, NULL
		FROM agents.problem_runs r WHERE r.started_by = core.me() AND r.status IN ('done', 'failed') AND NOT EXISTS (SELECT 1 FROM agents.briefs b WHERE b.problem_run = r.id)
	UNION ALL SELECT 'chronology', r.id, r.matter_id, '', r.status = 'failed', r.finished_at, NULL
		FROM agents.chronology_runs r WHERE r.started_by = core.me() AND r.status IN ('finished', 'failed') AND NOT EXISTS (SELECT 1 FROM agents.briefs b WHERE b.chronology_run = r.id)
	UNION ALL SELECT 'case_summary', b.id, b.matter_id, '', b.status = 'failed', b.finished_at, NULL
		FROM agents.briefs b WHERE b.started_by = core.me() AND b.status IN ('done', 'failed')
	UNION ALL SELECT 'paper', p.id, p.matter_id, p.title, false, p.reviewed_at, p.answered_by
		FROM agents.problems p WHERE p.kind = 'missing_paper' AND p.review = 'accepted' AND p.answered_by IS NOT NULL AND p.reviewed_by <> core.me()
	) n WHERE at > now() - interval '14 days' ORDER BY at DESC, id LIMIT 90`

// mostNews is how many lines the bell shows. More are read, because some are left out.
const mostNews = 30

// heard is news as it is read, with the file it names.
type heard struct {
	News
	file *uuid.UUID
}

func news(ctx context.Context, tx pgx.Tx) (out []heard, seen time.Time, err error) {
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT seen_until FROM agents.waiting_seen), now() - interval '14 days')`).Scan(&seen); err != nil {
		return nil, seen, err
	}
	rows, err := tx.Query(ctx, newsSQL)
	if err != nil {
		return nil, seen, err
	}
	out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (n heard, err error) {
		return n, row.Scan(&n.Kind, &n.Id, &n.MatterId, &n.Title, &n.Failed, &n.At, &n.file)
	})
	return out, seen, err
}

// readable leaves out a line whose file is not read yet or went to the trash. A paper
// is new from the moment its file can be read, not from when it was given. When core
// cannot say, those lines are left out: what waits for a decision must still show.
func (s *server) readable(ctx context.Context, all []heard) []News {
	out, ready := []News{}, map[uuid.UUID]map[string]time.Time{}
	for _, n := range all {
		if n.file != nil {
			files, asked := ready[n.MatterId]
			if !asked {
				var err error
				if files, err = s.usable(ctx, n.MatterId, true); err != nil {
					slog.WarnContext(ctx, "news without files", "matter", n.MatterId, "error", err)
				}
				ready[n.MatterId] = files
			}
			since, ok := files[n.file.String()]
			if !ok {
				continue
			}
			if n.Kind == NewsKindPaper && since.After(n.At) {
				n.At = since
			}
		}
		out = append(out, n.News)
	}
	slices.SortStableFunc(out, func(a, b News) int { return b.At.Compare(a.At) })
	return out[:min(len(out), mostNews)]
}

func (s *server) SeeNews(ctx context.Context, r SeeNewsRequestObject) (SeeNewsResponseObject, error) {
	who := authz.From(ctx)
	return SeeNews204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.waiting_seen AS w (firm_id, person_id, seen_until) VALUES ($1, $2, least($3, now()))
			ON CONFLICT (firm_id, person_id) DO UPDATE SET seen_until = greatest(w.seen_until, excluded.seen_until)`, who.FirmID(), who.PersonID(), r.Body.Until)
		return err
	})
}
