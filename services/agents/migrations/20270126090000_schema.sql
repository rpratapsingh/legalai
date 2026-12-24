-- +goose Up
-- The agents schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA agents TO app_agents;
GRANT USAGE ON SCHEMA agents TO agents_stop;
GRANT USAGE ON SCHEMA agents TO agents_erase;

-- agents.draft_open()
CREATE FUNCTION agents.draft_open(p_draft uuid) RETURNS integer
    LANGUAGE sql STABLE
    SET search_path TO 'pg_catalog', 'agents'
    AS $$
  SELECT (SELECT count(*) FROM agents.draft_runs WHERE draft_id = p_draft AND status = 'working')::int
    + (CASE WHEN EXISTS (SELECT 1 FROM agents.draft_sections WHERE draft_id = p_draft AND NOT removed) THEN 0 ELSE 1 END)
    + (SELECT count(*) FROM agents.draft_sections s WHERE s.draft_id = p_draft AND NOT s.removed AND (s.status IN ('queued','writing') OR s.heading LIKE '%[[%'
        OR NOT EXISTS (SELECT 1 FROM agents.draft_paragraphs b WHERE b.section_id = s.id AND b.version = s.version AND NOT b.removed)))::int
    + (SELECT count(*) FROM agents.draft_sections s JOIN agents.draft_paragraphs b ON b.section_id = s.id AND b.version = s.version
        WHERE s.draft_id = p_draft AND NOT s.removed AND NOT b.removed AND b.kind = 'check' AND b.confirmed_by IS NULL)::int $$;

