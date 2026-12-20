-- +goose Up
-- A review table asks the same questions of many files. Each cell is one reading
-- of one file for one question.
CREATE TABLE agents.tables (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, title text NOT NULL CHECK (title <> ''), recipe_version int NOT NULL,
  started_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE (id, project_id));
CREATE INDEX ON agents.tables (project_id, created_at);
CREATE TABLE agents.table_columns (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, table_id uuid NOT NULL, position int NOT NULL,
  title text NOT NULL CHECK (title <> ''), question text NOT NULL CHECK (question <> ''), kind text NOT NULL CHECK (kind IN ('text','yes_no','date','amount','choice')),
  choices text[] NOT NULL DEFAULT '{}', allowed boolean, -- empty until the question passed the check that it is legal work
  CHECK ((kind = 'choice') = (cardinality(choices) >= 2)),
  FOREIGN KEY (table_id, project_id) REFERENCES agents.tables (id, project_id), UNIQUE (table_id, position));
CREATE TABLE agents.table_rows (
  table_id uuid NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, document_id uuid NOT NULL, position int NOT NULL, name text NOT NULL, pages int NOT NULL,
  unread text NOT NULL DEFAULT '', -- pages nobody could read, such as "3, 7"
  PRIMARY KEY (table_id, document_id), FOREIGN KEY (table_id, project_id) REFERENCES agents.tables (id, project_id));
-- One run that fills cells. A new column, more files or another try is a new
-- one. Its ID is also the work that lends the person's identity.
CREATE TABLE agents.table_fills (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, table_id uuid NOT NULL, started_by uuid NOT NULL,
  status text NOT NULL DEFAULT 'working' CHECK (status IN ('working','done','stopped','failed')),
  created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  FOREIGN KEY (table_id, project_id) REFERENCES agents.tables (id, project_id));
CREATE INDEX ON agents.table_fills (table_id, created_at);
CREATE TABLE agents.table_cells (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, table_id uuid NOT NULL, column_id uuid NOT NULL REFERENCES agents.table_columns, document_id uuid NOT NULL,
  fill_id uuid NOT NULL REFERENCES agents.table_fills, position int NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','reading','found','not_found','check','failed','stopped')),
  read_to int NOT NULL DEFAULT 0, removed int NOT NULL DEFAULT 0, answer text NOT NULL DEFAULT '', value text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '',
  edited text, -- what a lawyer wrote instead; the answer above is kept
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed')), reviewed_by uuid, reviewed_at timestamptz,
  FOREIGN KEY (table_id, document_id) REFERENCES agents.table_rows (table_id, document_id), UNIQUE (column_id, document_id),
  CHECK (status <> 'found' OR answer <> ''), CHECK ((review = 'open') = (reviewed_by IS NULL)));
CREATE INDEX ON agents.table_cells (fill_id, position) WHERE status IN ('queued','reading');
CREATE INDEX ON agents.table_cells (table_id);
-- What a cell rests on. An answer without a place in the file cannot be stored.
CREATE TABLE agents.cell_points (
  cell_id uuid NOT NULL REFERENCES agents.table_cells, number int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL,
  answer text NOT NULL CHECK (answer <> ''), value text NOT NULL, quote text NOT NULL CHECK (quote <> ''), passage_id uuid NOT NULL, page int NOT NULL,
  PRIMARY KEY (cell_id, number));
-- Every decision on a cell, also one that was taken back.
CREATE TABLE agents.cell_edits (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, cell_id uuid NOT NULL REFERENCES agents.table_cells, firm_id uuid NOT NULL, project_id uuid NOT NULL,
  action text NOT NULL CHECK (action IN ('confirmed','corrected','reopened')), text text NOT NULL DEFAULT '', made_by uuid NOT NULL, made_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX ON agents.cell_edits (cell_id, id);
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['tables','table_columns','table_rows','table_fills','table_cells','cell_points','cell_edits'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id)%s)', t,
      CASE t WHEN 'tables' THEN ' AND started_by = (SELECT core.me())' WHEN 'table_fills' THEN ' AND started_by = (SELECT core.me())' WHEN 'cell_edits' THEN ' AND made_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('CREATE POLICY change ON agents.%I FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT UPDATE (allowed) ON agents.table_columns TO app_agents;
GRANT UPDATE (status, finished_at) ON agents.table_fills TO app_agents;
GRANT UPDATE (fill_id, status, read_to, removed, answer, value, note, edited, review, reviewed_by, reviewed_at) ON agents.table_cells TO app_agents;
-- Ends a run when the person who started it can no longer act.
-- +goose StatementBegin
CREATE FUNCTION agents.abandon_table(p_fill uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.table_cells SET status='stopped', note='The person who started this can no longer edit the matter.' WHERE fill_id=p_fill AND status IN ('queued','reading');
  UPDATE agents.table_fills SET status='stopped', finished_at=now() WHERE id=p_fill AND status='working' $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_table(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_table(uuid) TO app_agents;
-- +goose Down
DROP FUNCTION agents.abandon_table(uuid);
DROP TABLE agents.cell_edits, agents.cell_points, agents.table_cells, agents.table_fills, agents.table_rows, agents.table_columns, agents.tables;
