-- +goose Up
-- A long task goes on in a fresh conversation when the model's memory fills. The
-- old turns stay here; the new segment starts at segment_from and keeps these passages.
ALTER TABLE agents.tasks ADD COLUMN segment_from int NOT NULL DEFAULT 0, ADD COLUMN segments int NOT NULL DEFAULT 1, ADD COLUMN kept int[] NOT NULL DEFAULT '{}';
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph','part'));
-- A part is one file read for one question, with a record of its own.
CREATE TABLE agents.task_parts (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, task_id uuid NOT NULL, step_id uuid NOT NULL REFERENCES agents.steps,
  position int NOT NULL, document_id uuid NOT NULL, title text NOT NULL, covers text NOT NULL CHECK (covers <> ''),
  current uuid, -- the version in use; empty until the first one has reported
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (task_id, project_id) REFERENCES agents.tasks (id, project_id), UNIQUE (step_id, document_id), UNIQUE (id, project_id));
CREATE INDEX ON agents.task_parts (task_id, position);
-- What was done for a part: the first reading, a question about it, or an
-- improved reading. A question never changes the part.
CREATE TABLE agents.part_versions (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, part_id uuid NOT NULL, kind text NOT NULL CHECK (kind IN ('first','question','improve')),
  asked text NOT NULL DEFAULT '', asked_by uuid, read_to int NOT NULL DEFAULT 0, removed int NOT NULL DEFAULT 0,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','working','reported','nothing','refused','failed','stopped')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(), finished_at timestamptz,
  FOREIGN KEY (part_id, project_id) REFERENCES agents.task_parts (id, project_id), CHECK (kind = 'first' OR asked <> ''));
CREATE INDEX ON agents.part_versions (part_id, created_at);
CREATE TABLE agents.part_points (
  version_id uuid NOT NULL REFERENCES agents.part_versions, number int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, body text NOT NULL CHECK (body <> ''),
  sources jsonb NOT NULL CHECK (jsonb_array_length(sources) > 0), -- a point without a source cannot be stored
  PRIMARY KEY (version_id, number));
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['task_parts','part_versions','part_points'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
CREATE POLICY change ON agents.task_parts FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
CREATE POLICY change ON agents.part_versions FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT UPDATE (current) ON agents.task_parts TO app_agents;
GRANT UPDATE (status, read_to, removed, finished_at) ON agents.part_versions TO app_agents;
GRANT UPDATE (segment_from, segments, kept) ON agents.tasks TO app_agents;
-- Also ends the readings of a task, and a question about a part, when the person
-- who asked can no longer act.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.abandon_task(p_task uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.part_versions v SET status = 'stopped', finished_at = now() FROM agents.task_parts p
    WHERE p.id = v.part_id AND (p.task_id = p_task AND v.kind = 'first' OR v.id = p_task) AND v.status IN ('queued','working');
  UPDATE agents.tasks SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_task AND status IN ('working','waiting') $$;
-- +goose StatementEnd
-- +goose Down
DROP TABLE agents.part_points, agents.part_versions, agents.task_parts;
DELETE FROM agents.events WHERE kind = 'part';
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph'));
ALTER TABLE agents.tasks DROP COLUMN segment_from, DROP COLUMN segments, DROP COLUMN kept;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.abandon_task(p_task uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.tasks SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_task AND status IN ('working','waiting') $$;
-- +goose StatementEnd