REVOKE ALL ON FUNCTION agents.draft_open(p_draft uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION agents.draft_open(p_draft uuid) TO app_agents;
GRANT ALL ON FUNCTION agents.draft_open(p_draft uuid) TO agents_erase;

-- agents.keep_ready_honest()
CREATE FUNCTION agents.keep_ready_honest() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'agents'
    AS $$
DECLARE d uuid;
BEGIN
  IF current_user = 'agents_stop' THEN RETURN NEW; END IF;
  IF TG_TABLE_NAME = 'drafts' THEN
    IF NEW.ready_at IS NOT NULL AND OLD.ready_at IS NULL AND agents.draft_open(NEW.id) > 0 THEN RAISE EXCEPTION 'something is still open' USING ERRCODE = '23514'; END IF;
    RETURN NEW;
  ELSIF TG_TABLE_NAME = 'draft_sections' THEN d := NEW.draft_id;
  ELSE SELECT draft_id INTO d FROM agents.draft_sections WHERE id = NEW.section_id; END IF;
  PERFORM 1 FROM agents.drafts WHERE id = d FOR UPDATE; -- waits for someone who marks it ready right now
  UPDATE agents.drafts SET ready_by = NULL, ready_at = NULL WHERE id = d AND ready_at IS NOT NULL;
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION agents.keep_ready_honest() FROM PUBLIC;

-- agents.keep_stop_only()
CREATE FUNCTION agents.keep_stop_only() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'agents'
    AS $$
DECLARE fixed jsonb := '{}';
BEGIN
  IF current_user <> 'agents_stop' THEN RETURN NEW; END IF;
  -- TG_ARGV: the column for the note or '-', 'finished' when the row keeps an end time, and the states of work in progress.
  IF NEW.status <> 'stopped' OR NOT (OLD.status = ANY (TG_ARGV[2]::text[])) THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
  IF TG_ARGV[0] <> '-' THEN fixed := fixed || jsonb_build_object(TG_ARGV[0], 'The person who started this can no longer edit the matter.'); END IF;
  IF TG_ARGV[1] = 'finished' THEN fixed := fixed || jsonb_build_object('finished_at', now()); END IF;
  NEW := jsonb_populate_record(NEW, fixed);
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION agents.keep_stop_only() FROM PUBLIC;

-- agents.scrub()
CREATE FUNCTION agents.scrub(p jsonb, p_file text, p_passages text[]) RETURNS jsonb
    LANGUAGE plpgsql IMMUTABLE
    SET search_path TO 'pg_catalog', 'agents'
    AS $$
BEGIN
  IF jsonb_typeof(p) = 'array' THEN RETURN coalesce((SELECT jsonb_agg(agents.scrub(v, p_file, p_passages) ORDER BY n) FROM jsonb_array_elements(p) WITH ORDINALITY x(v, n)), '[]');
  ELSIF jsonb_typeof(p) = 'object' THEN
    IF p->>'passageId' = ANY (p_passages) OR p->>'fileId' = p_file THEN
      RETURN (SELECT jsonb_object_agg(k, CASE WHEN k = 'title' THEN to_jsonb('Erased file'::text) WHEN k IN ('quote', 'text', 'body', 'sentence') THEN to_jsonb(''::text) ELSE v END) FROM jsonb_each(p) x(k, v));
    END IF;
    RETURN coalesce((SELECT jsonb_object_agg(k, agents.scrub(v, p_file, p_passages)) FROM jsonb_each(p) x(k, v)), '{}');
  END IF;
  RETURN p;
END $$;


SET default_tablespace = '';

SET default_table_access_method = heap;

GRANT ALL ON FUNCTION agents.scrub(p jsonb, p_file text, p_passages text[]) TO agents_erase;

-- agents.chronology_runs
CREATE TABLE agents.chronology_runs (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    started_by uuid NOT NULL,
    recipe text NOT NULL,
    recipe_version integer NOT NULL,
    ask_first boolean NOT NULL,
    status text DEFAULT 'planning'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    files integer DEFAULT 0 NOT NULL,
    pages integer DEFAULT 0 NOT NULL,
    model_calls integer DEFAULT 0 NOT NULL,
    approved_by uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT chronology_runs_status_check CHECK ((status = ANY (ARRAY['planning'::text, 'waiting'::text, 'working'::text, 'finished'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.chronology_runs
    ADD CONSTRAINT chronology_runs_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.chronology_runs
    ADD CONSTRAINT chronology_runs_pkey PRIMARY KEY (id);

CREATE INDEX chronology_runs_firm_id_matter_id_created_at_idx ON agents.chronology_runs USING btree (firm_id, matter_id, created_at DESC);

ALTER TABLE agents.chronology_runs ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.chronology_runs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.chronology_runs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.chronology_runs TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.chronology_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.chronology_runs FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.chronology_runs FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.chronology_runs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = chronology_runs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = chronology_runs.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.chronology_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{planning,waiting,working}');

GRANT UPDATE(approved_by) ON TABLE agents.chronology_runs TO app_agents;

GRANT UPDATE(files) ON TABLE agents.chronology_runs TO app_agents;

GRANT UPDATE(finished_at) ON TABLE agents.chronology_runs TO app_agents;

GRANT SELECT(id) ON TABLE agents.chronology_runs TO agents_stop;

GRANT UPDATE(model_calls) ON TABLE agents.chronology_runs TO app_agents;

GRANT UPDATE(pages) ON TABLE agents.chronology_runs TO app_agents;

GRANT UPDATE(problem) ON TABLE agents.chronology_runs TO app_agents;

GRANT UPDATE(status) ON TABLE agents.chronology_runs TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.chronology_runs TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.chronology_runs TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.chronology_runs TO agents_erase;

-- agents.contract_reviews
CREATE TABLE agents.contract_reviews (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    file_name text NOT NULL,
    pages integer NOT NULL,
    unread text DEFAULT ''::text NOT NULL,
    item_id uuid NOT NULL,
    version_id uuid NOT NULL,
    playbook text NOT NULL,
    recipe_version integer NOT NULL,
    started_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY agents.contract_reviews
    ADD CONSTRAINT contract_reviews_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.contract_reviews
    ADD CONSTRAINT contract_reviews_pkey PRIMARY KEY (id);

CREATE INDEX contract_reviews_matter_id_created_at_idx ON agents.contract_reviews USING btree (matter_id, created_at);

ALTER TABLE agents.contract_reviews ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_reviews FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.contract_reviews FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_reviews TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_reviews AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.contract_reviews FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_reviews.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_reviews.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.contract_reviews TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_reviews TO agents_erase;

-- agents.contract_runs
CREATE TABLE agents.contract_runs (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    review_id uuid NOT NULL,
    started_by uuid NOT NULL,
    status text DEFAULT 'working'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT contract_runs_status_check CHECK ((status = ANY (ARRAY['working'::text, 'done'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.contract_runs
    ADD CONSTRAINT contract_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.contract_runs
    ADD CONSTRAINT contract_runs_review_id_matter_id_fkey FOREIGN KEY (review_id, matter_id) REFERENCES agents.contract_reviews(id, matter_id);

CREATE INDEX contract_runs_review_id_idx ON agents.contract_runs USING btree (review_id) WHERE (status = 'working'::text);

ALTER TABLE agents.contract_runs ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_runs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.contract_runs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_runs TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.contract_runs FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.contract_runs FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.contract_runs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_runs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_runs.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.contract_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT UPDATE(finished_at) ON TABLE agents.contract_runs TO app_agents;

GRANT SELECT(id) ON TABLE agents.contract_runs TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.contract_runs TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.contract_runs TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.contract_runs TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_runs TO agents_erase;

-- agents.contract_rules
CREATE TABLE agents.contract_rules (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    review_id uuid NOT NULL,
    "position" integer NOT NULL,
    topic text NOT NULL,
    want text NOT NULL,
    fallback text NOT NULL,
    never text NOT NULL,
    clause text NOT NULL,
    required boolean NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    run_id uuid NOT NULL,
    read_to integer DEFAULT 0 NOT NULL,
    within_fallback boolean DEFAULT false NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    left_out integer DEFAULT 0 NOT NULL,
    settled_by uuid,
    settled_at timestamp with time zone,
    CONSTRAINT contract_rules_check CHECK (((settled_by IS NULL) = (settled_at IS NULL))),
    CONSTRAINT contract_rules_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'reading'::text, 'fits'::text, 'differs'::text, 'missing'::text, 'unclear'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.contract_rules
    ADD CONSTRAINT contract_rules_id_review_id_key UNIQUE (id, review_id);

ALTER TABLE ONLY agents.contract_rules
    ADD CONSTRAINT contract_rules_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.contract_rules
    ADD CONSTRAINT contract_rules_review_id_position_key UNIQUE (review_id, "position");

ALTER TABLE ONLY agents.contract_rules
    ADD CONSTRAINT contract_rules_review_id_matter_id_fkey FOREIGN KEY (review_id, matter_id) REFERENCES agents.contract_reviews(id, matter_id);

ALTER TABLE ONLY agents.contract_rules
    ADD CONSTRAINT contract_rules_run_id_fkey FOREIGN KEY (run_id) REFERENCES agents.contract_runs(id);

ALTER TABLE agents.contract_rules ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_rules FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.contract_rules FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_rules TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_rules AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.contract_rules FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.contract_rules FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.contract_rules FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_rules.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_rules.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.contract_rules FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,reading}');

GRANT SELECT(id) ON TABLE agents.contract_rules TO agents_stop;

GRANT UPDATE(left_out) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(note) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(read_to) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(reason) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(run_id) ON TABLE agents.contract_rules TO app_agents;
GRANT SELECT(run_id) ON TABLE agents.contract_rules TO agents_stop;

GRANT UPDATE(settled_at) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(settled_by) ON TABLE agents.contract_rules TO app_agents;

GRANT UPDATE(status) ON TABLE agents.contract_rules TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.contract_rules TO agents_stop;

GRANT UPDATE(within_fallback) ON TABLE agents.contract_rules TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.contract_rules TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_rules TO agents_erase;

-- agents.contract_decisions
CREATE TABLE agents.contract_decisions (
    id bigint NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    review_id uuid NOT NULL,
    rule_id uuid NOT NULL,
    action text NOT NULL,
    text text DEFAULT ''::text NOT NULL,
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT contract_decisions_action_check CHECK ((action = ANY (ARRAY['accepted'::text, 'changed'::text, 'rejected'::text, 'reopened'::text, 'settled'::text, 'unsettled'::text])))
);

ALTER TABLE agents.contract_decisions ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME agents.contract_decisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY agents.contract_decisions
    ADD CONSTRAINT contract_decisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.contract_decisions
    ADD CONSTRAINT contract_decisions_rule_id_review_id_fkey FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules(id, review_id);

CREATE INDEX contract_decisions_rule_id_id_idx ON agents.contract_decisions USING btree (rule_id, id);

ALTER TABLE agents.contract_decisions ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_decisions FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (made_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.contract_decisions FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_decisions TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_decisions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.contract_decisions FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_decisions.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_decisions.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.contract_decisions TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_decisions TO agents_erase;

-- agents.contract_edits
CREATE TABLE agents.contract_edits (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    review_id uuid NOT NULL,
    rule_id uuid NOT NULL,
    old_text text NOT NULL,
    new_text text NOT NULL,
    passage_id uuid,
    page integer,
    own_text text,
    decision text DEFAULT 'open'::text NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    CONSTRAINT contract_edits_check CHECK (((decision = 'open'::text) = (decided_by IS NULL))),
    CONSTRAINT contract_edits_check1 CHECK (((old_text = ''::text) = (passage_id IS NULL))),
    CONSTRAINT contract_edits_decision_check CHECK ((decision = ANY (ARRAY['open'::text, 'accepted'::text, 'rejected'::text]))),
    CONSTRAINT contract_edits_new_text_check CHECK ((new_text <> ''::text))
);

ALTER TABLE ONLY agents.contract_edits
    ADD CONSTRAINT contract_edits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.contract_edits
    ADD CONSTRAINT contract_edits_rule_id_key UNIQUE (rule_id);

ALTER TABLE ONLY agents.contract_edits
    ADD CONSTRAINT contract_edits_rule_id_review_id_fkey FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules(id, review_id);

CREATE INDEX contract_edits_review_id_idx ON agents.contract_edits USING btree (review_id);

ALTER TABLE agents.contract_edits ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_edits FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.contract_edits FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_edits TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.contract_edits FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_edits.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_edits.matter_id))))));

GRANT UPDATE(decided_at) ON TABLE agents.contract_edits TO app_agents;

GRANT UPDATE(decided_by) ON TABLE agents.contract_edits TO app_agents;

GRANT UPDATE(decision) ON TABLE agents.contract_edits TO app_agents;

GRANT UPDATE(own_text) ON TABLE agents.contract_edits TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.contract_edits TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_edits TO agents_erase;

-- agents.contract_quotes
CREATE TABLE agents.contract_quotes (
    rule_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    review_id uuid NOT NULL,
    quote text NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    decides boolean DEFAULT false NOT NULL,
    CONSTRAINT contract_quotes_quote_check CHECK ((quote <> ''::text))
);

ALTER TABLE ONLY agents.contract_quotes
    ADD CONSTRAINT contract_quotes_pkey PRIMARY KEY (rule_id, number);

ALTER TABLE ONLY agents.contract_quotes
    ADD CONSTRAINT contract_quotes_rule_id_review_id_fkey FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules(id, review_id);

ALTER TABLE agents.contract_quotes ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.contract_quotes FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.contract_quotes FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.contract_quotes TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.contract_quotes AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.contract_quotes FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = contract_quotes.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = contract_quotes.matter_id))))));

GRANT UPDATE(decides) ON TABLE agents.contract_quotes TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.contract_quotes TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.contract_quotes TO agents_erase;

-- agents.dates
CREATE TABLE agents.dates (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    file_name text NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    "position" integer NOT NULL,
    day date NOT NULL,
    no_year boolean NOT NULL,
    written text NOT NULL,
    sentence text NOT NULL,
    kind text DEFAULT 'unsorted'::text NOT NULL,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    CONSTRAINT dates_kind_check CHECK ((kind = ANY (ARRAY['unsorted'::text, 'event'::text, 'deadline'::text, 'reference'::text]))),
    CONSTRAINT dates_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'dismissed'::text]))),
    CONSTRAINT dates_sentence_check CHECK ((sentence <> ''::text)),
    CONSTRAINT dates_written_check CHECK ((written <> ''::text))
);

