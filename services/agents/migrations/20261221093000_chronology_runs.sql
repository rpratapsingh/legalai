-- +goose Up
CREATE TABLE agents.chronology_runs (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, started_by uuid NOT NULL,
  recipe text NOT NULL, recipe_version int NOT NULL, ask_first boolean NOT NULL,
  status text NOT NULL DEFAULT 'planning' CHECK (status IN ('planning','waiting','working','finished','stopped','failed')),
  problem text NOT NULL DEFAULT '', files int NOT NULL DEFAULT 0, pages int NOT NULL DEFAULT 0, model_calls int NOT NULL DEFAULT 0,
  approved_by uuid, created_at timestamptz NOT NULL DEFAULT clock_timestamp(), finished_at timestamptz, UNIQUE (id, matter_id));
CREATE INDEX ON agents.chronology_runs (firm_id, matter_id, created_at DESC);
CREATE TABLE agents.parts (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, run_id uuid NOT NULL, position int NOT NULL,
  file_id uuid NOT NULL, file_name text NOT NULL, pages int NOT NULL,
  status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','reading','sorting','done','partial','failed','stopped')),
  note text NOT NULL DEFAULT '', dates int NOT NULL DEFAULT 0,
  FOREIGN KEY (run_id, matter_id) REFERENCES agents.chronology_runs (id, matter_id), UNIQUE (run_id, file_id));
-- A date belongs to the matter, not to one run, so a lawyer's review survives
-- when the chronology is built again.
CREATE TABLE agents.dates (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, file_id uuid NOT NULL, file_name text NOT NULL,
  passage_id uuid NOT NULL, page int NOT NULL, position int NOT NULL, -- no date without a place to check it
  day date NOT NULL, no_year boolean NOT NULL, written text NOT NULL CHECK (written <> ''), sentence text NOT NULL CHECK (sentence <> ''),
  kind text NOT NULL DEFAULT 'unsorted' CHECK (kind IN ('unsorted','event','deadline','reference')),
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','dismissed')), reviewed_by uuid, reviewed_at timestamptz);
CREATE INDEX ON agents.dates (firm_id, matter_id, no_year, day);
CREATE INDEX ON agents.dates (file_id, position);
CREATE TABLE agents.date_checks (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, date_id uuid NOT NULL REFERENCES agents.dates,
  kind text NOT NULL CHECK (kind IN ('possible_deadline','year_missing')),
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','dismissed')), reviewed_by uuid, reviewed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ON agents.date_checks (firm_id, matter_id);
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['chronology_runs','parts','dates','date_checks'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.matter_access a WHERE a.firm_id = %I.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = %I.matter_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id)%s)', t,
      CASE WHEN t = 'chronology_runs' THEN ' AND started_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('CREATE POLICY change ON agents.%I FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT UPDATE (status, problem, files, pages, model_calls, approved_by, finished_at) ON agents.chronology_runs TO app_agents;
GRANT UPDATE (status, note, dates) ON agents.parts TO app_agents;
GRANT UPDATE (kind, review, reviewed_by, reviewed_at) ON agents.dates TO app_agents;
GRANT UPDATE (review, reviewed_by, reviewed_at) ON agents.date_checks TO app_agents;
-- When the person who started a run loses access, nobody can act for them any
-- more. This only marks the run as stopped, so colleagues do not see it hang.
-- +goose StatementBegin
CREATE FUNCTION agents.abandon(p_run uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.parts SET status = 'stopped' WHERE run_id = p_run AND status IN ('waiting','reading','sorting');
  UPDATE agents.chronology_runs SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_run AND status IN ('planning','waiting','working') $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon(uuid) TO app_agents;
-- +goose Down
DROP FUNCTION agents.abandon(uuid);
DROP TABLE agents.date_checks, agents.dates, agents.parts, agents.chronology_runs;
