-- +goose Up
-- Dates a lawyer adds to a matter's timeline themselves, such as a hearing fixed
-- in court. They are marked as the lawyer's, never as found in a file.
CREATE TABLE agents.added_dates (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    day date NOT NULL,
    sentence text NOT NULL CHECK (sentence <> '' AND length(sentence) <= 500),
    added_by uuid NOT NULL,
    added_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, id)
);
CREATE INDEX added_dates_matter_idx ON agents.added_dates (firm_id, matter_id, day);
ALTER TABLE agents.added_dates ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.added_dates FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = added_dates.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = added_dates.matter_id));
CREATE POLICY add ON agents.added_dates FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND added_by = (SELECT core.me()));
CREATE POLICY remove ON agents.added_dates FOR DELETE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY erase ON agents.added_dates TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.added_dates AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT, DELETE ON agents.added_dates TO app_agents;
GRANT SELECT, DELETE ON agents.added_dates TO agents_erase;

-- +goose Down
DROP TABLE agents.added_dates;
