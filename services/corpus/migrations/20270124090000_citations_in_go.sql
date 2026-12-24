-- +goose Up
-- Counting how often each judgment is cited is now Go, in
-- services/corpus/internal/library/citations.go, the same single statement run as
-- app_corpus. It needed no rights of its own: the function ran as its caller.
DROP FUNCTION corpus.count_citations();

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION corpus.count_citations() RETURNS void LANGUAGE sql SET search_path = pg_catalog, corpus AS $$
  WITH names AS (SELECT key, judgment_id FROM corpus.judgment_citations UNION SELECT key, judgment_id FROM corpus.citation_aliases),
  cited AS (SELECT n.judgment_id, count(DISTINCT p.judgment_id) AS times FROM corpus.references r JOIN names n ON n.key=r.cited_key
    JOIN corpus.passages p ON p.id=r.passage_id AND p.current WHERE p.judgment_id<>n.judgment_id GROUP BY 1)
  UPDATE corpus.judgments j SET times_cited=coalesce(c.times,0) FROM corpus.judgments k LEFT JOIN cited c ON c.judgment_id=k.id
    WHERE j.id=k.id AND j.times_cited<>coalesce(c.times,0) $$;
-- +goose StatementEnd
GRANT EXECUTE ON FUNCTION corpus.count_citations() TO app_corpus;
