-- +goose Up
-- Up to when a person has looked at the news behind the bell. Only they see it.
CREATE TABLE agents.waiting_seen (
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    seen_until timestamp with time zone NOT NULL,
    PRIMARY KEY (firm_id, person_id)
);
ALTER TABLE agents.waiting_seen ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON agents.waiting_seen TO app_agents
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
GRANT SELECT, INSERT, UPDATE ON agents.waiting_seen TO app_agents;

-- +goose Down
DROP TABLE agents.waiting_seen;
