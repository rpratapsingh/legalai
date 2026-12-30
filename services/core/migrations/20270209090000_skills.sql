-- +goose Up
-- Instructions a person saves under a name and runs from the ask box, with a format to
-- follow if they gave one. Only that person sees them. Shared with the firm, a copy goes
-- into the firm library as a suggestion with the same ID.
CREATE TABLE core.skills (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    name text NOT NULL CHECK (name <> '' AND length(name) <= 80),
    text text NOT NULL CHECK (text <> '' AND length(text) <= 2000),
    format text DEFAULT '' NOT NULL CHECK (length(format) <= 12000),
    from_matter boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (firm_id, id),
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
CREATE UNIQUE INDEX skills_name_idx ON core.skills (firm_id, person_id, lower(name));
ALTER TABLE core.skills ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.skills TO app_core
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
GRANT SELECT, INSERT, DELETE ON core.skills TO app_core;
GRANT UPDATE (name, text, format, from_matter) ON core.skills TO app_core;
ALTER TABLE core.library_items DROP CONSTRAINT library_items_kind_check,
    ADD CONSTRAINT library_items_kind_check CHECK (kind = ANY (ARRAY['template', 'clause', 'playbook', 'skill']));

-- +goose Down
-- Skills in the firm library go too, since the older schema has no such kind.
UPDATE core.library_items SET retired_at = NULL, live_version = NULL WHERE kind = 'skill';
DELETE FROM core.library_versions v USING core.library_items i WHERE i.id = v.item_id AND i.kind = 'skill';
DELETE FROM core.library_items WHERE kind = 'skill';
ALTER TABLE core.library_items DROP CONSTRAINT library_items_kind_check,
    ADD CONSTRAINT library_items_kind_check CHECK (kind = ANY (ARRAY['template', 'clause', 'playbook']));
DROP TABLE core.skills;
