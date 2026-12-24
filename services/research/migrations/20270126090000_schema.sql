-- +goose Up
-- The research schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA research TO app_research;
GRANT USAGE ON SCHEMA research TO research_erase;

-- research.scrub()
CREATE FUNCTION research.scrub(p jsonb, p_file text, p_passages text[]) RETURNS jsonb
    LANGUAGE plpgsql IMMUTABLE
    SET search_path TO 'pg_catalog', 'research'
    AS $$
BEGIN
  IF jsonb_typeof(p) = 'array' THEN RETURN coalesce((SELECT jsonb_agg(research.scrub(v, p_file, p_passages) ORDER BY n) FROM jsonb_array_elements(p) WITH ORDINALITY x(v, n)), '[]');
  ELSIF jsonb_typeof(p) = 'object' THEN
    IF p->>'passageId' = ANY (p_passages) OR p->>'fileId' = p_file THEN
      RETURN (SELECT jsonb_object_agg(k, CASE WHEN k = 'title' THEN to_jsonb('Erased file'::text) WHEN k IN ('quote', 'text', 'body', 'sentence') THEN to_jsonb(''::text) ELSE v END) FROM jsonb_each(p) x(k, v));
    END IF;
    RETURN coalesce((SELECT jsonb_object_agg(k, research.scrub(v, p_file, p_passages)) FROM jsonb_each(p) x(k, v)), '{}');
  END IF;
  RETURN p;
END $$;


SET default_tablespace = '';

SET default_table_access_method = heap;

GRANT ALL ON FUNCTION research.scrub(p jsonb, p_file text, p_passages text[]) TO research_erase;

-- research.threads
CREATE TABLE research.threads (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    title text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY research.threads
    ADD CONSTRAINT threads_pkey PRIMARY KEY (id);

CREATE INDEX threads_firm_id_matter_id_created_at_idx ON research.threads USING btree (firm_id, matter_id, created_at DESC);

ALTER TABLE research.threads ENABLE ROW LEVEL SECURITY;

CREATE POLICY ask ON research.threads FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (created_by = ( SELECT core.me() AS me)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON research.threads TO research_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON research.threads AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON research.threads FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = threads.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = threads.matter_id))))));

GRANT SELECT,INSERT ON TABLE research.threads TO app_research;
GRANT SELECT,DELETE ON TABLE research.threads TO research_erase;

-- research.questions
CREATE TABLE research.questions (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    thread_id uuid NOT NULL,
    asked_by uuid NOT NULL,
    body text NOT NULL,
    confirmed boolean NOT NULL,
    status text DEFAULT 'running'::text NOT NULL,
    removed integer DEFAULT 0 NOT NULL,
    keyword_only boolean DEFAULT false NOT NULL,
    asked_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    beat_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    viewed_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    look_in text DEFAULT 'both'::text NOT NULL,
    CONSTRAINT questions_body_check CHECK ((body <> ''::text)),
    CONSTRAINT questions_look_in_check CHECK ((look_in = ANY (ARRAY['both'::text, 'files'::text, 'law'::text]))),
    CONSTRAINT questions_status_check CHECK ((status = ANY (ARRAY['running'::text, 'answered'::text, 'nothing_found'::text, 'refused'::text, 'needs_confirmation'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY research.questions
    ADD CONSTRAINT questions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY research.questions
    ADD CONSTRAINT questions_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES research.threads(id) ON DELETE CASCADE;

CREATE INDEX questions_thread_id_asked_at_idx ON research.questions USING btree (thread_id, asked_at);

ALTER TABLE research.questions ENABLE ROW LEVEL SECURITY;

CREATE POLICY ask ON research.questions FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (asked_by = ( SELECT core.me() AS me)) AND core.can_edit(matter_id) AND (EXISTS ( SELECT 1
   FROM research.threads t
  WHERE ((t.id = questions.thread_id) AND (t.matter_id = questions.matter_id))))));

CREATE POLICY erase ON research.questions TO research_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON research.questions AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY progress ON research.questions FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = questions.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = questions.matter_id))))));

CREATE POLICY visible ON research.questions FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = questions.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = questions.matter_id))))));

GRANT UPDATE(beat_at) ON TABLE research.questions TO app_research;

GRANT UPDATE(finished_at) ON TABLE research.questions TO app_research;

GRANT UPDATE(keyword_only) ON TABLE research.questions TO app_research;

GRANT UPDATE(removed) ON TABLE research.questions TO app_research;

GRANT UPDATE(status) ON TABLE research.questions TO app_research;

GRANT UPDATE(viewed_at) ON TABLE research.questions TO app_research;

GRANT SELECT,INSERT ON TABLE research.questions TO app_research;
GRANT SELECT ON TABLE research.questions TO research_erase;

-- research.paragraphs
CREATE TABLE research.paragraphs (
    question_id uuid NOT NULL,
    ordinal integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    body text NOT NULL,
    sources jsonb NOT NULL,
    warning text DEFAULT ''::text NOT NULL,
    CONSTRAINT paragraphs_ordinal_check CHECK ((ordinal > 0)),
    CONSTRAINT paragraphs_sources_check CHECK ((jsonb_array_length(sources) > 0))
);

ALTER TABLE ONLY research.paragraphs
    ADD CONSTRAINT paragraphs_pkey PRIMARY KEY (question_id, ordinal);

ALTER TABLE ONLY research.paragraphs
    ADD CONSTRAINT paragraphs_question_id_fkey FOREIGN KEY (question_id) REFERENCES research.questions(id) ON DELETE CASCADE;

ALTER TABLE research.paragraphs ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON research.paragraphs TO research_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON research.paragraphs AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON research.paragraphs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = paragraphs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = paragraphs.matter_id))))));

CREATE POLICY write ON research.paragraphs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (EXISTS ( SELECT 1
   FROM research.questions q
  WHERE ((q.id = paragraphs.question_id) AND (q.matter_id = paragraphs.matter_id) AND (q.asked_by = ( SELECT core.me() AS me)) AND (q.status = 'running'::text))))));

GRANT UPDATE(sources) ON TABLE research.paragraphs TO research_erase;

GRANT SELECT,INSERT ON TABLE research.paragraphs TO app_research;
GRANT SELECT ON TABLE research.paragraphs TO research_erase;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'research' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS research.%I CASCADE' ELSE 'DROP TABLE IF EXISTS research.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'research' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
