package library

import (
	"context"

	"github.com/jackc/pgx/v5/pgconn"
)

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// countCitations sets how many other judgments cite each judgment, by any of the
// numbers we know it under, counting each citing judgment once. Only judgments
// whose count changed are written. This used to be the database function
// corpus.count_citations.
func countCitations(ctx context.Context, db execer) error {
	_, err := db.Exec(ctx, `WITH names AS (SELECT key, judgment_id FROM corpus.judgment_citations UNION SELECT key, judgment_id FROM corpus.citation_aliases),
		cited AS (SELECT n.judgment_id, count(DISTINCT p.judgment_id) AS times FROM corpus.references r JOIN names n ON n.key = r.cited_key
			JOIN corpus.passages p ON p.id = r.passage_id AND p.current WHERE p.judgment_id <> n.judgment_id GROUP BY 1)
		UPDATE corpus.judgments j SET times_cited = coalesce(c.times, 0) FROM corpus.judgments k LEFT JOIN cited c ON c.judgment_id = k.id
		WHERE j.id = k.id AND j.times_cited <> coalesce(c.times, 0)`)
	return err
}
