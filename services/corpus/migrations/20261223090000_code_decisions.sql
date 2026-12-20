-- +goose Up
-- Every decision on a row of the criminal codes, or on a rule about older cases.
-- There is no foreign key: a decision is kept when its row leaves the file.
CREATE TABLE corpus.code_decisions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, item_id uuid NOT NULL,
  decision text NOT NULL CHECK (decision IN ('confirmed','rejected','open')), note text NOT NULL DEFAULT '', reviewer text NOT NULL CHECK (reviewer <> ''),
  at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX ON corpus.code_decisions (item_id, id);
GRANT SELECT, INSERT ON corpus.code_decisions TO app_corpus;
-- +goose Down
DROP TABLE corpus.code_decisions;
