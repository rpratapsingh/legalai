-- +goose Up
-- A contract held against one fixed version of an approved playbook. Each rule
-- gets one result, and may get one proposed edit. Only a lawyer accepts an edit,
-- and the contract itself is never changed.
CREATE TABLE agents.contract_reviews (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, document_id uuid NOT NULL, document_name text NOT NULL, pages int NOT NULL,
  unread text NOT NULL DEFAULT '', -- pages nobody could read, such as "3, 7"
  item_id uuid NOT NULL, version_id uuid NOT NULL, playbook text NOT NULL, recipe_version int NOT NULL,
  started_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE (id, project_id));
CREATE INDEX ON agents.contract_reviews (project_id, created_at);
CREATE TABLE agents.contract_runs (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, review_id uuid NOT NULL, started_by uuid NOT NULL,
  status text NOT NULL DEFAULT 'working' CHECK (status IN ('working','done','stopped','failed')), created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  FOREIGN KEY (review_id, project_id) REFERENCES agents.contract_reviews (id, project_id));
CREATE INDEX ON agents.contract_runs (review_id) WHERE status = 'working';
CREATE TABLE agents.contract_rules (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, review_id uuid NOT NULL, position int NOT NULL,
  topic text NOT NULL, want text NOT NULL, fallback text NOT NULL, never text NOT NULL, clause text NOT NULL, required boolean NOT NULL, -- the playbook's words, as they were
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','reading','fits','differs','missing','unclear','failed','stopped')), run_id uuid NOT NULL REFERENCES agents.contract_runs,
  read_to int NOT NULL DEFAULT 0, within_fallback boolean NOT NULL DEFAULT false, reason text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '', left_out int NOT NULL DEFAULT 0,
  settled_by uuid, settled_at timestamptz, UNIQUE (id, review_id), UNIQUE (review_id, position), CHECK ((settled_by IS NULL) = (settled_at IS NULL)),
  FOREIGN KEY (review_id, project_id) REFERENCES agents.contract_reviews (id, project_id));
-- What the contract says on a rule's topic, word for word.
CREATE TABLE agents.contract_quotes (
  rule_id uuid NOT NULL, number int NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, review_id uuid NOT NULL,
  quote text NOT NULL CHECK (quote <> ''), passage_id uuid NOT NULL, page int NOT NULL, decides boolean NOT NULL DEFAULT false, -- the result rests on this one
  PRIMARY KEY (rule_id, number), FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules (id, review_id));
CREATE TABLE agents.contract_edits (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, review_id uuid NOT NULL, rule_id uuid NOT NULL UNIQUE,
  old_text text NOT NULL, new_text text NOT NULL CHECK (new_text <> ''), passage_id uuid, page int, -- no old words: a new paragraph
  own_text text, -- what a lawyer wrote instead; the proposal is kept
  decision text NOT NULL DEFAULT 'open' CHECK (decision IN ('open','accepted','rejected')), decided_by uuid, decided_at timestamptz,
  CHECK ((decision = 'open') = (decided_by IS NULL)), CHECK ((old_text = '') = (passage_id IS NULL)),
  FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules (id, review_id));
CREATE INDEX ON agents.contract_edits (review_id);
CREATE TABLE agents.contract_decisions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, review_id uuid NOT NULL, rule_id uuid NOT NULL,
  action text NOT NULL CHECK (action IN ('accepted','changed','rejected','reopened','settled','unsettled')), text text NOT NULL DEFAULT '', made_by uuid NOT NULL, made_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (rule_id, review_id) REFERENCES agents.contract_rules (id, review_id));
CREATE INDEX ON agents.contract_decisions (rule_id, id);
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['contract_reviews','contract_runs','contract_rules','contract_quotes','contract_edits','contract_decisions'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id)%s)', t,
      CASE WHEN t IN ('contract_reviews','contract_runs') THEN ' AND started_by = (SELECT core.me())' WHEN t = 'contract_decisions' THEN ' AND made_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('CREATE POLICY change ON agents.%I FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT UPDATE (status, finished_at) ON agents.contract_runs TO app_agents;