ALTER TABLE ONLY agents.dates
    ADD CONSTRAINT dates_pkey PRIMARY KEY (id);

CREATE INDEX dates_file_id_position_idx ON agents.dates USING btree (file_id, "position");

CREATE INDEX dates_firm_id_matter_id_no_year_day_idx ON agents.dates USING btree (firm_id, matter_id, no_year, day);

ALTER TABLE agents.dates ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.dates FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.dates FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.dates TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.dates AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.dates FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = dates.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = dates.matter_id))))));

GRANT UPDATE(kind) ON TABLE agents.dates TO app_agents;

GRANT UPDATE(review) ON TABLE agents.dates TO app_agents;

GRANT UPDATE(reviewed_at) ON TABLE agents.dates TO app_agents;

GRANT UPDATE(reviewed_by) ON TABLE agents.dates TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.dates TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.dates TO agents_erase;

-- agents.drafts
CREATE TABLE agents.drafts (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    title text NOT NULL,
    item_id uuid NOT NULL,
    version_id uuid NOT NULL,
    template text NOT NULL,
    recipe_version integer NOT NULL,
    started_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    ready_by uuid,
    ready_at timestamp with time zone,
    CONSTRAINT drafts_check CHECK (((ready_by IS NULL) = (ready_at IS NULL))),
    CONSTRAINT drafts_title_check CHECK ((title <> ''::text))
);

ALTER TABLE ONLY agents.drafts
    ADD CONSTRAINT drafts_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.drafts
    ADD CONSTRAINT drafts_pkey PRIMARY KEY (id);

CREATE INDEX drafts_matter_id_created_at_idx ON agents.drafts USING btree (matter_id, created_at);

ALTER TABLE agents.drafts ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.drafts FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.drafts FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.drafts TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.drafts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.drafts FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = drafts.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = drafts.matter_id))))));

CREATE TRIGGER ready_means_ready BEFORE UPDATE ON agents.drafts FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();

GRANT UPDATE(ready_at) ON TABLE agents.drafts TO app_agents;
GRANT UPDATE(ready_at) ON TABLE agents.drafts TO agents_erase;

GRANT UPDATE(ready_by) ON TABLE agents.drafts TO app_agents;
GRANT UPDATE(ready_by) ON TABLE agents.drafts TO agents_erase;

GRANT UPDATE(title) ON TABLE agents.drafts TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.drafts TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.drafts TO agents_erase;

-- agents.draft_files
CREATE TABLE agents.draft_files (
    draft_id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    name text NOT NULL
);

ALTER TABLE ONLY agents.draft_files
    ADD CONSTRAINT draft_files_pkey PRIMARY KEY (draft_id, file_id);

ALTER TABLE ONLY agents.draft_files
    ADD CONSTRAINT draft_files_draft_id_matter_id_fkey FOREIGN KEY (draft_id, matter_id) REFERENCES agents.drafts(id, matter_id);

ALTER TABLE agents.draft_files ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.draft_files FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.draft_files FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.draft_files TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.draft_files AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.draft_files FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = draft_files.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = draft_files.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.draft_files TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.draft_files TO agents_erase;

-- agents.draft_runs
CREATE TABLE agents.draft_runs (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    draft_id uuid NOT NULL,
    started_by uuid NOT NULL,
    paragraph_id uuid,
    status text DEFAULT 'working'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT draft_runs_status_check CHECK ((status = ANY (ARRAY['working'::text, 'done'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.draft_runs
    ADD CONSTRAINT draft_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.draft_runs
    ADD CONSTRAINT draft_runs_draft_id_matter_id_fkey FOREIGN KEY (draft_id, matter_id) REFERENCES agents.drafts(id, matter_id);

CREATE INDEX draft_runs_draft_id_idx ON agents.draft_runs USING btree (draft_id) WHERE (status = 'working'::text);

ALTER TABLE agents.draft_runs ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.draft_runs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.draft_runs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.draft_runs TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.draft_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.draft_runs FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.draft_runs FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.draft_runs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = draft_runs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = draft_runs.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.draft_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT UPDATE(finished_at) ON TABLE agents.draft_runs TO app_agents;

GRANT SELECT(id) ON TABLE agents.draft_runs TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.draft_runs TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.draft_runs TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.draft_runs TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.draft_runs TO agents_erase;

-- agents.draft_sections
CREATE TABLE agents.draft_sections (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    draft_id uuid NOT NULL,
    "position" integer NOT NULL,
    heading text NOT NULL,
    template text DEFAULT ''::text NOT NULL,
    ask text DEFAULT ''::text NOT NULL,
    removed boolean DEFAULT false NOT NULL,
    version integer DEFAULT 0 NOT NULL,
    status text DEFAULT 'planned'::text NOT NULL,
    run_id uuid,
    note text DEFAULT ''::text NOT NULL,
    left_out integer DEFAULT 0 NOT NULL,
    CONSTRAINT draft_sections_check CHECK (((status <> ALL (ARRAY['queued'::text, 'writing'::text])) OR (run_id IS NOT NULL))),
    CONSTRAINT draft_sections_heading_check CHECK ((heading <> ''::text)),
    CONSTRAINT draft_sections_status_check CHECK ((status = ANY (ARRAY['planned'::text, 'queued'::text, 'writing'::text, 'written'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.draft_sections
    ADD CONSTRAINT draft_sections_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.draft_sections
    ADD CONSTRAINT draft_sections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.draft_sections
    ADD CONSTRAINT draft_sections_draft_id_matter_id_fkey FOREIGN KEY (draft_id, matter_id) REFERENCES agents.drafts(id, matter_id);

ALTER TABLE ONLY agents.draft_sections
    ADD CONSTRAINT draft_sections_run_id_fkey FOREIGN KEY (run_id) REFERENCES agents.draft_runs(id);

CREATE INDEX draft_sections_draft_id_position_idx ON agents.draft_sections USING btree (draft_id, "position");

ALTER TABLE agents.draft_sections ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.draft_sections FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.draft_sections FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.draft_sections TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.draft_sections AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.draft_sections FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.draft_sections FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.draft_sections FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = draft_sections.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = draft_sections.matter_id))))));

CREATE TRIGGER a_change_reopens BEFORE INSERT OR UPDATE ON agents.draft_sections FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.draft_sections FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,writing}');

GRANT UPDATE("position") ON TABLE agents.draft_sections TO app_agents;

GRANT UPDATE(ask) ON TABLE agents.draft_sections TO app_agents;

GRANT UPDATE(heading) ON TABLE agents.draft_sections TO app_agents;

GRANT SELECT(id) ON TABLE agents.draft_sections TO agents_stop;

GRANT UPDATE(left_out) ON TABLE agents.draft_sections TO app_agents;

GRANT UPDATE(note) ON TABLE agents.draft_sections TO app_agents;

GRANT UPDATE(removed) ON TABLE agents.draft_sections TO app_agents;

GRANT UPDATE(run_id) ON TABLE agents.draft_sections TO app_agents;
GRANT SELECT(run_id) ON TABLE agents.draft_sections TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.draft_sections TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.draft_sections TO agents_stop;

GRANT UPDATE(version) ON TABLE agents.draft_sections TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.draft_sections TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.draft_sections TO agents_erase;

-- agents.draft_paragraphs
CREATE TABLE agents.draft_paragraphs (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    section_id uuid NOT NULL,
    version integer NOT NULL,
    "position" double precision NOT NULL,
    kind text NOT NULL,
    text text NOT NULL,
    sources jsonb DEFAULT '[]'::jsonb NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    confirmed_by uuid,
    confirmed_at timestamp with time zone,
    removed boolean DEFAULT false NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT draft_paragraphs_check CHECK (((kind <> 'sourced'::text) OR (jsonb_array_length(sources) > 0))),
    CONSTRAINT draft_paragraphs_check1 CHECK (((kind = 'check'::text) OR (text !~~ '%[[%'::text))),
    CONSTRAINT draft_paragraphs_check2 CHECK (((confirmed_by IS NULL) = (confirmed_at IS NULL))),
    CONSTRAINT draft_paragraphs_check3 CHECK (((confirmed_by IS NULL) OR ((kind = 'check'::text) AND (text !~~ '%[[%'::text)))),
    CONSTRAINT draft_paragraphs_kind_check CHECK ((kind = ANY (ARRAY['template'::text, 'sourced'::text, 'check'::text, 'lawyer'::text]))),
    CONSTRAINT draft_paragraphs_sources_check CHECK ((jsonb_typeof(sources) = 'array'::text)),
    CONSTRAINT draft_paragraphs_text_check CHECK ((text <> ''::text)),
    CONSTRAINT draft_paragraphs_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY agents.draft_paragraphs
    ADD CONSTRAINT draft_paragraphs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.draft_paragraphs
    ADD CONSTRAINT draft_paragraphs_section_id_matter_id_fkey FOREIGN KEY (section_id, matter_id) REFERENCES agents.draft_sections(id, matter_id);

CREATE INDEX draft_paragraphs_section_id_version_position_idx ON agents.draft_paragraphs USING btree (section_id, version, "position");

ALTER TABLE agents.draft_paragraphs ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.draft_paragraphs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.draft_paragraphs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.draft_paragraphs TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.draft_paragraphs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.draft_paragraphs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = draft_paragraphs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = draft_paragraphs.matter_id))))));

