-- +goose Up
-- The corpus schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA corpus TO app_corpus;

-- corpus.acts
CREATE TABLE corpus.acts (
    id uuid NOT NULL,
    key text NOT NULL,
    title text NOT NULL,
    number text DEFAULT ''::text NOT NULL,
    invented boolean NOT NULL,
    source text NOT NULL,
    source_url text NOT NULL,
    read_on date NOT NULL,
    checked_until date NOT NULL,
    approved_by text NOT NULL,
    approved_on date,
    approval text NOT NULL,
    loaded_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT acts_check CHECK (((invented AND (title ~~ 'Invented %'::text)) OR ((NOT invented) AND (approved_by <> ''::text) AND (approved_on IS NOT NULL) AND (approval <> ''::text) AND (source_url ~~ 'https://%'::text)))),
    CONSTRAINT acts_source_check CHECK ((source <> ''::text))
);

ALTER TABLE ONLY corpus.acts
    ADD CONSTRAINT acts_key_key UNIQUE (key);

ALTER TABLE ONLY corpus.acts
    ADD CONSTRAINT acts_pkey PRIMARY KEY (id);

GRANT SELECT,INSERT,UPDATE ON TABLE corpus.acts TO app_corpus;

-- corpus.act_sections
CREATE TABLE corpus.act_sections (
    id uuid NOT NULL,
    act_id uuid NOT NULL,
    number text NOT NULL,
    "position" integer NOT NULL,
    heading text NOT NULL,
    starts date NOT NULL,
    ends date,
    state text NOT NULL,
    changed_by text DEFAULT ''::text NOT NULL,
    became text DEFAULT ''::text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    current boolean DEFAULT true NOT NULL,
    CONSTRAINT act_sections_check CHECK ((ends > starts)),
    CONSTRAINT act_sections_check1 CHECK (((body <> ''::text) = (state = ANY (ARRAY['in_force'::text, 'not_yet'::text])))),
    CONSTRAINT act_sections_check2 CHECK (((became <> ''::text) = (state = 'renumbered'::text))),
    CONSTRAINT act_sections_state_check CHECK ((state = ANY (ARRAY['in_force'::text, 'not_yet'::text, 'struck_down'::text, 'omitted'::text, 'renumbered'::text, 'unknown'::text])))
);

ALTER TABLE ONLY corpus.act_sections
    ADD CONSTRAINT act_sections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.act_sections
    ADD CONSTRAINT act_sections_act_id_fkey FOREIGN KEY (act_id) REFERENCES corpus.acts(id);

CREATE UNIQUE INDEX act_sections_act_id_number_starts_idx ON corpus.act_sections USING btree (act_id, number, starts) WHERE current;

GRANT SELECT,INSERT,UPDATE ON TABLE corpus.act_sections TO app_corpus;

-- corpus.citator_runs
CREATE TABLE corpus.citator_runs (
    id bigint NOT NULL,
    finished_at timestamp with time zone DEFAULT now() NOT NULL,
    judgments integer NOT NULL,
    latest date NOT NULL,
    rules integer NOT NULL
);

ALTER TABLE corpus.citator_runs ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME corpus.citator_runs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY corpus.citator_runs
    ADD CONSTRAINT citator_runs_pkey PRIMARY KEY (id);

GRANT SELECT,INSERT ON TABLE corpus.citator_runs TO app_corpus;

-- corpus.code_decisions
CREATE TABLE corpus.code_decisions (
    id bigint NOT NULL,
    item_id uuid NOT NULL,
    decision text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    reviewer text NOT NULL,
    at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT code_decisions_decision_check CHECK ((decision = ANY (ARRAY['confirmed'::text, 'rejected'::text, 'open'::text]))),
    CONSTRAINT code_decisions_reviewer_check CHECK ((reviewer <> ''::text))
);

ALTER TABLE corpus.code_decisions ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME corpus.code_decisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY corpus.code_decisions
    ADD CONSTRAINT code_decisions_pkey PRIMARY KEY (id);

CREATE INDEX code_decisions_item_id_id_idx ON corpus.code_decisions USING btree (item_id, id);

