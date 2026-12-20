-- +goose Up
-- False for a judgment that is kept only so its references can be read. It has
-- no entry in the search index.
ALTER TABLE corpus.judgments ADD COLUMN searchable boolean NOT NULL DEFAULT true;
-- Other reports of the same judgment, such as SCC and AIR, learned from how later
-- judgments cite it. Votes say how many citing judgments agree, and how many do not.
CREATE TABLE corpus.citation_aliases (
  key text PRIMARY KEY, judgment_id uuid NOT NULL REFERENCES corpus.judgments ON DELETE CASCADE,
  votes int NOT NULL CHECK (votes > 0), against int NOT NULL DEFAULT 0);
CREATE INDEX ON corpus.citation_aliases (judgment_id);
-- What a later judgment says happened to an earlier one. found_in holds the
-- sentence. by_id is the judgment that did it, empty when the text does not say.
CREATE TABLE corpus.treatments (
  id uuid PRIMARY KEY, cited_id uuid NOT NULL REFERENCES corpus.judgments ON DELETE CASCADE,
  found_in uuid NOT NULL REFERENCES corpus.passages ON DELETE CASCADE, by_id uuid REFERENCES corpus.judgments ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('overruled','partly_overruled','disapproved','per_incuriam','doubted','referred','superseded','distinguished','followed')),
  sentence text NOT NULL CHECK (sentence <> ''),
  smaller_bench boolean NOT NULL DEFAULT false, -- a smaller bench cannot overrule a larger one, so a lawyer must look
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','rejected')), reviewed_by text NOT NULL DEFAULT '', reviewed_at timestamptz,
  CHECK ((review = 'open') = (reviewed_by = '')));
CREATE INDEX ON corpus.treatments (cited_id);
-- What the last full check covered, so a screen can say so.
CREATE TABLE corpus.citator_runs (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, finished_at timestamptz NOT NULL DEFAULT now(),
  judgments int NOT NULL, latest date NOT NULL, rules int NOT NULL);
GRANT SELECT, INSERT, UPDATE, DELETE ON corpus.citation_aliases, corpus.treatments TO app_corpus;
GRANT SELECT, INSERT ON corpus.citator_runs TO app_corpus;
-- +goose Down
DROP TABLE corpus.citator_runs, corpus.treatments, corpus.citation_aliases;
ALTER TABLE corpus.judgments DROP COLUMN searchable;
