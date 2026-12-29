-- +goose Up
-- Each time legalAI goes over a whole matter: the chronology and problem runs it
-- started, and the case summary it wrote. Each paragraph of the summary keeps
-- the passages it quotes; one that failed its checks is counted, never kept.
CREATE TABLE agents.briefs (
    id uuid NOT NULL, -- the work it ran as
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    started_by uuid NOT NULL,
    asked boolean NOT NULL DEFAULT false, -- a lawyer pressed for it
    status text NOT NULL DEFAULT 'working' CHECK (status IN ('working', 'done', 'failed', 'skipped')),
    chronology_run uuid,
    problem_run uuid,
    paragraphs jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(paragraphs) = 'array'),
    removed integer NOT NULL DEFAULT 0,
    recipe_version integer NOT NULL DEFAULT 0,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    finished_at timestamp with time zone,
    PRIMARY KEY (firm_id, id)
);
CREATE INDEX briefs_matter_idx ON agents.briefs (firm_id, matter_id, created_at DESC);
ALTER TABLE agents.briefs ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.briefs FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = briefs.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = briefs.matter_id));
CREATE POLICY add ON agents.briefs FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND started_by = (SELECT core.me()));
CREATE POLICY change ON agents.briefs FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND started_by = (SELECT core.me()));
CREATE POLICY erase ON agents.briefs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.briefs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON agents.briefs TO app_agents;
GRANT UPDATE (status, chronology_run, problem_run, paragraphs, removed, recipe_version, finished_at) ON agents.briefs TO app_agents;
GRANT SELECT, DELETE ON agents.briefs TO agents_erase;

-- +goose Down
DROP TABLE agents.briefs;