CREATE TRIGGER a_change_reopens BEFORE INSERT OR UPDATE ON agents.draft_paragraphs FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();

GRANT UPDATE(confirmed_at) ON TABLE agents.draft_paragraphs TO app_agents;
GRANT UPDATE(confirmed_at) ON TABLE agents.draft_paragraphs TO agents_erase;

GRANT UPDATE(confirmed_by) ON TABLE agents.draft_paragraphs TO app_agents;
GRANT UPDATE(confirmed_by) ON TABLE agents.draft_paragraphs TO agents_erase;

GRANT UPDATE(kind) ON TABLE agents.draft_paragraphs TO app_agents;
GRANT UPDATE(kind) ON TABLE agents.draft_paragraphs TO agents_erase;

GRANT UPDATE(note) ON TABLE agents.draft_paragraphs TO app_agents;
GRANT UPDATE(note) ON TABLE agents.draft_paragraphs TO agents_erase;

GRANT UPDATE(removed) ON TABLE agents.draft_paragraphs TO app_agents;

GRANT UPDATE(sources) ON TABLE agents.draft_paragraphs TO app_agents;
GRANT UPDATE(sources) ON TABLE agents.draft_paragraphs TO agents_erase;

GRANT UPDATE(text) ON TABLE agents.draft_paragraphs TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.draft_paragraphs TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.draft_paragraphs TO agents_erase;

-- agents.draft_edits
CREATE TABLE agents.draft_edits (
    id bigint NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    draft_id uuid NOT NULL,
    section_id uuid,
    paragraph_id uuid,
    action text NOT NULL,
    before text DEFAULT ''::text NOT NULL,
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT draft_edits_action_check CHECK ((action = ANY (ARRAY['edited'::text, 'confirmed'::text, 'reopened'::text, 'removed'::text, 'added'::text, 'outline'::text, 'version'::text, 'ready'::text, 'not_ready'::text])))
);

ALTER TABLE agents.draft_edits ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME agents.draft_edits_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY agents.draft_edits
    ADD CONSTRAINT draft_edits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.draft_edits
    ADD CONSTRAINT draft_edits_draft_id_matter_id_fkey FOREIGN KEY (draft_id, matter_id) REFERENCES agents.drafts(id, matter_id);

ALTER TABLE ONLY agents.draft_edits
    ADD CONSTRAINT draft_edits_paragraph_id_fkey FOREIGN KEY (paragraph_id) REFERENCES agents.draft_paragraphs(id);

CREATE INDEX draft_edits_draft_id_id_idx ON agents.draft_edits USING btree (draft_id, id);

CREATE INDEX draft_edits_paragraph_id_idx ON agents.draft_edits USING btree (paragraph_id);

ALTER TABLE agents.draft_edits ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.draft_edits FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (made_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.draft_edits FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.draft_edits TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.draft_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.draft_edits FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = draft_edits.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = draft_edits.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.draft_edits TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.draft_edits TO agents_erase;

-- agents.notes
CREATE TABLE agents.notes (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    text text NOT NULL,
    state text NOT NULL,
    task_id uuid,
    saved_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    changed_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT notes_check CHECK (((state = 'saved'::text) = (saved_by IS NOT NULL))),
    CONSTRAINT notes_check1 CHECK (((state = 'saved'::text) OR (task_id IS NOT NULL))),
    CONSTRAINT notes_state_check CHECK ((state = ANY (ARRAY['proposed'::text, 'saved'::text]))),
    CONSTRAINT notes_text_check CHECK (((text <> ''::text) AND (length(text) <= 500)))
);

ALTER TABLE ONLY agents.notes
    ADD CONSTRAINT notes_pkey PRIMARY KEY (id);

CREATE INDEX notes_matter_id_created_at_idx ON agents.notes USING btree (matter_id, created_at);

ALTER TABLE agents.notes ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.notes FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND ((saved_by IS NULL) OR (saved_by = ( SELECT core.me() AS me)))));

CREATE POLICY change ON agents.notes FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id))) WITH CHECK ((saved_by = ( SELECT core.me() AS me)));

CREATE POLICY erase ON agents.notes TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.notes AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY remove ON agents.notes FOR DELETE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY visible ON agents.notes FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = notes.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = notes.matter_id))))));

GRANT UPDATE(changed_at) ON TABLE agents.notes TO app_agents;

GRANT UPDATE(saved_by) ON TABLE agents.notes TO app_agents;

GRANT UPDATE(state) ON TABLE agents.notes TO app_agents;

GRANT UPDATE(text) ON TABLE agents.notes TO app_agents;

GRANT SELECT,INSERT,DELETE ON TABLE agents.notes TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.notes TO agents_erase;

