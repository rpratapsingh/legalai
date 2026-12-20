-- +goose Up
-- Which judgments each search index holds in full. A run that stops goes on from
-- here, and a new index can be filled beside the one in use.
CREATE TABLE corpus.indexed (
  index_name text NOT NULL, judgment_id uuid NOT NULL REFERENCES corpus.judgments ON DELETE CASCADE,
  passages int NOT NULL, embedding_model text NOT NULL, done_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (index_name, judgment_id));
GRANT SELECT, INSERT, UPDATE, DELETE ON corpus.indexed TO app_corpus;
-- +goose Down
DROP TABLE corpus.indexed;
