-- +goose Up
-- The modelgw schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA modelgw TO app_modelgw;
GRANT USAGE ON SCHEMA modelgw TO modelgw_record;
GRANT USAGE ON SCHEMA modelgw TO modelgw_erase;

-- modelgw.keep_record()
CREATE FUNCTION modelgw.keep_record() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'modelgw'
    AS $$
BEGIN
  IF current_user <> 'modelgw_record' THEN RETURN NEW; END IF; -- erasing, migrations and tests
  IF NOT modelgw.started_here(NEW.call_id, NEW.firm_id, NEW.matter_id) THEN
    RAISE EXCEPTION 'a record gets its sources when it starts' USING ERRCODE = '42501';
  END IF;
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION modelgw.keep_record() FROM PUBLIC;

-- modelgw.started_here()
CREATE FUNCTION modelgw.started_here(p_call uuid, p_firm uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'modelgw'
    AS $$
  SELECT EXISTS (SELECT 1 FROM modelgw.model_calls c WHERE c.id = p_call AND c.outcome = 'running' AND c.firm_id = p_firm AND c.matter_id = p_matter
    AND c.xmin::text::bigint = pg_current_xact_id()::text::bigint % 4294967296) $$;


SET default_tablespace = '';

SET default_table_access_method = heap;

REVOKE ALL ON FUNCTION modelgw.started_here(p_call uuid, p_firm uuid, p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION modelgw.started_here(p_call uuid, p_firm uuid, p_matter uuid) TO modelgw_record;

-- modelgw.model_calls
CREATE TABLE modelgw.model_calls (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    person_id uuid NOT NULL,
    at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    kind text NOT NULL,
    work text DEFAULT ''::text NOT NULL,
    reference text DEFAULT ''::text NOT NULL,
    job text NOT NULL,
    provider text NOT NULL,
    model text NOT NULL,
    settings jsonb NOT NULL,
    instructions text DEFAULT ''::text NOT NULL,
    tools jsonb DEFAULT '[]'::jsonb NOT NULL,
    json_schema text DEFAULT ''::text NOT NULL,
    turns jsonb DEFAULT '[]'::jsonb NOT NULL,
    passages text[] DEFAULT '{}'::text[] NOT NULL,
    prompt_sha256 text DEFAULT ''::text NOT NULL,
    reply text DEFAULT ''::text NOT NULL,
    reply_calls jsonb DEFAULT '[]'::jsonb NOT NULL,
    input_tokens bigint DEFAULT 0 NOT NULL,
    output_tokens bigint DEFAULT 0 NOT NULL,
    cached_tokens bigint DEFAULT 0 NOT NULL,
    ms bigint DEFAULT 0 NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    outcome text DEFAULT 'running'::text NOT NULL,
    erased boolean DEFAULT false NOT NULL,
    CONSTRAINT model_calls_kind_check CHECK ((kind = ANY (ARRAY['generate'::text, 'embed'::text]))),
    CONSTRAINT model_calls_outcome_check CHECK ((outcome = ANY (ARRAY['running'::text, 'ok'::text, 'failed'::text, 'declined'::text, 'cut_short'::text]))),
    CONSTRAINT model_calls_reference_check CHECK ((reference ~ '^([0-9a-f]{32})?$'::text)),
    CONSTRAINT model_calls_work_check CHECK ((work ~ '^([a-z_]{1,20}:[0-9a-f-]{36}(/[a-z0-9_-]{1,40})?)?$'::text))
);

ALTER TABLE ONLY modelgw.model_calls
    ADD CONSTRAINT model_calls_pkey PRIMARY KEY (id);

CREATE INDEX model_calls_firm_id_matter_id_id_idx ON modelgw.model_calls USING btree (firm_id, matter_id, id DESC);

CREATE INDEX model_calls_firm_id_matter_id_work_id_idx ON modelgw.model_calls USING btree (firm_id, matter_id, work, id DESC);

CREATE INDEX model_calls_passages_idx ON modelgw.model_calls USING gin (passages);

ALTER TABLE modelgw.model_calls ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON modelgw.model_calls TO modelgw_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON modelgw.model_calls AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY readers ON modelgw.model_calls FOR SELECT TO app_modelgw USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = model_calls.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = model_calls.matter_id) AND (a.role = ANY (ARRAY['owner'::text, 'editor'::text])))))));