-- agents.parts
CREATE TABLE agents.parts (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    run_id uuid NOT NULL,
    "position" integer NOT NULL,
    file_id uuid NOT NULL,
    file_name text NOT NULL,
    pages integer NOT NULL,
    status text DEFAULT 'waiting'::text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    dates integer DEFAULT 0 NOT NULL,
    CONSTRAINT parts_status_check CHECK ((status = ANY (ARRAY['waiting'::text, 'reading'::text, 'sorting'::text, 'done'::text, 'partial'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.parts
    ADD CONSTRAINT parts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.parts
    ADD CONSTRAINT parts_run_id_file_id_key UNIQUE (run_id, file_id);

ALTER TABLE ONLY agents.parts
    ADD CONSTRAINT parts_run_id_matter_id_fkey FOREIGN KEY (run_id, matter_id) REFERENCES agents.chronology_runs(id, matter_id);

ALTER TABLE agents.parts ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.parts FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.parts FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.parts TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.parts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.parts FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.parts FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.parts FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = parts.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = parts.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.parts FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'no', '{waiting,reading,sorting}');

GRANT UPDATE(dates) ON TABLE agents.parts TO app_agents;

GRANT SELECT(id) ON TABLE agents.parts TO agents_stop;

GRANT UPDATE(note) ON TABLE agents.parts TO app_agents;

GRANT SELECT(run_id) ON TABLE agents.parts TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.parts TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.parts TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.parts TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.parts TO agents_erase;

-- agents.problem_runs
CREATE TABLE agents.problem_runs (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    started_by uuid NOT NULL,
    recipe_version integer NOT NULL,
    status text DEFAULT 'working'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    left_out integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT problem_runs_status_check CHECK ((status = ANY (ARRAY['working'::text, 'done'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.problem_runs
    ADD CONSTRAINT problem_runs_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.problem_runs
    ADD CONSTRAINT problem_runs_pkey PRIMARY KEY (id);

CREATE INDEX problem_runs_matter_id_created_at_idx ON agents.problem_runs USING btree (matter_id, created_at);

ALTER TABLE agents.problem_runs ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.problem_runs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.problem_runs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.problem_runs TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.problem_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.problem_runs FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.problem_runs FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.problem_runs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = problem_runs.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = problem_runs.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.problem_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{working}');

GRANT UPDATE(finished_at) ON TABLE agents.problem_runs TO app_agents;

GRANT SELECT(id) ON TABLE agents.problem_runs TO agents_stop;

GRANT UPDATE(left_out) ON TABLE agents.problem_runs TO app_agents;

GRANT UPDATE(problem) ON TABLE agents.problem_runs TO app_agents;

GRANT UPDATE(status) ON TABLE agents.problem_runs TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.problem_runs TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.problem_runs TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.problem_runs TO agents_erase;

-- agents.problem_files
CREATE TABLE agents.problem_files (
    run_id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    "position" integer NOT NULL,
    name text NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    read_to integer DEFAULT 0 NOT NULL,
    CONSTRAINT problem_files_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'reading'::text, 'done'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.problem_files
    ADD CONSTRAINT problem_files_pkey PRIMARY KEY (run_id, file_id);

ALTER TABLE ONLY agents.problem_files
    ADD CONSTRAINT problem_files_run_id_matter_id_fkey FOREIGN KEY (run_id, matter_id) REFERENCES agents.problem_runs(id, matter_id);

ALTER TABLE agents.problem_files ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.problem_files FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.problem_files FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.problem_files TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.problem_files AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.problem_files FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.problem_files FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.problem_files FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = problem_files.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = problem_files.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.problem_files FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'no', '{queued,reading}');

GRANT UPDATE(read_to) ON TABLE agents.problem_files TO app_agents;

GRANT SELECT(run_id) ON TABLE agents.problem_files TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.problem_files TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.problem_files TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.problem_files TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.problem_files TO agents_erase;

-- agents.problems
CREATE TABLE agents.problems (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    kind text NOT NULL,
    serious text NOT NULL,
    title text NOT NULL,
    sources jsonb NOT NULL,
    found_by text NOT NULL,
    run_id uuid,
    task_id uuid,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT problems_check CHECK ((jsonb_array_length(sources) >=
CASE
    WHEN (kind = 'contradiction'::text) THEN 2
    ELSE 1
END)),
    CONSTRAINT problems_check1 CHECK (((review = 'open'::text) = (reviewed_by IS NULL))),
    CONSTRAINT problems_found_by_check CHECK ((found_by = ANY (ARRAY['run'::text, 'agent'::text]))),
    CONSTRAINT problems_kind_check CHECK ((kind = ANY (ARRAY['risk'::text, 'missing_paper'::text, 'contradiction'::text]))),
    CONSTRAINT problems_review_check CHECK ((review = ANY (ARRAY['open'::text, 'accepted'::text, 'dismissed'::text]))),
    CONSTRAINT problems_serious_check CHECK ((serious = ANY (ARRAY['high'::text, 'medium'::text, 'low'::text]))),
    CONSTRAINT problems_title_check CHECK ((title <> ''::text))
);

ALTER TABLE ONLY agents.problems
    ADD CONSTRAINT problems_pkey PRIMARY KEY (id);

CREATE INDEX problems_matter_id_created_at_idx ON agents.problems USING btree (matter_id, created_at);

ALTER TABLE agents.problems ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.problems FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.problems FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.problems TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.problems AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.problems FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = problems.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = problems.matter_id))))));

GRANT UPDATE(review) ON TABLE agents.problems TO app_agents;

GRANT UPDATE(reviewed_at) ON TABLE agents.problems TO app_agents;

GRANT UPDATE(reviewed_by) ON TABLE agents.problems TO app_agents;

GRANT UPDATE(sources) ON TABLE agents.problems TO agents_erase;

GRANT SELECT,INSERT ON TABLE agents.problems TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.problems TO agents_erase;

-- agents.statements
CREATE TABLE agents.statements (
    run_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    quote text NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    CONSTRAINT statements_quote_check CHECK ((quote <> ''::text))
);

ALTER TABLE ONLY agents.statements
    ADD CONSTRAINT statements_pkey PRIMARY KEY (run_id, file_id, number);

ALTER TABLE ONLY agents.statements
    ADD CONSTRAINT statements_run_id_file_id_fkey FOREIGN KEY (run_id, file_id) REFERENCES agents.problem_files(run_id, file_id);

ALTER TABLE agents.statements ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.statements FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.statements FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.statements TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.statements AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.statements FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = statements.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = statements.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.statements TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.statements TO agents_erase;

-- agents.tables
CREATE TABLE agents.tables (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    title text NOT NULL,
    recipe_version integer NOT NULL,
    started_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tables_title_check CHECK ((title <> ''::text))
);

ALTER TABLE ONLY agents.tables
    ADD CONSTRAINT tables_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.tables
    ADD CONSTRAINT tables_pkey PRIMARY KEY (id);

CREATE INDEX tables_matter_id_created_at_idx ON agents.tables USING btree (matter_id, created_at);

ALTER TABLE agents.tables ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.tables FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.tables FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.tables TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.tables AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.tables FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = tables.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = tables.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.tables TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.tables TO agents_erase;

-- agents.table_columns
CREATE TABLE agents.table_columns (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    table_id uuid NOT NULL,
    "position" integer NOT NULL,
    title text NOT NULL,
    question text NOT NULL,
    kind text NOT NULL,
    choices text[] DEFAULT '{}'::text[] NOT NULL,
    allowed boolean,
    CONSTRAINT table_columns_check CHECK (((kind = 'choice'::text) = (cardinality(choices) >= 2))),
    CONSTRAINT table_columns_kind_check CHECK ((kind = ANY (ARRAY['text'::text, 'yes_no'::text, 'date'::text, 'amount'::text, 'choice'::text]))),
    CONSTRAINT table_columns_question_check CHECK ((question <> ''::text)),
    CONSTRAINT table_columns_title_check CHECK ((title <> ''::text))
);

ALTER TABLE ONLY agents.table_columns
    ADD CONSTRAINT table_columns_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.table_columns
    ADD CONSTRAINT table_columns_table_id_position_key UNIQUE (table_id, "position");

ALTER TABLE ONLY agents.table_columns
    ADD CONSTRAINT table_columns_table_id_matter_id_fkey FOREIGN KEY (table_id, matter_id) REFERENCES agents.tables(id, matter_id);

ALTER TABLE agents.table_columns ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.table_columns FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.table_columns FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.table_columns TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.table_columns AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.table_columns FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = table_columns.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = table_columns.matter_id))))));

GRANT UPDATE(allowed) ON TABLE agents.table_columns TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.table_columns TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.table_columns TO agents_erase;

