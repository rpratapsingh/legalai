-- +goose Up
-- Every decision a reviewer takes is kept, also one that is undone.
CREATE TABLE corpus.decisions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, treatment_id uuid NOT NULL REFERENCES corpus.treatments ON DELETE CASCADE,
  decision text NOT NULL CHECK (decision IN ('confirmed','rejected','open')), note text NOT NULL DEFAULT '', reviewer text NOT NULL CHECK (reviewer <> ''),
  at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX ON corpus.decisions (treatment_id, id);
GRANT SELECT, INSERT ON corpus.decisions TO app_corpus;
-- How many other judgments cite this one. The check for later treatment keeps it
-- up to date, and the queue shows the most relied on first.
ALTER TABLE corpus.judgments ADD COLUMN times_cited int NOT NULL DEFAULT 0;
-- +goose StatementBegin
CREATE FUNCTION corpus.count_citations() RETURNS void LANGUAGE sql SET search_path = pg_catalog, corpus AS $$
  WITH names AS (SELECT key, judgment_id FROM corpus.judgment_citations UNION SELECT key, judgment_id FROM corpus.citation_aliases),
  cited AS (SELECT n.judgment_id, count(DISTINCT p.judgment_id) AS times FROM corpus.references r JOIN names n ON n.key=r.cited_key
    JOIN corpus.passages p ON p.id=r.passage_id AND p.current WHERE p.judgment_id<>n.judgment_id GROUP BY 1)
  UPDATE corpus.judgments j SET times_cited=coalesce(c.times,0) FROM corpus.judgments k LEFT JOIN cited c ON c.judgment_id=k.id
    WHERE j.id=k.id AND j.times_cited<>coalesce(c.times,0) $$;
-- +goose StatementEnd
GRANT EXECUTE ON FUNCTION corpus.count_citations() TO app_corpus;
SELECT corpus.count_citations();
-- +goose Down
DROP FUNCTION corpus.count_citations();
ALTER TABLE corpus.judgments DROP COLUMN times_cited;
DROP TABLE corpus.decisions;
