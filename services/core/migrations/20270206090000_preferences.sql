-- +goose Up
-- How one person likes answers written, such as "Begin with the conclusion". Only that
-- person sees them, and they count in every thread of theirs.
CREATE TABLE core.preferences (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    text text NOT NULL CHECK (text <> '' AND length(text) <= 200),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (firm_id, id),
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
CREATE INDEX preferences_person_idx ON core.preferences (firm_id, person_id, created_at);
ALTER TABLE core.preferences ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.preferences TO app_core
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
GRANT SELECT, INSERT, DELETE ON core.preferences TO app_core;

-- +goose Down
DROP TABLE core.preferences;