-- agents.table_fills
CREATE TABLE agents.table_fills (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    table_id uuid NOT NULL,
    started_by uuid NOT NULL,
    status text DEFAULT 'working'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT table_fills_status_check CHECK ((status = ANY (ARRAY['working'::text, 'done'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.table_fills
    ADD CONSTRAINT table_fills_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.table_fills
    ADD CONSTRAINT table_fills_table_id_matter_id_fkey FOREIGN KEY (table_id, matter_id) REFERENCES agents.tables(id, matter_id);

CREATE INDEX table_fills_table_id_created_at_idx ON agents.table_fills USING btree (table_id, created_at);

ALTER TABLE agents.table_fills ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.table_fills FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.table_fills FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.table_fills TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.table_fills AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.table_fills FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.table_fills FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.table_fills FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = table_fills.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = table_fills.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.table_fills FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT UPDATE(finished_at) ON TABLE agents.table_fills TO app_agents;

GRANT SELECT(id) ON TABLE agents.table_fills TO agents_stop;

GRANT UPDATE(status) ON TABLE agents.table_fills TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.table_fills TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.table_fills TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.table_fills TO agents_erase;

-- agents.table_rows
CREATE TABLE agents.table_rows (
    table_id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    "position" integer NOT NULL,
    name text NOT NULL,
    pages integer NOT NULL,
    unread text DEFAULT ''::text NOT NULL
);

ALTER TABLE ONLY agents.table_rows
    ADD CONSTRAINT table_rows_pkey PRIMARY KEY (table_id, file_id);

ALTER TABLE ONLY agents.table_rows
    ADD CONSTRAINT table_rows_table_id_matter_id_fkey FOREIGN KEY (table_id, matter_id) REFERENCES agents.tables(id, matter_id);

ALTER TABLE agents.table_rows ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.table_rows FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.table_rows FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.table_rows TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.table_rows AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.table_rows FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = table_rows.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = table_rows.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.table_rows TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.table_rows TO agents_erase;

-- agents.table_cells
CREATE TABLE agents.table_cells (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    table_id uuid NOT NULL,
    column_id uuid NOT NULL,
    file_id uuid NOT NULL,
    fill_id uuid NOT NULL,
    "position" integer NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    read_to integer DEFAULT 0 NOT NULL,
    removed integer DEFAULT 0 NOT NULL,
    answer text DEFAULT ''::text NOT NULL,
    value text DEFAULT ''::text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    edited text,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    CONSTRAINT table_cells_check CHECK (((status <> 'found'::text) OR (answer <> ''::text))),
    CONSTRAINT table_cells_check1 CHECK (((review = 'open'::text) = (reviewed_by IS NULL))),
    CONSTRAINT table_cells_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text]))),
    CONSTRAINT table_cells_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'reading'::text, 'found'::text, 'not_found'::text, 'check'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.table_cells
    ADD CONSTRAINT table_cells_column_id_file_id_key UNIQUE (column_id, file_id);

ALTER TABLE ONLY agents.table_cells
    ADD CONSTRAINT table_cells_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.table_cells
    ADD CONSTRAINT table_cells_column_id_fkey FOREIGN KEY (column_id) REFERENCES agents.table_columns(id);

ALTER TABLE ONLY agents.table_cells
    ADD CONSTRAINT table_cells_fill_id_fkey FOREIGN KEY (fill_id) REFERENCES agents.table_fills(id);

ALTER TABLE ONLY agents.table_cells
    ADD CONSTRAINT table_cells_table_id_file_id_fkey FOREIGN KEY (table_id, file_id) REFERENCES agents.table_rows(table_id, file_id);

CREATE INDEX table_cells_fill_id_position_idx ON agents.table_cells USING btree (fill_id, "position") WHERE (status = ANY (ARRAY['queued'::text, 'reading'::text]));

CREATE INDEX table_cells_table_id_idx ON agents.table_cells USING btree (table_id);

ALTER TABLE agents.table_cells ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.table_cells FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.table_cells FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.table_cells TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.table_cells AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.table_cells FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.table_cells FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.table_cells FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = table_cells.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = table_cells.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.table_cells FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,reading}');

GRANT UPDATE(answer) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(edited) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(fill_id) ON TABLE agents.table_cells TO app_agents;
GRANT SELECT(fill_id) ON TABLE agents.table_cells TO agents_stop;

GRANT SELECT(id) ON TABLE agents.table_cells TO agents_stop;

GRANT UPDATE(note) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(read_to) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(removed) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(review) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(reviewed_at) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(reviewed_by) ON TABLE agents.table_cells TO app_agents;

GRANT UPDATE(status) ON TABLE agents.table_cells TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.table_cells TO agents_stop;

GRANT UPDATE(value) ON TABLE agents.table_cells TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.table_cells TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.table_cells TO agents_erase;

-- agents.cell_edits
CREATE TABLE agents.cell_edits (
    id bigint NOT NULL,
    cell_id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    action text NOT NULL,
    text text DEFAULT ''::text NOT NULL,
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT cell_edits_action_check CHECK ((action = ANY (ARRAY['confirmed'::text, 'corrected'::text, 'reopened'::text])))
);

ALTER TABLE agents.cell_edits ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME agents.cell_edits_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY agents.cell_edits
    ADD CONSTRAINT cell_edits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.cell_edits
    ADD CONSTRAINT cell_edits_cell_id_fkey FOREIGN KEY (cell_id) REFERENCES agents.table_cells(id);

CREATE INDEX cell_edits_cell_id_id_idx ON agents.cell_edits USING btree (cell_id, id);

ALTER TABLE agents.cell_edits ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.cell_edits FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (made_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.cell_edits FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.cell_edits TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.cell_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.cell_edits FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = cell_edits.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = cell_edits.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.cell_edits TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.cell_edits TO agents_erase;

-- agents.cell_points
CREATE TABLE agents.cell_points (
    cell_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    answer text NOT NULL,
    value text NOT NULL,
    quote text NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    doubt text DEFAULT ''::text NOT NULL,
    CONSTRAINT cell_points_answer_check CHECK ((answer <> ''::text)),
    CONSTRAINT cell_points_quote_check CHECK ((quote <> ''::text))
);

ALTER TABLE ONLY agents.cell_points
    ADD CONSTRAINT cell_points_pkey PRIMARY KEY (cell_id, number);

ALTER TABLE ONLY agents.cell_points
    ADD CONSTRAINT cell_points_cell_id_fkey FOREIGN KEY (cell_id) REFERENCES agents.table_cells(id);

ALTER TABLE agents.cell_points ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.cell_points FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.cell_points FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.cell_points TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.cell_points AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.cell_points FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = cell_points.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = cell_points.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.cell_points TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.cell_points TO agents_erase;

-- agents.tasks
CREATE TABLE agents.tasks (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    thread_id uuid NOT NULL,
    started_by uuid NOT NULL,
    body text NOT NULL,
    confirmed boolean NOT NULL,
    recipe text NOT NULL,
    recipe_version integer NOT NULL,
    status text DEFAULT 'working'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    removed integer DEFAULT 0 NOT NULL,
    events integer DEFAULT 0 NOT NULL,
    turns integer DEFAULT 0 NOT NULL,
    calls integer DEFAULT 0 NOT NULL,
    input_tokens bigint DEFAULT 0 NOT NULL,
    output_tokens bigint DEFAULT 0 NOT NULL,
    full_context boolean DEFAULT false NOT NULL,
    reminded boolean DEFAULT false NOT NULL,
    heard integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    segment_from integer DEFAULT 0 NOT NULL,
    segments integer DEFAULT 1 NOT NULL,
    kept integer[] DEFAULT '{}'::integer[] NOT NULL,
    CONSTRAINT tasks_body_check CHECK ((body <> ''::text)),
    CONSTRAINT tasks_status_check CHECK ((status = ANY (ARRAY['working'::text, 'waiting'::text, 'answered'::text, 'nothing_found'::text, 'refused'::text, 'needs_confirmation'::text, 'stopped'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.tasks
    ADD CONSTRAINT tasks_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.tasks
    ADD CONSTRAINT tasks_pkey PRIMARY KEY (id);

CREATE INDEX tasks_firm_id_matter_id_created_at_idx ON agents.tasks USING btree (firm_id, matter_id, created_at DESC);

CREATE INDEX tasks_thread_id_created_at_idx ON agents.tasks USING btree (thread_id, created_at);

ALTER TABLE agents.tasks ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.tasks FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON agents.tasks FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.tasks TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.tasks AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.tasks FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.tasks FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.tasks FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = tasks.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = tasks.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.tasks FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{working,waiting}');

GRANT UPDATE(calls) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(events) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(finished_at) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(full_context) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(heard) ON TABLE agents.tasks TO app_agents;

GRANT SELECT(id) ON TABLE agents.tasks TO agents_stop;

GRANT UPDATE(input_tokens) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(kept) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(output_tokens) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(problem) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(reminded) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(removed) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(segment_from) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(segments) ON TABLE agents.tasks TO app_agents;

GRANT UPDATE(status) ON TABLE agents.tasks TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.tasks TO agents_stop;
GRANT UPDATE(status) ON TABLE agents.tasks TO agents_erase;

GRANT UPDATE(turns) ON TABLE agents.tasks TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.tasks TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.tasks TO agents_erase;

-- agents.events
CREATE TABLE agents.events (
    task_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    key text NOT NULL,
    kind text NOT NULL,
    data jsonb NOT NULL,
    at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT events_check CHECK (((kind <> 'paragraph'::text) OR (jsonb_array_length((data -> 'sources'::text)) > 0))),
    CONSTRAINT events_kind_check CHECK ((kind = ANY (ARRAY['step'::text, 'note'::text, 'plan'::text, 'message'::text, 'question'::text, 'reply'::text, 'paragraph'::text, 'part'::text, 'table'::text, 'draft'::text, 'contract'::text])))
);

ALTER TABLE ONLY agents.events
    ADD CONSTRAINT events_pkey PRIMARY KEY (task_id, number);

ALTER TABLE ONLY agents.events
    ADD CONSTRAINT events_task_id_key_key UNIQUE (task_id, key);

ALTER TABLE ONLY agents.events
    ADD CONSTRAINT events_task_id_matter_id_fkey FOREIGN KEY (task_id, matter_id) REFERENCES agents.tasks(id, matter_id);

ALTER TABLE agents.events ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.events FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.events TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.events AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.events FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = events.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = events.matter_id))))));

GRANT UPDATE(data) ON TABLE agents.events TO agents_erase;

GRANT SELECT,INSERT ON TABLE agents.events TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.events TO agents_erase;

-- agents.steps
CREATE TABLE agents.steps (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    task_id uuid NOT NULL,
    turn integer NOT NULL,
    "position" integer NOT NULL,
    call_id text NOT NULL,
    tool text NOT NULL,
    input jsonb NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    result text DEFAULT ''::text NOT NULL,
    labels integer[] DEFAULT '{}'::integer[] NOT NULL,
    CONSTRAINT steps_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'waiting'::text, 'done'::text, 'failed'::text])))
);