CREATE POLICY record_finish ON modelgw.model_calls FOR UPDATE TO modelgw_record USING ((outcome = 'running'::text)) WITH CHECK (true);

CREATE POLICY record_read ON modelgw.model_calls FOR SELECT TO modelgw_record USING (true);

CREATE POLICY record_start ON modelgw.model_calls FOR INSERT TO modelgw_record WITH CHECK (true);

GRANT UPDATE(attempts) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(cached_tokens) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(erased) ON TABLE modelgw.model_calls TO modelgw_erase;

GRANT INSERT(firm_id) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT SELECT(id),INSERT(id) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(input_tokens) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(instructions) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(job) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(json_schema) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(kind) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(matter_id) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT SELECT(model),INSERT(model),UPDATE(model) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(ms) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT SELECT(outcome),UPDATE(outcome) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(output_tokens) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(passages) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(person_id) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(prompt_sha256) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(provider) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(reference) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT UPDATE(reply) ON TABLE modelgw.model_calls TO modelgw_record;
GRANT UPDATE(reply) ON TABLE modelgw.model_calls TO modelgw_erase;

GRANT UPDATE(reply_calls) ON TABLE modelgw.model_calls TO modelgw_record;
GRANT UPDATE(reply_calls) ON TABLE modelgw.model_calls TO modelgw_erase;

GRANT INSERT(settings) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(tools) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT INSERT(turns) ON TABLE modelgw.model_calls TO modelgw_record;
GRANT UPDATE(turns) ON TABLE modelgw.model_calls TO modelgw_erase;

GRANT INSERT(work) ON TABLE modelgw.model_calls TO modelgw_record;

GRANT SELECT ON TABLE modelgw.model_calls TO app_modelgw;
GRANT SELECT,DELETE ON TABLE modelgw.model_calls TO modelgw_erase;

-- modelgw.model_call_sources
CREATE TABLE modelgw.model_call_sources (
    call_id uuid NOT NULL,
    ordinal integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    label text NOT NULL,
    passage_id text,
    text text NOT NULL,
    erased boolean DEFAULT false NOT NULL
);

ALTER TABLE ONLY modelgw.model_call_sources
    ADD CONSTRAINT model_call_sources_pkey PRIMARY KEY (call_id, ordinal);

ALTER TABLE ONLY modelgw.model_call_sources
    ADD CONSTRAINT model_call_sources_call_id_fkey FOREIGN KEY (call_id) REFERENCES modelgw.model_calls(id) ON DELETE CASCADE;

CREATE INDEX model_call_sources_firm_id_matter_id_passage_id_idx ON modelgw.model_call_sources USING btree (firm_id, matter_id, passage_id) WHERE (passage_id IS NOT NULL);

ALTER TABLE modelgw.model_call_sources ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON modelgw.model_call_sources TO modelgw_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON modelgw.model_call_sources AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY readers ON modelgw.model_call_sources FOR SELECT TO app_modelgw USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = model_call_sources.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = model_call_sources.matter_id) AND (a.role = ANY (ARRAY['owner'::text, 'editor'::text])))))));

CREATE POLICY record_sources ON modelgw.model_call_sources FOR INSERT TO modelgw_record WITH CHECK (true);

CREATE TRIGGER keep_record BEFORE INSERT ON modelgw.model_call_sources FOR EACH ROW EXECUTE FUNCTION modelgw.keep_record();

GRANT INSERT(call_id) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT UPDATE(erased) ON TABLE modelgw.model_call_sources TO modelgw_erase;

GRANT INSERT(firm_id) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT INSERT(label) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT INSERT(matter_id) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT INSERT(ordinal) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT INSERT(passage_id) ON TABLE modelgw.model_call_sources TO modelgw_record;

GRANT INSERT(text) ON TABLE modelgw.model_call_sources TO modelgw_record;
GRANT UPDATE(text) ON TABLE modelgw.model_call_sources TO modelgw_erase;

GRANT SELECT ON TABLE modelgw.model_call_sources TO app_modelgw;
GRANT SELECT ON TABLE modelgw.model_call_sources TO modelgw_erase;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'modelgw' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS modelgw.%I CASCADE' ELSE 'DROP TABLE IF EXISTS modelgw.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'modelgw' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