GRANT UPDATE (status, run_id, read_to, within_fallback, reason, note, left_out, settled_by, settled_at) ON agents.contract_rules TO app_agents;
GRANT UPDATE (decides) ON agents.contract_quotes TO app_agents;
GRANT UPDATE (own_text, decision, decided_by, decided_at) ON agents.contract_edits TO app_agents;
-- Ends a run when the person who started it can no longer act.
-- +goose StatementBegin
CREATE FUNCTION agents.abandon_contract(p_run uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.contract_rules SET status = 'stopped', note = 'The person who started this can no longer edit the matter.' WHERE run_id = p_run AND status IN ('queued','reading');
  UPDATE agents.contract_runs SET status = 'stopped', finished_at = now() WHERE id = p_run AND status = 'working' $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_contract(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_contract(uuid) TO app_agents;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.erase(p_deletion uuid, p_passages text[], p_count_only boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
DECLARE n bigint := 0; one bigint; e record; t text; read_it uuid[];
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.document IS NULL THEN
    -- Children before parents. A test fails when a table of a matter is missing here.
    FOREACH t IN ARRAY ARRAY['contract_decisions','contract_edits','contract_quotes','contract_rules','contract_runs','contract_reviews','draft_edits','draft_blocks','draft_runs','draft_sections','draft_files','drafts','cell_edits','cell_points','table_cells','table_rows','table_columns','table_fills','tables','findings','dates','limits','statements','issue_files','issue_runs','issues',
      'parts','runs','part_points','part_versions','task_parts','steps','task_passages','turns','events','tasks','notes'] LOOP
      IF p_count_only THEN EXECUTE format('SELECT count(*) FROM agents.%I WHERE firm_id = $1 AND project_id = $2', t) INTO one USING e.firm, e.project;
      ELSE EXECUTE format('DELETE FROM agents.%I WHERE firm_id = $1 AND project_id = $2', t) USING e.firm, e.project; GET DIAGNOSTICS one = ROW_COUNT; END IF;
      n := n + one;
    END LOOP;
    RETURN n;
  END IF;
  SELECT array_agg(DISTINCT x.task_id) INTO read_it FROM (
    SELECT task_id FROM agents.task_passages WHERE firm_id = e.firm AND project_id = e.project AND kind = 'file' AND passage_id::text = ANY (p_passages) AND body <> '(erased)'
    UNION SELECT task_id FROM agents.task_parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document) x;
  SELECT coalesce(array_length(read_it, 1), 0)
    + (SELECT count(*) FROM agents.dates WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.limits WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.issue_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.table_rows WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.issues WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages))
    + (SELECT count(*) FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.draft_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.draft_blocks WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages)) INTO n;
  IF p_count_only THEN RETURN n; END IF;

  -- A review says nothing without its contract, and repeats its words throughout.
  DELETE FROM agents.contract_decisions WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document);
  DELETE FROM agents.contract_edits WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document);
  DELETE FROM agents.contract_quotes WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document);
  DELETE FROM agents.contract_rules WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document);
  DELETE FROM agents.contract_runs WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document);
  DELETE FROM agents.contract_reviews WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  -- What rested on the file stays in the draft, but must be checked again.
  UPDATE agents.draft_blocks SET sources = agents.scrub(sources, e.document::text, p_passages), kind = CASE kind WHEN 'sourced' THEN 'check' ELSE kind END, confirmed_by = NULL, confirmed_at = NULL, note = 'A file this rests on was erased.'
    WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  DELETE FROM agents.draft_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.findings WHERE firm_id = e.firm AND project_id = e.project AND (date_id IN (SELECT id FROM agents.dates WHERE document_id = e.document) OR limit_id IN (SELECT id FROM agents.limits WHERE document_id = e.document));
  DELETE FROM agents.dates WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.limits WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.statements WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.issue_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  UPDATE agents.issues SET sources = agents.scrub(sources, e.document::text, p_passages) WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  DELETE FROM agents.cell_edits WHERE firm_id = e.firm AND project_id = e.project AND cell_id IN (SELECT id FROM agents.table_cells WHERE document_id = e.document);
  DELETE FROM agents.cell_points WHERE firm_id = e.firm AND project_id = e.project AND cell_id IN (SELECT id FROM agents.table_cells WHERE document_id = e.document);
  DELETE FROM agents.table_cells WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.table_rows WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.part_points WHERE firm_id = e.firm AND project_id = e.project AND version_id IN (SELECT v.id FROM agents.part_versions v JOIN agents.task_parts p ON p.id = v.part_id WHERE p.document_id = e.document);
  DELETE FROM agents.part_versions WHERE firm_id = e.firm AND project_id = e.project AND part_id IN (SELECT id FROM agents.task_parts WHERE document_id = e.document);
  DELETE FROM agents.task_parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  UPDATE agents.part_points SET sources = agents.scrub(sources, e.document::text, p_passages) WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  UPDATE agents.tasks SET status = 'stopped' WHERE id = ANY (read_it) AND status IN ('working', 'waiting');
  DELETE FROM agents.turns WHERE task_id = ANY (read_it);
  UPDATE agents.steps SET result = '', input = '{}' WHERE task_id = ANY (read_it);
  DELETE FROM agents.events WHERE task_id = ANY (read_it) AND kind NOT IN ('message', 'paragraph');
  UPDATE agents.events SET data = agents.scrub(data, e.document::text, p_passages) WHERE task_id = ANY (read_it);
  UPDATE agents.task_passages SET body = '(erased)', title = 'Erased file' WHERE firm_id = e.firm AND project_id = e.project AND passage_id::text = ANY (p_passages);
  RETURN n;