ALTER TABLE ONLY agents.steps
    ADD CONSTRAINT steps_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.steps
    ADD CONSTRAINT steps_task_id_turn_position_key UNIQUE (task_id, turn, "position");

ALTER TABLE ONLY agents.steps
    ADD CONSTRAINT steps_task_id_matter_id_fkey FOREIGN KEY (task_id, matter_id) REFERENCES agents.tasks(id, matter_id);

ALTER TABLE agents.steps ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.steps FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.steps FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.steps TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.steps AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.steps FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = steps.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = steps.matter_id))))));

GRANT UPDATE(input) ON TABLE agents.steps TO agents_erase;

GRANT UPDATE(labels) ON TABLE agents.steps TO app_agents;

GRANT UPDATE(result) ON TABLE agents.steps TO app_agents;
GRANT UPDATE(result) ON TABLE agents.steps TO agents_erase;

GRANT UPDATE(status) ON TABLE agents.steps TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.steps TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.steps TO agents_erase;

-- agents.task_parts
CREATE TABLE agents.task_parts (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    task_id uuid NOT NULL,
    step_id uuid NOT NULL,
    "position" integer NOT NULL,
    file_id uuid NOT NULL,
    title text NOT NULL,
    covers text NOT NULL,
    current uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT task_parts_covers_check CHECK ((covers <> ''::text))
);

ALTER TABLE ONLY agents.task_parts
    ADD CONSTRAINT task_parts_id_matter_id_key UNIQUE (id, matter_id);

ALTER TABLE ONLY agents.task_parts
    ADD CONSTRAINT task_parts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.task_parts
    ADD CONSTRAINT task_parts_step_id_file_id_key UNIQUE (step_id, file_id);

ALTER TABLE ONLY agents.task_parts
    ADD CONSTRAINT task_parts_step_id_fkey FOREIGN KEY (step_id) REFERENCES agents.steps(id);

ALTER TABLE ONLY agents.task_parts
    ADD CONSTRAINT task_parts_task_id_matter_id_fkey FOREIGN KEY (task_id, matter_id) REFERENCES agents.tasks(id, matter_id);

CREATE INDEX task_parts_task_id_position_idx ON agents.task_parts USING btree (task_id, "position");

ALTER TABLE agents.task_parts ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.task_parts FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.task_parts FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.task_parts TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.task_parts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.task_parts FOR SELECT TO agents_stop USING (true);

CREATE POLICY visible ON agents.task_parts FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = task_parts.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = task_parts.matter_id))))));

GRANT UPDATE(current) ON TABLE agents.task_parts TO app_agents;

GRANT SELECT(id) ON TABLE agents.task_parts TO agents_stop;

GRANT SELECT(task_id) ON TABLE agents.task_parts TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.task_parts TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.task_parts TO agents_erase;

-- agents.part_versions
CREATE TABLE agents.part_versions (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    part_id uuid NOT NULL,
    kind text NOT NULL,
    asked text DEFAULT ''::text NOT NULL,
    asked_by uuid,
    read_to integer DEFAULT 0 NOT NULL,
    removed integer DEFAULT 0 NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT part_versions_check CHECK (((kind = 'first'::text) OR (asked <> ''::text))),
    CONSTRAINT part_versions_kind_check CHECK ((kind = ANY (ARRAY['first'::text, 'question'::text, 'improve'::text]))),
    CONSTRAINT part_versions_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'working'::text, 'reported'::text, 'nothing'::text, 'refused'::text, 'failed'::text, 'stopped'::text])))
);

ALTER TABLE ONLY agents.part_versions
    ADD CONSTRAINT part_versions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.part_versions
    ADD CONSTRAINT part_versions_part_id_matter_id_fkey FOREIGN KEY (part_id, matter_id) REFERENCES agents.task_parts(id, matter_id);

CREATE INDEX part_versions_part_id_created_at_idx ON agents.part_versions USING btree (part_id, created_at);

ALTER TABLE agents.part_versions ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.part_versions FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.part_versions FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.part_versions TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.part_versions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY stop_only ON agents.part_versions FOR SELECT TO agents_stop USING (true);

CREATE POLICY stop_only_change ON agents.part_versions FOR UPDATE TO agents_stop USING (true);

CREATE POLICY visible ON agents.part_versions FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = part_versions.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = part_versions.matter_id))))));

CREATE TRIGGER stop_only BEFORE UPDATE ON agents.part_versions FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{queued,working}');

GRANT UPDATE(finished_at) ON TABLE agents.part_versions TO app_agents;

GRANT SELECT(id) ON TABLE agents.part_versions TO agents_stop;

GRANT SELECT(kind) ON TABLE agents.part_versions TO agents_stop;

GRANT SELECT(part_id) ON TABLE agents.part_versions TO agents_stop;

GRANT UPDATE(read_to) ON TABLE agents.part_versions TO app_agents;

GRANT UPDATE(removed) ON TABLE agents.part_versions TO app_agents;

GRANT UPDATE(status) ON TABLE agents.part_versions TO app_agents;
GRANT SELECT(status),UPDATE(status) ON TABLE agents.part_versions TO agents_stop;

GRANT SELECT,INSERT ON TABLE agents.part_versions TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.part_versions TO agents_erase;

