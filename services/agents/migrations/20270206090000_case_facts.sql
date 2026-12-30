-- +goose Up
-- The matter's memory notes become its case facts. Each keeps the passages it came
-- from; one with none is in a lawyer's own words, guides an answer and is never cited.
ALTER TABLE agents.notes RENAME TO facts;
ALTER TABLE agents.facts RENAME CONSTRAINT notes_pkey TO facts_pkey;
ALTER TABLE agents.facts RENAME CONSTRAINT notes_check TO facts_check;
ALTER TABLE agents.facts RENAME CONSTRAINT notes_check1 TO facts_check1;
ALTER TABLE agents.facts RENAME CONSTRAINT notes_state_check TO facts_state_check;
ALTER TABLE agents.facts RENAME CONSTRAINT notes_text_check TO facts_text_check;
ALTER INDEX agents.notes_matter_id_created_at_idx RENAME TO facts_matter_id_created_at_idx;
ALTER TABLE agents.facts ADD COLUMN sources jsonb DEFAULT '[]' NOT NULL,
  ADD CONSTRAINT facts_sources_check CHECK (jsonb_typeof(sources) = 'array' AND jsonb_array_length(sources) <= 8);

-- A fact one person left out of one thread. Nobody else's answers change.
CREATE TABLE agents.facts_left_out (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    fact_id uuid NOT NULL REFERENCES agents.facts (id) ON DELETE CASCADE,
    thread_id uuid NOT NULL,
    person_id uuid NOT NULL,
    PRIMARY KEY (fact_id, thread_id, person_id)
);
CREATE INDEX facts_left_out_matter_idx ON agents.facts_left_out (firm_id, matter_id);
ALTER TABLE agents.facts_left_out ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON agents.facts_left_out TO app_agents
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()) AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = facts_left_out.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = facts_left_out.matter_id))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()) AND EXISTS (SELECT 1 FROM agents.facts f WHERE f.id = fact_id AND f.matter_id = facts_left_out.matter_id));
CREATE POLICY erase ON agents.facts_left_out TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.facts_left_out AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT, DELETE ON agents.facts_left_out TO app_agents;
GRANT SELECT, DELETE ON agents.facts_left_out TO agents_erase;

-- +goose Down
DROP TABLE agents.facts_left_out;
ALTER TABLE agents.facts DROP CONSTRAINT facts_sources_check, DROP COLUMN sources;
ALTER INDEX agents.facts_matter_id_created_at_idx RENAME TO notes_matter_id_created_at_idx;
ALTER TABLE agents.facts RENAME CONSTRAINT facts_text_check TO notes_text_check;
ALTER TABLE agents.facts RENAME CONSTRAINT facts_state_check TO notes_state_check;
ALTER TABLE agents.facts RENAME CONSTRAINT facts_check1 TO notes_check1;
ALTER TABLE agents.facts RENAME CONSTRAINT facts_check TO notes_check;
ALTER TABLE agents.facts RENAME CONSTRAINT facts_pkey TO notes_pkey;
ALTER TABLE agents.facts RENAME TO notes;
