-- +goose Up
-- How the files of a matter belong together: which one replies to, changes, is
-- attached to or proves another. A relation helps to find a passage and is never
-- a source. legalAI proposes it with the words that say so; a lawyer's decision
-- is never changed by a later run.
CREATE TABLE agents.relation_runs (
    id uuid PRIMARY KEY, -- the work it ran as
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    started_by uuid NOT NULL,
    recipe_version integer NOT NULL,
    status text NOT NULL DEFAULT 'working' CHECK (status IN ('working', 'done', 'stopped', 'failed')),
    problem text NOT NULL DEFAULT '',
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    finished_at timestamp with time zone
);
CREATE INDEX relation_runs_matter_idx ON agents.relation_runs (firm_id, matter_id, created_at DESC);
ALTER TABLE agents.relation_runs ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.relation_runs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = relation_runs.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = relation_runs.matter_id));
CREATE POLICY add ON agents.relation_runs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND started_by = (SELECT core.me()));
CREATE POLICY change ON agents.relation_runs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY erase ON agents.relation_runs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.relation_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON agents.relation_runs TO app_agents;
GRANT UPDATE (status, problem, finished_at) ON agents.relation_runs TO app_agents;
GRANT SELECT, DELETE ON agents.relation_runs TO agents_erase;
CREATE POLICY stop_only ON agents.relation_runs FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.relation_runs FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.relation_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{working}');
GRANT SELECT (id, status), UPDATE (status) ON agents.relation_runs TO agents_stop;

-- What a file says about itself, read once and not again for every run. seen
-- changes when the file's words do, and then it is read again.
CREATE TABLE agents.relation_files (
    firm_id uuid NOT NULL,
    file_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    run_id uuid NOT NULL, -- the last run that read it
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'reading', 'done', 'failed', 'stopped')),
    read_to integer NOT NULL DEFAULT 0,
    seen text NOT NULL DEFAULT '',
    paper text NOT NULL DEFAULT '', -- notice, agreement, invoice and so on
    day date,
    numbers text[] NOT NULL DEFAULT '{}', -- its own reference numbers
    parties text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (firm_id, file_id)
);
CREATE INDEX relation_files_matter_idx ON agents.relation_files (firm_id, matter_id);
CREATE INDEX relation_files_run_idx ON agents.relation_files (run_id);
ALTER TABLE agents.relation_files ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.relation_files FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = relation_files.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = relation_files.matter_id));
CREATE POLICY add ON agents.relation_files FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY change ON agents.relation_files FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY erase ON agents.relation_files TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.relation_files AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON agents.relation_files TO app_agents;
GRANT UPDATE (run_id, status, read_to, seen, paper, day, numbers, parties) ON agents.relation_files TO app_agents;
GRANT SELECT, DELETE ON agents.relation_files TO agents_erase;
CREATE POLICY stop_only ON agents.relation_files FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.relation_files FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.relation_files FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'no', '{queued,reading}');
GRANT SELECT (run_id, status), UPDATE (status) ON agents.relation_files TO agents_stop;

-- Words in one file that name another paper. Most papers named are never in the
-- matter, so a mention stays until a file that fits arrives.
CREATE TABLE agents.mentions (
    firm_id uuid NOT NULL,
    id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    passage_id uuid NOT NULL,
    page integer NOT NULL,
    quote text NOT NULL CHECK (quote <> ''),
    kind text NOT NULL CHECK (kind IN ('replies_to', 'attached_to', 'changes', 'made_under', 'proves', 'decides', 'mentions')),
    turned boolean NOT NULL DEFAULT false, -- the paper named belongs to this file, as an annexure does
    paper text NOT NULL,
    day date,
    number text NOT NULL DEFAULT '',
    picked uuid,                    -- the file the model chose when no exact one was found
    tried text NOT NULL DEFAULT '', -- the files it chose from, so the same question is asked once
    PRIMARY KEY (firm_id, id)
);
CREATE INDEX mentions_matter_idx ON agents.mentions (firm_id, matter_id, file_id);
ALTER TABLE agents.mentions ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.mentions FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = mentions.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = mentions.matter_id));
CREATE POLICY add ON agents.mentions FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY change ON agents.mentions FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY remove ON agents.mentions FOR DELETE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY erase ON agents.mentions TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.mentions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT, DELETE ON agents.mentions TO app_agents;
GRANT UPDATE (picked, tried) ON agents.mentions TO app_agents;
GRANT SELECT, DELETE ON agents.mentions TO agents_erase;
GRANT UPDATE (picked, tried) ON agents.mentions TO agents_erase;

CREATE TABLE agents.file_relations (
    firm_id uuid NOT NULL,
    id uuid NOT NULL,
    matter_id uuid NOT NULL,
    from_file uuid NOT NULL, -- "from replies to to"
    to_file uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('replies_to', 'attached_to', 'changes', 'made_under', 'proves', 'decides', 'mentions')),
    state text NOT NULL CHECK (state IN ('exact', 'unclear', 'confirmed', 'dismissed')),
    found_by text NOT NULL CHECK (found_by IN ('run', 'lawyer')),
    in_file uuid,    -- which of the two holds the words
    passage_id uuid,
    page integer,
    quote text NOT NULL DEFAULT '',
    decided_by uuid,
    decided_at timestamp with time zone,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, id),
    CHECK (from_file <> to_file),
    CHECK (found_by = 'lawyer' OR quote <> '' AND passage_id IS NOT NULL AND page IS NOT NULL AND in_file IN (from_file, to_file)),
    CHECK ((state IN ('confirmed', 'dismissed')) = (decided_by IS NOT NULL)),
    CHECK (found_by = 'run' OR state IN ('confirmed', 'dismissed'))
);
CREATE INDEX file_relations_matter_idx ON agents.file_relations (firm_id, matter_id);
ALTER TABLE agents.file_relations ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.file_relations FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = file_relations.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = file_relations.matter_id));
CREATE POLICY add ON agents.file_relations FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY change ON agents.file_relations FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY remove ON agents.file_relations FOR DELETE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND state IN ('exact', 'unclear'));
CREATE POLICY erase ON agents.file_relations TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.file_relations AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT, DELETE ON agents.file_relations TO app_agents;
GRANT UPDATE (kind, state, in_file, passage_id, page, quote, decided_by, decided_at) ON agents.file_relations TO app_agents;
GRANT SELECT, DELETE ON agents.file_relations TO agents_erase;

-- +goose Down
DROP TABLE agents.file_relations, agents.mentions, agents.relation_files, agents.relation_runs;
