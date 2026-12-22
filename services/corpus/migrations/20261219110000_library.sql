-- +goose Up
-- Public law only. No firm, client or person's data may ever be stored here.
CREATE TABLE corpus.judgments (
  id uuid PRIMARY KEY, source_id text NOT NULL UNIQUE, source_sha256 text NOT NULL, title text NOT NULL,
  court text NOT NULL, decided date NOT NULL, case_number text NOT NULL, outcome text NOT NULL,
  judges text[] NOT NULL, author text NOT NULL, bench_size int NOT NULL CHECK (bench_size >= 0),
  report_page int NOT NULL, held_back text NOT NULL DEFAULT '', loaded_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE corpus.judgment_citations (key text PRIMARY KEY, judgment_id uuid NOT NULL REFERENCES corpus.judgments ON DELETE CASCADE);
-- An old passage is kept when the text is improved, because answers may quote it.
CREATE TABLE corpus.passages (
  id uuid PRIMARY KEY, judgment_id uuid NOT NULL REFERENCES corpus.judgments ON DELETE CASCADE, ordinal int NOT NULL,
  paragraph int NOT NULL, page_from int NOT NULL, page_to int NOT NULL, body text NOT NULL, current boolean NOT NULL DEFAULT true);
CREATE INDEX ON corpus.passages (judgment_id, ordinal) WHERE current;
-- Who cites whom, and where. cited_id stays empty until the cited case is in the library.
CREATE TABLE corpus.references (
  passage_id uuid NOT NULL REFERENCES corpus.passages ON DELETE CASCADE, cited_key text NOT NULL,
  PRIMARY KEY (passage_id, cited_key));
CREATE INDEX ON corpus.references (cited_key);
GRANT SELECT, INSERT, UPDATE ON corpus.judgments, corpus.judgment_citations, corpus.passages TO app_corpus;
GRANT SELECT, INSERT ON corpus.references TO app_corpus;
-- +goose Down
DROP TABLE corpus.references, corpus.passages, corpus.judgment_citations, corpus.judgments;