GRANT SELECT,INSERT ON TABLE corpus.code_decisions TO app_corpus;

-- corpus.codes
CREATE TABLE corpus.codes (
    code text NOT NULL,
    title text NOT NULL,
    act text NOT NULL,
    source_url text NOT NULL,
    source_sha256 text NOT NULL,
    edition text NOT NULL
);

ALTER TABLE ONLY corpus.codes
    ADD CONSTRAINT codes_pkey PRIMARY KEY (code);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.codes TO app_corpus;

-- corpus.code_changes
CREATE TABLE corpus.code_changes (
    id uuid NOT NULL,
    old_code text NOT NULL,
    new_code text NOT NULL,
    changeover date NOT NULL,
    rule text NOT NULL,
    rule_source text NOT NULL,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by text DEFAULT ''::text NOT NULL,
    reviewed_at timestamp with time zone,
    CONSTRAINT code_changes_check CHECK (((review = 'open'::text) = (reviewed_by = ''::text))),
    CONSTRAINT code_changes_check1 CHECK (((review = 'open'::text) = (reviewed_at IS NULL))),
    CONSTRAINT code_changes_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'rejected'::text]))),
    CONSTRAINT code_changes_rule_check CHECK ((rule <> ''::text))
);

ALTER TABLE ONLY corpus.code_changes
    ADD CONSTRAINT code_changes_new_code_key UNIQUE (new_code);

ALTER TABLE ONLY corpus.code_changes
    ADD CONSTRAINT code_changes_old_code_key UNIQUE (old_code);

ALTER TABLE ONLY corpus.code_changes
    ADD CONSTRAINT code_changes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.code_changes
    ADD CONSTRAINT code_changes_new_code_fkey FOREIGN KEY (new_code) REFERENCES corpus.codes(code);

ALTER TABLE ONLY corpus.code_changes
    ADD CONSTRAINT code_changes_old_code_fkey FOREIGN KEY (old_code) REFERENCES corpus.codes(code);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.code_changes TO app_corpus;

-- corpus.judgments
CREATE TABLE corpus.judgments (
    id uuid NOT NULL,
    source_id text NOT NULL,
    source_sha256 text NOT NULL,
    title text NOT NULL,
    court text NOT NULL,
    decided date NOT NULL,
    case_number text NOT NULL,
    outcome text NOT NULL,
    judges text[] NOT NULL,
    author text NOT NULL,
    bench_size integer NOT NULL,
    report_page integer NOT NULL,
    held_back text DEFAULT ''::text NOT NULL,
    loaded_at timestamp with time zone DEFAULT now() NOT NULL,
    searchable boolean DEFAULT true NOT NULL,
    times_cited integer DEFAULT 0 NOT NULL,
    CONSTRAINT judgments_bench_size_check CHECK ((bench_size >= 0))
);

ALTER TABLE ONLY corpus.judgments
    ADD CONSTRAINT judgments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.judgments
    ADD CONSTRAINT judgments_source_id_key UNIQUE (source_id);

GRANT SELECT,INSERT,UPDATE ON TABLE corpus.judgments TO app_corpus;

-- corpus.citation_aliases
CREATE TABLE corpus.citation_aliases (
    key text NOT NULL,
    judgment_id uuid NOT NULL,
    votes integer NOT NULL,
    against integer DEFAULT 0 NOT NULL,
    CONSTRAINT citation_aliases_votes_check CHECK ((votes > 0))
);

ALTER TABLE ONLY corpus.citation_aliases
    ADD CONSTRAINT citation_aliases_pkey PRIMARY KEY (key);

