-- +goose Up
-- Problems found in a matter's files: risks, papers that are mentioned and not
-- here, and statements that cannot both be true. All start as proposals.
CREATE TABLE agents.problem_runs (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, started_by uuid NOT NULL, recipe_version int NOT NULL,
  status text NOT NULL DEFAULT 'working' CHECK (status IN ('working','done','stopped','failed')), problem text NOT NULL DEFAULT '',
  left_out int NOT NULL DEFAULT 0, -- statements beyond the limit, which were not compared
  created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz, UNIQUE (id, matter_id));
CREATE INDEX ON agents.problem_runs (matter_id, created_at);
CREATE TABLE agents.problem_files (
  run_id uuid NOT NULL, firm_id uuid NOT NULL, matter_id uuid NOT NULL, file_id uuid NOT NULL, position int NOT NULL, name text NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','reading','done','failed','stopped')), read_to int NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, file_id), FOREIGN KEY (run_id, matter_id) REFERENCES agents.problem_runs (id, matter_id));
CREATE TABLE agents.statements (
  run_id uuid NOT NULL, number int NOT NULL, firm_id uuid NOT NULL, matter_id uuid NOT NULL, file_id uuid NOT NULL,
  quote text NOT NULL CHECK (quote <> ''), passage_id uuid NOT NULL, page int NOT NULL,
  PRIMARY KEY (run_id, file_id, number), FOREIGN KEY (run_id, file_id) REFERENCES agents.problem_files);
CREATE TABLE agents.problems (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, kind text NOT NULL CHECK (kind IN ('risk','missing_paper','contradiction')),
  serious text NOT NULL CHECK (serious IN ('high','medium','low')), title text NOT NULL CHECK (title <> ''),
  sources jsonb NOT NULL, -- each with its passage, file, page and quote
  found_by text NOT NULL CHECK (found_by IN ('run','agent')), run_id uuid, task_id uuid,
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','accepted','dismissed')), reviewed_by uuid, reviewed_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
  -- No finding without a source, and no contradiction with only one.
  CHECK (jsonb_array_length(sources) >= CASE WHEN kind = 'contradiction' THEN 2 ELSE 1 END), CHECK ((review = 'open') = (reviewed_by IS NULL)));
CREATE INDEX ON agents.problems (matter_id, created_at);
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['problem_runs','problem_files','statements','problems'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.matter_access a WHERE a.firm_id = %I.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = %I.matter_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id)%s)', t,
      CASE WHEN t = 'problem_runs' THEN ' AND started_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('CREATE POLICY change ON agents.%I FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT UPDATE (status, problem, left_out, finished_at) ON agents.problem_runs TO app_agents;
GRANT UPDATE (status, read_to) ON agents.problem_files TO app_agents;
GRANT UPDATE (review, reviewed_by, reviewed_at) ON agents.problems TO app_agents;
-- +goose StatementBegin
CREATE FUNCTION agents.abandon_problems(p_run uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.problem_files SET status='stopped' WHERE run_id=p_run AND status IN ('queued','reading');
  UPDATE agents.problem_runs SET status='stopped', finished_at=now(), problem='The person who started this can no longer edit the matter.' WHERE id=p_run AND status='working' $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_problems(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_problems(uuid) TO app_agents;
-- +goose Down
DROP FUNCTION agents.abandon_problems(uuid);
DROP TABLE agents.problems, agents.statements, agents.problem_files, agents.problem_runs;
