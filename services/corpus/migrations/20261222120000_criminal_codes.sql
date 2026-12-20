-- +goose Up
-- The old and new criminal codes. Only section numbers and our own notes are
-- stored, never the text of an Act.
CREATE TABLE corpus.codes (
  code text PRIMARY KEY, title text NOT NULL, act text NOT NULL,
  source_url text NOT NULL, source_sha256 text NOT NULL, edition text NOT NULL);
-- Which old code a new one replaced, and which cases stay under the old one.
CREATE TABLE corpus.code_changes (
  id uuid PRIMARY KEY, old_code text NOT NULL UNIQUE REFERENCES corpus.codes, new_code text NOT NULL UNIQUE REFERENCES corpus.codes,
  changeover date NOT NULL, rule text NOT NULL CHECK (rule <> ''), rule_source text NOT NULL,
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','rejected')), reviewed_by text NOT NULL DEFAULT '', reviewed_at timestamptz,
  CHECK ((review = 'open') = (reviewed_by = '')), CHECK ((review = 'open') = (reviewed_at IS NULL)));
-- A section, or a part of one where a mapping needs it. sub is '' for the whole section.
CREATE TABLE corpus.provisions (
  id uuid PRIMARY KEY, code text NOT NULL REFERENCES corpus.codes, number text NOT NULL CHECK (number ~ '^[0-9]{1,3}[A-Z]{0,2}$'),
  sub text NOT NULL DEFAULT '', page int NOT NULL CHECK (page > 0), UNIQUE (code, number, sub));
-- One old provision and one new one. Dropped has no new side, and new has no old side.
CREATE TABLE corpus.provision_mappings (
  id uuid PRIMARY KEY, old_id uuid REFERENCES corpus.provisions ON DELETE CASCADE, new_id uuid REFERENCES corpus.provisions ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('same','changed','split','merged','dropped','new')),
  topic text NOT NULL CHECK (topic <> ''), note text NOT NULL DEFAULT '',
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','rejected')), reviewed_by text NOT NULL DEFAULT '', reviewed_at timestamptz,
  CHECK ((review = 'open') = (reviewed_by = '')), CHECK ((review = 'open') = (reviewed_at IS NULL)),
  CHECK ((old_id IS NULL) = (kind = 'new')), CHECK ((new_id IS NULL) = (kind = 'dropped')), CHECK (kind <> 'changed' OR note <> ''));
CREATE INDEX ON corpus.provision_mappings (old_id);
CREATE INDEX ON corpus.provision_mappings (new_id);
GRANT SELECT, INSERT, UPDATE, DELETE ON corpus.codes, corpus.code_changes, corpus.provisions, corpus.provision_mappings TO app_corpus;
-- +goose Down
DROP TABLE corpus.provision_mappings, corpus.provisions, corpus.code_changes, corpus.codes;
