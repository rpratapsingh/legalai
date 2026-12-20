-- +goose Up
-- What the AI keeps in mind about one matter. A person writes a note, or saves
-- one the agent proposed. A note guides the work and is never a source.
CREATE TABLE agents.notes (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, text text NOT NULL CHECK (text <> '' AND length(text) <= 500),
  state text NOT NULL CHECK (state IN ('proposed','saved')), task_id uuid, -- the work that proposed it
  saved_by uuid, created_at timestamptz NOT NULL DEFAULT now(), changed_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((state = 'saved') = (saved_by IS NOT NULL)), CHECK (state = 'saved' OR task_id IS NOT NULL));
CREATE INDEX ON agents.notes (project_id, created_at);
ALTER TABLE agents.notes ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.notes FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = notes.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = notes.project_id));
CREATE POLICY add ON agents.notes FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id) AND (saved_by IS NULL OR saved_by = (SELECT core.me())));
CREATE POLICY change ON agents.notes FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id)) WITH CHECK (saved_by = (SELECT core.me()));
CREATE POLICY remove ON agents.notes FOR DELETE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT SELECT, INSERT, DELETE ON agents.notes TO app_agents;
GRANT UPDATE (text, state, saved_by, changed_at) ON agents.notes TO app_agents;
-- +goose Down
DROP TABLE agents.notes;
