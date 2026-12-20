-- +goose Up
-- A task is one request the agent works through. Events are what the lawyer
-- sees, in order, and are only ever added. Turns are what the model saw.
CREATE TABLE agents.tasks (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, thread_id uuid NOT NULL, started_by uuid NOT NULL,
  body text NOT NULL CHECK (body <> ''), confirmed boolean NOT NULL, recipe text NOT NULL, recipe_version int NOT NULL,
  status text NOT NULL DEFAULT 'working' CHECK (status IN ('working','waiting','answered','nothing_found','refused','needs_confirmation','stopped','failed')),
  problem text NOT NULL DEFAULT '', removed int NOT NULL DEFAULT 0, events int NOT NULL DEFAULT 0,
  turns int NOT NULL DEFAULT 0, calls int NOT NULL DEFAULT 0, input_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0,
  full_context boolean NOT NULL DEFAULT false, reminded boolean NOT NULL DEFAULT false, heard int NOT NULL DEFAULT 0, -- the last message the model was given
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(), finished_at timestamptz, UNIQUE (id, project_id));
CREATE INDEX ON agents.tasks (thread_id, created_at);
CREATE INDEX ON agents.tasks (firm_id, project_id, created_at DESC);
CREATE TABLE agents.events (
  task_id uuid NOT NULL, number int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL,
  key text NOT NULL, -- the same thing is never shown twice, even when a step is done again
  kind text NOT NULL CHECK (kind IN ('step','note','plan','message','question','reply','paragraph')),
  data jsonb NOT NULL, at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (task_id, number), UNIQUE (task_id, key), FOREIGN KEY (task_id, project_id) REFERENCES agents.tasks (id, project_id),
  CHECK (kind <> 'paragraph' OR jsonb_array_length(data->'sources') > 0)); -- an answer without a source cannot be stored
CREATE TABLE agents.turns (
  task_id uuid NOT NULL, number int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, content jsonb NOT NULL,
  PRIMARY KEY (task_id, number), FOREIGN KEY (task_id, project_id) REFERENCES agents.tasks (id, project_id));
CREATE TABLE agents.steps (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, task_id uuid NOT NULL, turn int NOT NULL, position int NOT NULL,
  call_id text NOT NULL, tool text NOT NULL, input jsonb NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','waiting','done','failed')),
  result text NOT NULL DEFAULT '', labels int[] NOT NULL DEFAULT '{}',
  UNIQUE (task_id, turn, position), FOREIGN KEY (task_id, project_id) REFERENCES agents.tasks (id, project_id));
-- Every passage the task was given. The label, such as S3, means nothing outside it.
CREATE TABLE agents.task_passages (
  task_id uuid NOT NULL, label int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL,
  kind text NOT NULL CHECK (kind IN ('law','file')), passage_id uuid NOT NULL, title text NOT NULL, body text NOT NULL,
  citations text[] NOT NULL DEFAULT '{}', decided text NOT NULL DEFAULT '', paragraph int NOT NULL DEFAULT 0, page int NOT NULL DEFAULT 0,
  rank int NOT NULL, -- its place in the result that found it
  PRIMARY KEY (task_id, label), UNIQUE (task_id, passage_id), FOREIGN KEY (task_id, project_id) REFERENCES agents.tasks (id, project_id));
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['tasks','events','turns','steps','task_passages'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id)%s)', t,
      CASE WHEN t = 'tasks' THEN ' AND started_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
CREATE POLICY change ON agents.tasks FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
CREATE POLICY change ON agents.steps FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT UPDATE (status, problem, removed, events, turns, calls, input_tokens, output_tokens, full_context, reminded, heard, finished_at) ON agents.tasks TO app_agents;
GRANT UPDATE (status, result, labels) ON agents.steps TO app_agents;
-- Like agents.abandon: when the person loses access nobody can act for them, so
-- this only marks their task as stopped.
-- +goose StatementBegin
CREATE FUNCTION agents.abandon_task(p_task uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.tasks SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_task AND status IN ('working','waiting') $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_task(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_task(uuid) TO app_agents;
-- +goose Down
DROP FUNCTION agents.abandon_task(uuid);
DROP TABLE agents.task_passages, agents.steps, agents.turns, agents.events, agents.tasks;
