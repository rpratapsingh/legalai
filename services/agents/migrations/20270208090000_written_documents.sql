-- +goose Up
-- A document legalAI wrote for one lawyer, such as a letter. It is theirs alone until
-- they add it to the matter. Every save is a new version; none is ever changed.
CREATE TABLE agents.written_documents (
    id uuid PRIMARY KEY,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    thread_id uuid NOT NULL,
    task_id uuid NOT NULL UNIQUE REFERENCES agents.tasks (id),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    open integer NOT NULL CHECK (open >= 0),
    ready_by uuid,
    ready_at timestamp with time zone,
    added_by uuid,
    added_at timestamp with time zone,
    UNIQUE (id, matter_id),
    CHECK ((ready_by IS NULL) = (ready_at IS NULL)),
    CHECK ((added_by IS NULL) = (added_at IS NULL)),
    CONSTRAINT written_documents_ready_check CHECK (ready_at IS NULL OR open = 0)
);
CREATE INDEX written_documents_matter_idx ON agents.written_documents (firm_id, matter_id, made_at DESC);
ALTER TABLE agents.written_documents ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.written_documents FOR SELECT TO app_agents
    USING (firm_id = (SELECT core.my_firm()) AND (made_by = (SELECT core.me()) OR added_at IS NOT NULL)
        AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = written_documents.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = written_documents.matter_id));
CREATE POLICY add ON agents.written_documents FOR INSERT TO app_agents
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND made_by = (SELECT core.me()) AND added_at IS NULL);
CREATE POLICY change ON agents.written_documents FOR UPDATE TO app_agents
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND (made_by = (SELECT core.me()) OR added_at IS NOT NULL));
CREATE POLICY erase ON agents.written_documents TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.written_documents AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT, UPDATE (title, version, open, ready_by, ready_at, added_by, added_at) ON agents.written_documents TO app_agents;
GRANT SELECT, DELETE, UPDATE (open, ready_by, ready_at) ON agents.written_documents TO agents_erase;

CREATE TABLE agents.written_versions (
    id uuid PRIMARY KEY,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    document_id uuid NOT NULL,
    number integer NOT NULL CHECK (number > 0),
    copy_of integer, -- the earlier version it brought back
    blocks jsonb NOT NULL,
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    UNIQUE (document_id, number),
    FOREIGN KEY (document_id, matter_id) REFERENCES agents.written_documents (id, matter_id),
    CHECK (jsonb_typeof(blocks) = 'array'),
    CONSTRAINT written_versions_sourced_check CHECK (NOT jsonb_path_exists(blocks, '$[*] ? (@.state == "sourced" && !exists(@.sources[0]))'))
);
CREATE INDEX written_versions_matter_idx ON agents.written_versions (firm_id, matter_id);
ALTER TABLE agents.written_versions ENABLE ROW LEVEL SECURITY;
-- Who sees the document sees its versions: the inner query runs under the rules above.
CREATE POLICY visible ON agents.written_versions FOR SELECT TO app_agents
    USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM agents.written_documents d WHERE d.id = document_id AND d.matter_id = written_versions.matter_id));
CREATE POLICY add ON agents.written_versions FOR INSERT TO app_agents
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND made_by = (SELECT core.me()) AND EXISTS (SELECT 1 FROM agents.written_documents d WHERE d.id = document_id AND d.matter_id = written_versions.matter_id));
CREATE POLICY erase ON agents.written_versions TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.written_versions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON agents.written_versions TO app_agents;
GRANT SELECT, DELETE, UPDATE (blocks) ON agents.written_versions TO agents_erase;

ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract', 'proposed_plan', 'plan_decision', 'counterpoint', 'second_reading', 'written_document']));

-- +goose Down
DELETE FROM agents.events WHERE kind = 'written_document';
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract', 'proposed_plan', 'plan_decision', 'counterpoint', 'second_reading']));
DROP TABLE agents.written_versions;
DROP TABLE agents.written_documents;
