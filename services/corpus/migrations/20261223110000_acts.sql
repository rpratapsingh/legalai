-- +goose Up
-- The text of Acts, by date. Public law, the same for everyone. A real Act
-- cannot be stored without its source and the written approval to use it.
CREATE TABLE corpus.acts (
  id uuid PRIMARY KEY, key text NOT NULL UNIQUE, title text NOT NULL, number text NOT NULL DEFAULT '', invented boolean NOT NULL,
  source text NOT NULL CHECK (source <> ''), source_url text NOT NULL, read_on date NOT NULL, checked_until date NOT NULL,
  approved_by text NOT NULL, approved_on date, approval text NOT NULL, loaded_at timestamptz NOT NULL DEFAULT now(),
  CHECK (invented AND title LIKE 'Invented %' OR NOT invented AND approved_by <> '' AND approved_on IS NOT NULL AND approval <> '' AND source_url LIKE 'https://%'));
-- How a section stood from one day until the next version began. A version that
-- was cited is never changed: a correction gets an ID of its own and the old one
-- stays, no longer current.
CREATE TABLE corpus.act_sections (
  id uuid PRIMARY KEY, act_id uuid NOT NULL REFERENCES corpus.acts, number text NOT NULL, position int NOT NULL, heading text NOT NULL,
  starts date NOT NULL, ends date, -- the first day it no longer applied
  state text NOT NULL CHECK (state IN ('in_force','not_yet','struck_down','omitted','renumbered','unknown')),
  changed_by text NOT NULL DEFAULT '', became text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '', current boolean NOT NULL DEFAULT true,
  CHECK (ends > starts), CHECK ((body <> '') = (state IN ('in_force','not_yet'))), CHECK ((became <> '') = (state = 'renumbered')));
CREATE UNIQUE INDEX ON corpus.act_sections (act_id, number, starts) WHERE current;
GRANT SELECT, INSERT, UPDATE ON corpus.acts, corpus.act_sections TO app_corpus;
-- +goose Down
DROP TABLE corpus.act_sections, corpus.acts;