ALTER TABLE ONLY corpus.citation_aliases
    ADD CONSTRAINT citation_aliases_judgment_id_fkey FOREIGN KEY (judgment_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

CREATE INDEX citation_aliases_judgment_id_idx ON corpus.citation_aliases USING btree (judgment_id);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.citation_aliases TO app_corpus;

-- corpus.indexed
CREATE TABLE corpus.indexed (
    index_name text NOT NULL,
    judgment_id uuid NOT NULL,
    passages integer NOT NULL,
    embedding_model text NOT NULL,
    done_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY corpus.indexed
    ADD CONSTRAINT indexed_pkey PRIMARY KEY (index_name, judgment_id);

ALTER TABLE ONLY corpus.indexed
    ADD CONSTRAINT indexed_judgment_id_fkey FOREIGN KEY (judgment_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.indexed TO app_corpus;

-- corpus.judgment_citations
CREATE TABLE corpus.judgment_citations (
    key text NOT NULL,
    judgment_id uuid NOT NULL
);

ALTER TABLE ONLY corpus.judgment_citations
    ADD CONSTRAINT judgment_citations_pkey PRIMARY KEY (key);

ALTER TABLE ONLY corpus.judgment_citations
    ADD CONSTRAINT judgment_citations_judgment_id_fkey FOREIGN KEY (judgment_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

GRANT SELECT,INSERT,UPDATE ON TABLE corpus.judgment_citations TO app_corpus;

-- corpus.passages
CREATE TABLE corpus.passages (
    id uuid NOT NULL,
    judgment_id uuid NOT NULL,
    ordinal integer NOT NULL,
    paragraph integer NOT NULL,
    page_from integer NOT NULL,
    page_to integer NOT NULL,
    body text NOT NULL,
    current boolean DEFAULT true NOT NULL
);

ALTER TABLE ONLY corpus.passages
    ADD CONSTRAINT passages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.passages
    ADD CONSTRAINT passages_judgment_id_fkey FOREIGN KEY (judgment_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

CREATE INDEX passages_judgment_id_ordinal_idx ON corpus.passages USING btree (judgment_id, ordinal) WHERE current;

GRANT SELECT,INSERT,UPDATE ON TABLE corpus.passages TO app_corpus;

-- corpus.provisions
CREATE TABLE corpus.provisions (
    id uuid NOT NULL,
    code text NOT NULL,
    number text NOT NULL,
    sub text DEFAULT ''::text NOT NULL,
    page integer NOT NULL,
    CONSTRAINT provisions_number_check CHECK ((number ~ '^[0-9]{1,3}[A-Z]{0,2}$'::text)),
    CONSTRAINT provisions_page_check CHECK ((page > 0))
);

ALTER TABLE ONLY corpus.provisions
    ADD CONSTRAINT provisions_code_number_sub_key UNIQUE (code, number, sub);

ALTER TABLE ONLY corpus.provisions
    ADD CONSTRAINT provisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.provisions
    ADD CONSTRAINT provisions_code_fkey FOREIGN KEY (code) REFERENCES corpus.codes(code);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.provisions TO app_corpus;

-- corpus.provision_mappings
CREATE TABLE corpus.provision_mappings (
    id uuid NOT NULL,
    old_id uuid,
    new_id uuid,
    kind text NOT NULL,
    topic text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by text DEFAULT ''::text NOT NULL,
    reviewed_at timestamp with time zone,
    CONSTRAINT provision_mappings_check CHECK (((review = 'open'::text) = (reviewed_by = ''::text))),
    CONSTRAINT provision_mappings_check1 CHECK (((review = 'open'::text) = (reviewed_at IS NULL))),
    CONSTRAINT provision_mappings_check2 CHECK (((old_id IS NULL) = (kind = 'new'::text))),
    CONSTRAINT provision_mappings_check3 CHECK (((new_id IS NULL) = (kind = 'dropped'::text))),
    CONSTRAINT provision_mappings_check4 CHECK (((kind <> 'changed'::text) OR (note <> ''::text))),
    CONSTRAINT provision_mappings_kind_check CHECK ((kind = ANY (ARRAY['same'::text, 'changed'::text, 'split'::text, 'merged'::text, 'dropped'::text, 'new'::text]))),
    CONSTRAINT provision_mappings_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'rejected'::text]))),
    CONSTRAINT provision_mappings_topic_check CHECK ((topic <> ''::text))
);

ALTER TABLE ONLY corpus.provision_mappings
    ADD CONSTRAINT provision_mappings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.provision_mappings
    ADD CONSTRAINT provision_mappings_new_id_fkey FOREIGN KEY (new_id) REFERENCES corpus.provisions(id) ON DELETE CASCADE;

ALTER TABLE ONLY corpus.provision_mappings
    ADD CONSTRAINT provision_mappings_old_id_fkey FOREIGN KEY (old_id) REFERENCES corpus.provisions(id) ON DELETE CASCADE;

CREATE INDEX provision_mappings_new_id_idx ON corpus.provision_mappings USING btree (new_id);

CREATE INDEX provision_mappings_old_id_idx ON corpus.provision_mappings USING btree (old_id);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.provision_mappings TO app_corpus;

-- corpus.references
CREATE TABLE corpus."references" (
    passage_id uuid NOT NULL,
    cited_key text NOT NULL
);

ALTER TABLE ONLY corpus."references"
    ADD CONSTRAINT references_pkey PRIMARY KEY (passage_id, cited_key);

ALTER TABLE ONLY corpus."references"
    ADD CONSTRAINT references_passage_id_fkey FOREIGN KEY (passage_id) REFERENCES corpus.passages(id) ON DELETE CASCADE;

CREATE INDEX references_cited_key_idx ON corpus."references" USING btree (cited_key);

GRANT SELECT,INSERT ON TABLE corpus."references" TO app_corpus;

-- corpus.treatments
CREATE TABLE corpus.treatments (
    id uuid NOT NULL,
    cited_id uuid NOT NULL,
    found_in uuid NOT NULL,
    by_id uuid,
    kind text NOT NULL,
    sentence text NOT NULL,
    smaller_bench boolean DEFAULT false NOT NULL,
    review text DEFAULT 'open'::text NOT NULL,
    reviewed_by text DEFAULT ''::text NOT NULL,
    reviewed_at timestamp with time zone,
    CONSTRAINT treatments_check CHECK (((review = 'open'::text) = (reviewed_by = ''::text))),
    CONSTRAINT treatments_kind_check CHECK ((kind = ANY (ARRAY['overruled'::text, 'partly_overruled'::text, 'disapproved'::text, 'per_incuriam'::text, 'doubted'::text, 'referred'::text, 'superseded'::text, 'distinguished'::text, 'followed'::text]))),
    CONSTRAINT treatments_review_check CHECK ((review = ANY (ARRAY['open'::text, 'confirmed'::text, 'rejected'::text]))),
    CONSTRAINT treatments_sentence_check CHECK ((sentence <> ''::text))
);

ALTER TABLE ONLY corpus.treatments
    ADD CONSTRAINT treatments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.treatments
    ADD CONSTRAINT treatments_by_id_fkey FOREIGN KEY (by_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

ALTER TABLE ONLY corpus.treatments
    ADD CONSTRAINT treatments_cited_id_fkey FOREIGN KEY (cited_id) REFERENCES corpus.judgments(id) ON DELETE CASCADE;

ALTER TABLE ONLY corpus.treatments
    ADD CONSTRAINT treatments_found_in_fkey FOREIGN KEY (found_in) REFERENCES corpus.passages(id) ON DELETE CASCADE;

CREATE INDEX treatments_cited_id_idx ON corpus.treatments USING btree (cited_id);

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE corpus.treatments TO app_corpus;

-- corpus.decisions
CREATE TABLE corpus.decisions (
    id bigint NOT NULL,
    treatment_id uuid NOT NULL,
    decision text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    reviewer text NOT NULL,
    at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT decisions_decision_check CHECK ((decision = ANY (ARRAY['confirmed'::text, 'rejected'::text, 'open'::text]))),
    CONSTRAINT decisions_reviewer_check CHECK ((reviewer <> ''::text))
);

ALTER TABLE corpus.decisions ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME corpus.decisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY corpus.decisions
    ADD CONSTRAINT decisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY corpus.decisions
    ADD CONSTRAINT decisions_treatment_id_fkey FOREIGN KEY (treatment_id) REFERENCES corpus.treatments(id) ON DELETE CASCADE;

CREATE INDEX decisions_treatment_id_id_idx ON corpus.decisions USING btree (treatment_id, id);

GRANT SELECT,INSERT ON TABLE corpus.decisions TO app_corpus;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'corpus' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS corpus.%I CASCADE' ELSE 'DROP TABLE IF EXISTS corpus.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'corpus' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