END $$;
-- +goose StatementEnd
-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.erase(p_deletion uuid, p_passages text[], p_count_only boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
DECLARE n bigint := 0; one bigint; e record; t text; read_it uuid[];
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.document IS NULL THEN
    -- Children before parents. A test fails when a table of a matter is missing here.
    FOREACH t IN ARRAY ARRAY['draft_edits','draft_blocks','draft_runs','draft_sections','draft_files','drafts','cell_edits','cell_points','table_cells','table_rows','table_columns','table_fills','tables','findings','dates','limits','statements','issue_files','issue_runs','issues',
      'parts','runs','part_points','part_versions','task_parts','steps','task_passages','turns','events','tasks','notes'] LOOP
      IF p_count_only THEN EXECUTE format('SELECT count(*) FROM agents.%I WHERE firm_id = $1 AND project_id = $2', t) INTO one USING e.firm, e.project;
      ELSE EXECUTE format('DELETE FROM agents.%I WHERE firm_id = $1 AND project_id = $2', t) USING e.firm, e.project; GET DIAGNOSTICS one = ROW_COUNT; END IF;
      n := n + one;
    END LOOP;
    RETURN n;
  END IF;
  SELECT array_agg(DISTINCT x.task_id) INTO read_it FROM (
    SELECT task_id FROM agents.task_passages WHERE firm_id = e.firm AND project_id = e.project AND kind = 'file' AND passage_id::text = ANY (p_passages) AND body <> '(erased)'
    UNION SELECT task_id FROM agents.task_parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document) x;
  SELECT coalesce(array_length(read_it, 1), 0)
    + (SELECT count(*) FROM agents.dates WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.limits WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.issue_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.table_rows WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.issues WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages))
    + (SELECT count(*) FROM agents.draft_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document)
    + (SELECT count(*) FROM agents.draft_blocks WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages)) INTO n;
  IF p_count_only THEN RETURN n; END IF;

  -- What rested on the file stays in the draft, but must be checked again.
  UPDATE agents.draft_blocks SET sources = agents.scrub(sources, e.document::text, p_passages), kind = CASE kind WHEN 'sourced' THEN 'check' ELSE kind END, confirmed_by = NULL, confirmed_at = NULL, note = 'A file this rests on was erased.'
    WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  DELETE FROM agents.draft_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.findings WHERE firm_id = e.firm AND project_id = e.project AND (date_id IN (SELECT id FROM agents.dates WHERE document_id = e.document) OR limit_id IN (SELECT id FROM agents.limits WHERE document_id = e.document));
  DELETE FROM agents.dates WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.limits WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.statements WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.issue_files WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  UPDATE agents.issues SET sources = agents.scrub(sources, e.document::text, p_passages) WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  DELETE FROM agents.cell_edits WHERE firm_id = e.firm AND project_id = e.project AND cell_id IN (SELECT id FROM agents.table_cells WHERE document_id = e.document);
  DELETE FROM agents.cell_points WHERE firm_id = e.firm AND project_id = e.project AND cell_id IN (SELECT id FROM agents.table_cells WHERE document_id = e.document);
  DELETE FROM agents.table_cells WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.table_rows WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  DELETE FROM agents.part_points WHERE firm_id = e.firm AND project_id = e.project AND version_id IN (SELECT v.id FROM agents.part_versions v JOIN agents.task_parts p ON p.id = v.part_id WHERE p.document_id = e.document);
  DELETE FROM agents.part_versions WHERE firm_id = e.firm AND project_id = e.project AND part_id IN (SELECT id FROM agents.task_parts WHERE document_id = e.document);
  DELETE FROM agents.task_parts WHERE firm_id = e.firm AND project_id = e.project AND document_id = e.document;
  UPDATE agents.part_points SET sources = agents.scrub(sources, e.document::text, p_passages) WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages);
  UPDATE agents.tasks SET status = 'stopped' WHERE id = ANY (read_it) AND status IN ('working', 'waiting');
  DELETE FROM agents.turns WHERE task_id = ANY (read_it);
  UPDATE agents.steps SET result = '', input = '{}' WHERE task_id = ANY (read_it);
  DELETE FROM agents.events WHERE task_id = ANY (read_it) AND kind NOT IN ('message', 'paragraph');
  UPDATE agents.events SET data = agents.scrub(data, e.document::text, p_passages) WHERE task_id = ANY (read_it);
  UPDATE agents.task_passages SET body = '(erased)', title = 'Erased file' WHERE firm_id = e.firm AND project_id = e.project AND passage_id::text = ANY (p_passages);
  RETURN n;
END $$;
-- +goose StatementEnd
DROP FUNCTION agents.abandon_contract(uuid);
DROP TABLE agents.contract_decisions, agents.contract_edits, agents.contract_quotes, agents.contract_rules, agents.contract_runs, agents.contract_reviews;