-- agents.part_points
CREATE TABLE agents.part_points (
    version_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    body text NOT NULL,
    sources jsonb NOT NULL,
    warning text DEFAULT ''::text NOT NULL,
    CONSTRAINT part_points_body_check CHECK ((body <> ''::text)),
    CONSTRAINT part_points_sources_check CHECK ((jsonb_array_length(sources) > 0))
);

ALTER TABLE ONLY agents.part_points
    ADD CONSTRAINT part_points_pkey PRIMARY KEY (version_id, number);

ALTER TABLE ONLY agents.part_points
    ADD CONSTRAINT part_points_version_id_fkey FOREIGN KEY (version_id) REFERENCES agents.part_versions(id);

ALTER TABLE agents.part_points ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.part_points FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.part_points TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.part_points AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.part_points FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = part_points.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = part_points.matter_id))))));

GRANT UPDATE(sources) ON TABLE agents.part_points TO agents_erase;

GRANT SELECT,INSERT ON TABLE agents.part_points TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.part_points TO agents_erase;

-- agents.task_passages
CREATE TABLE agents.task_passages (
    task_id uuid NOT NULL,
    label integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    kind text NOT NULL,
    passage_id uuid NOT NULL,
    title text NOT NULL,
    body text NOT NULL,
    citations text[] DEFAULT '{}'::text[] NOT NULL,
    decided text DEFAULT ''::text NOT NULL,
    paragraph integer DEFAULT 0 NOT NULL,
    page integer DEFAULT 0 NOT NULL,
    rank integer NOT NULL,
    CONSTRAINT task_passages_kind_check CHECK ((kind = ANY (ARRAY['law'::text, 'file'::text, 'act'::text])))
);

ALTER TABLE ONLY agents.task_passages
    ADD CONSTRAINT task_passages_pkey PRIMARY KEY (task_id, label);

ALTER TABLE ONLY agents.task_passages
    ADD CONSTRAINT task_passages_task_id_passage_id_key UNIQUE (task_id, passage_id);

ALTER TABLE ONLY agents.task_passages
    ADD CONSTRAINT task_passages_task_id_matter_id_fkey FOREIGN KEY (task_id, matter_id) REFERENCES agents.tasks(id, matter_id);

ALTER TABLE agents.task_passages ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.task_passages FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.task_passages TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.task_passages AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.task_passages FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = task_passages.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = task_passages.matter_id))))));

GRANT UPDATE(body) ON TABLE agents.task_passages TO agents_erase;

GRANT UPDATE(title) ON TABLE agents.task_passages TO agents_erase;

GRANT SELECT,INSERT ON TABLE agents.task_passages TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.task_passages TO agents_erase;

-- agents.time_limits
CREATE TABLE agents.time_limits (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    file_name text NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    "position" integer NOT NULL,
    written text NOT NULL,
    sentence text NOT NULL,
    amount integer NOT NULL,
    unit text NOT NULL,
    backwards boolean NOT NULL,
    cannot text DEFAULT ''::text NOT NULL,
    start_day date,
    start_written text DEFAULT ''::text NOT NULL,
    start_by uuid,
    start_at timestamp with time zone,
    ends date,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    CONSTRAINT time_limits_cannot_check CHECK ((cannot = ANY (ARRAY[''::text, 'hours'::text, 'working_days'::text, 'clear_days'::text, 'length'::text, 'first_day'::text, 'window'::text]))),
    CONSTRAINT time_limits_check CHECK (((start_day IS NULL) = (ends IS NULL))),
    CONSTRAINT time_limits_check1 CHECK (((start_day IS NULL) OR ((start_written <> ''::text) <> (start_by IS NOT NULL)))),
    CONSTRAINT time_limits_check2 CHECK (((cannot = ''::text) OR (ends IS NULL))),
    CONSTRAINT time_limits_check3 CHECK (((review <> 'confirmed'::text) OR (ends IS NOT NULL) OR (cannot <> ''::text))),
    CONSTRAINT time_limits_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'dismissed'::text]))),
    CONSTRAINT time_limits_sentence_check CHECK ((sentence <> ''::text)),
    CONSTRAINT time_limits_unit_check CHECK ((unit = ANY (ARRAY['hour'::text, 'day'::text, 'week'::text, 'month'::text, 'year'::text]))),
    CONSTRAINT time_limits_written_check CHECK ((written <> ''::text))
);

ALTER TABLE ONLY agents.time_limits
    ADD CONSTRAINT time_limits_pkey PRIMARY KEY (id);

CREATE INDEX time_limits_file_id_position_idx ON agents.time_limits USING btree (file_id, "position");

CREATE INDEX time_limits_firm_id_matter_id_ends_idx ON agents.time_limits USING btree (firm_id, matter_id, ends);

ALTER TABLE agents.time_limits ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.time_limits FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.time_limits FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.time_limits TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.time_limits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.time_limits FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = time_limits.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = time_limits.matter_id))))));

GRANT UPDATE(ends) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(review) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(reviewed_at) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(reviewed_by) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(start_at) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(start_by) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(start_day) ON TABLE agents.time_limits TO app_agents;

GRANT UPDATE(start_written) ON TABLE agents.time_limits TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.time_limits TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.time_limits TO agents_erase;

-- agents.date_checks
CREATE TABLE agents.date_checks (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    date_id uuid,
    kind text NOT NULL,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    time_limit_id uuid,
    CONSTRAINT date_checks_about_one CHECK (((num_nonnulls(date_id, time_limit_id) = 1) AND ((kind = 'time_limit'::text) = (time_limit_id IS NOT NULL)))),
    CONSTRAINT date_checks_kind_check CHECK ((kind = ANY (ARRAY['possible_deadline'::text, 'year_missing'::text, 'time_limit'::text]))),
    CONSTRAINT date_checks_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'dismissed'::text])))
);

ALTER TABLE ONLY agents.date_checks
    ADD CONSTRAINT date_checks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agents.date_checks
    ADD CONSTRAINT date_checks_date_id_fkey FOREIGN KEY (date_id) REFERENCES agents.dates(id);

ALTER TABLE ONLY agents.date_checks
    ADD CONSTRAINT date_checks_time_limit_id_fkey FOREIGN KEY (time_limit_id) REFERENCES agents.time_limits(id);

CREATE INDEX date_checks_firm_id_matter_id_idx ON agents.date_checks USING btree (firm_id, matter_id);

CREATE INDEX date_checks_time_limit_id_idx ON agents.date_checks USING btree (time_limit_id);

ALTER TABLE agents.date_checks ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.date_checks FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY change ON agents.date_checks FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.date_checks TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.date_checks AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.date_checks FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = date_checks.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = date_checks.matter_id))))));

GRANT UPDATE(review) ON TABLE agents.date_checks TO app_agents;

GRANT UPDATE(reviewed_at) ON TABLE agents.date_checks TO app_agents;

GRANT UPDATE(reviewed_by) ON TABLE agents.date_checks TO app_agents;

GRANT SELECT,INSERT ON TABLE agents.date_checks TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.date_checks TO agents_erase;

-- agents.turns
CREATE TABLE agents.turns (
    task_id uuid NOT NULL,
    number integer NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    content jsonb NOT NULL
);

ALTER TABLE ONLY agents.turns
    ADD CONSTRAINT turns_pkey PRIMARY KEY (task_id, number);

ALTER TABLE ONLY agents.turns
    ADD CONSTRAINT turns_task_id_matter_id_fkey FOREIGN KEY (task_id, matter_id) REFERENCES agents.tasks(id, matter_id);

ALTER TABLE agents.turns ENABLE ROW LEVEL SECURITY;

CREATE POLICY add ON agents.turns FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY erase ON agents.turns TO agents_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON agents.turns AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY visible ON agents.turns FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = turns.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = turns.matter_id))))));

GRANT SELECT,INSERT ON TABLE agents.turns TO app_agents;
GRANT SELECT,DELETE ON TABLE agents.turns TO agents_erase;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'agents' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS agents.%I CASCADE' ELSE 'DROP TABLE IF EXISTS agents.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'agents' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
