-- +goose Up
-- The search schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA search TO app_search;
GRANT USAGE ON SCHEMA search TO search_erase;

-- search.passages
CREATE TABLE search.passages (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    file_name text NOT NULL,
    ordinal integer NOT NULL,
    page integer NOT NULL,
    body text NOT NULL
);

ALTER TABLE ONLY search.passages
    ADD CONSTRAINT passages_pkey PRIMARY KEY (id);

CREATE INDEX passages_file_id_ordinal_idx ON search.passages USING btree (file_id, ordinal);

CREATE INDEX passages_firm_id_matter_id_idx ON search.passages USING btree (firm_id, matter_id);

ALTER TABLE search.passages ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON search.passages FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON search.passages TO search_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON search.passages AS RESTRICTIVE TO search_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON search.passages FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = passages.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = passages.matter_id)))) AND (file_id <> ALL (( SELECT core.trashed_files() AS trashed_files)::uuid[]))));

GRANT SELECT(file_id) ON TABLE search.passages TO search_erase;

GRANT SELECT(firm_id) ON TABLE search.passages TO search_erase;

GRANT SELECT(id) ON TABLE search.passages TO search_erase;

GRANT SELECT(matter_id) ON TABLE search.passages TO search_erase;

GRANT SELECT,INSERT ON TABLE search.passages TO app_search;
GRANT DELETE ON TABLE search.passages TO search_erase;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'search' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS search.%I CASCADE' ELSE 'DROP TABLE IF EXISTS search.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'search' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
