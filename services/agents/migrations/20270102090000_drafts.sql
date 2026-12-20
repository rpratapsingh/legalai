-- +goose Up
-- A draft is made from one fixed version of an approved template. Its wording is
-- kept in blocks, and our code says where each one comes from:
--   template  the firm's approved words, unchanged
--   sourced   holds facts that passed the checks against a file or a judgment
--   check     something is open or has no source; a lawyer must settle it
--   lawyer    written by a person
CREATE TABLE agents.drafts (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, title text NOT NULL CHECK (title <> ''),
  item_id uuid NOT NULL, version_id uuid NOT NULL, template text NOT NULL, recipe_version int NOT NULL,
  started_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), ready_by uuid, ready_at timestamptz,
  UNIQUE (id, project_id), CHECK ((ready_by IS NULL) = (ready_at IS NULL)));
CREATE INDEX ON agents.drafts (project_id, created_at);
-- The files it may draw on. None means every file of the matter.
CREATE TABLE agents.draft_files (
  draft_id uuid NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, document_id uuid NOT NULL, name text NOT NULL,
  PRIMARY KEY (draft_id, document_id), FOREIGN KEY (draft_id, project_id) REFERENCES agents.drafts (id, project_id));
CREATE TABLE agents.draft_runs (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, draft_id uuid NOT NULL, started_by uuid NOT NULL,
  block_id uuid, -- set when it looks for a source for this one block
  status text NOT NULL DEFAULT 'working' CHECK (status IN ('working','done','stopped','failed')), created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  FOREIGN KEY (draft_id, project_id) REFERENCES agents.drafts (id, project_id));
CREATE INDEX ON agents.draft_runs (draft_id) WHERE status = 'working';
CREATE TABLE agents.draft_sections (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, draft_id uuid NOT NULL, position int NOT NULL, heading text NOT NULL CHECK (heading <> ''),
  template text NOT NULL DEFAULT '', ask text NOT NULL DEFAULT '', removed boolean NOT NULL DEFAULT false,
  version int NOT NULL DEFAULT 0, -- the one in use; 0 until something is written
  status text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','queued','writing','written','failed','stopped')), run_id uuid REFERENCES agents.draft_runs,
  note text NOT NULL DEFAULT '', left_out int NOT NULL DEFAULT 0, UNIQUE (id, project_id),
  FOREIGN KEY (draft_id, project_id) REFERENCES agents.drafts (id, project_id), CHECK (status NOT IN ('queued','writing') OR run_id IS NOT NULL));
CREATE INDEX ON agents.draft_sections (draft_id, position);
CREATE TABLE agents.draft_blocks (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, section_id uuid NOT NULL, version int NOT NULL CHECK (version > 0), position double precision NOT NULL,
  kind text NOT NULL CHECK (kind IN ('template','sourced','check','lawyer')), text text NOT NULL CHECK (text <> ''), sources jsonb NOT NULL DEFAULT '[]', note text NOT NULL DEFAULT '',
  confirmed_by uuid, confirmed_at timestamptz, removed boolean NOT NULL DEFAULT false, made_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (section_id, project_id) REFERENCES agents.draft_sections (id, project_id),
  CHECK (jsonb_typeof(sources) = 'array'), CHECK (kind <> 'sourced' OR jsonb_array_length(sources) > 0),
  CHECK (kind = 'check' OR text NOT LIKE '%[[%'), -- an open gap is always something to check
  CHECK ((confirmed_by IS NULL) = (confirmed_at IS NULL)), CHECK (confirmed_by IS NULL OR kind = 'check' AND text NOT LIKE '%[[%'));
CREATE INDEX ON agents.draft_blocks (section_id, version, position);
-- What people did, with the words as they were before.
CREATE TABLE agents.draft_edits (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, draft_id uuid NOT NULL, section_id uuid, block_id uuid REFERENCES agents.draft_blocks,
  action text NOT NULL CHECK (action IN ('edited','confirmed','reopened','removed','added','outline','version','ready','not_ready')), before text NOT NULL DEFAULT '',
  made_by uuid NOT NULL, made_at timestamptz NOT NULL DEFAULT clock_timestamp(), FOREIGN KEY (draft_id, project_id) REFERENCES agents.drafts (id, project_id));
CREATE INDEX ON agents.draft_edits (draft_id, id);
CREATE INDEX ON agents.draft_edits (block_id);
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['drafts','draft_files','draft_runs','draft_sections','draft_blocks','draft_edits'] LOOP
    EXECUTE format('ALTER TABLE agents.%I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY visible ON agents.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
    EXECUTE format('CREATE POLICY add ON agents.%I FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id)%s)', t,
      CASE WHEN t IN ('drafts','draft_runs') THEN ' AND started_by = (SELECT core.me())' WHEN t = 'draft_edits' THEN ' AND made_by = (SELECT core.me())' ELSE '' END);
    EXECUTE format('CREATE POLICY change ON agents.%I FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id))', t);
    EXECUTE format('GRANT SELECT, INSERT ON agents.%I TO app_agents', t);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT UPDATE (title, ready_by, ready_at) ON agents.drafts TO app_agents;
GRANT UPDATE (status, finished_at) ON agents.draft_runs TO app_agents;
GRANT UPDATE (position, heading, ask, removed, version, status, run_id, note, left_out) ON agents.draft_sections TO app_agents;
GRANT UPDATE (kind, text, sources, note, confirmed_by, confirmed_at, removed) ON agents.draft_blocks TO app_agents;
-- How many things stand between this draft and "ready".
-- +goose StatementBegin
CREATE FUNCTION agents.draft_open(p_draft uuid) RETURNS int
LANGUAGE sql STABLE SET search_path = pg_catalog, agents AS $$
  SELECT (SELECT count(*) FROM agents.draft_runs WHERE draft_id = p_draft AND status = 'working')::int
    + (CASE WHEN EXISTS (SELECT 1 FROM agents.draft_sections WHERE draft_id = p_draft AND NOT removed) THEN 0 ELSE 1 END)
    + (SELECT count(*) FROM agents.draft_sections s WHERE s.draft_id = p_draft AND NOT s.removed AND (s.status IN ('queued','writing') OR s.heading LIKE '%[[%'
        OR NOT EXISTS (SELECT 1 FROM agents.draft_blocks b WHERE b.section_id = s.id AND b.version = s.version AND NOT b.removed)))::int
    + (SELECT count(*) FROM agents.draft_sections s JOIN agents.draft_blocks b ON b.section_id = s.id AND b.version = s.version
        WHERE s.draft_id = p_draft AND NOT s.removed AND NOT b.removed AND b.kind = 'check' AND b.confirmed_by IS NULL)::int $$;
-- +goose StatementEnd
-- The database itself refuses "ready" while something is open, and takes it back
-- when anything changes.
-- +goose StatementBegin
CREATE FUNCTION agents.keep_ready_honest() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, agents AS $$
DECLARE d uuid;
BEGIN
  IF TG_TABLE_NAME = 'drafts' THEN
    IF NEW.ready_at IS NOT NULL AND OLD.ready_at IS NULL AND agents.draft_open(NEW.id) > 0 THEN RAISE EXCEPTION 'something is still open' USING ERRCODE = '23514'; END IF;
    RETURN NEW;
  ELSIF TG_TABLE_NAME = 'draft_sections' THEN d := NEW.draft_id;
  ELSE SELECT draft_id INTO d FROM agents.draft_sections WHERE id = NEW.section_id; END IF;
  PERFORM 1 FROM agents.drafts WHERE id = d FOR UPDATE; -- waits for someone who marks it ready right now
  UPDATE agents.drafts SET ready_by = NULL, ready_at = NULL WHERE id = d AND ready_at IS NOT NULL;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER ready_means_ready BEFORE UPDATE ON agents.drafts FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();
CREATE TRIGGER a_change_reopens BEFORE INSERT OR UPDATE ON agents.draft_sections FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();
CREATE TRIGGER a_change_reopens BEFORE INSERT OR UPDATE ON agents.draft_blocks FOR EACH ROW EXECUTE FUNCTION agents.keep_ready_honest();
-- Ends a run when the person who started it can no longer act.
-- +goose StatementBegin
CREATE FUNCTION agents.abandon_draft(p_run uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, agents AS $$
  UPDATE agents.draft_sections SET status = 'stopped', note = 'The person who started this can no longer edit the matter.' WHERE run_id = p_run AND status IN ('queued','writing');
  UPDATE agents.draft_runs SET status = 'stopped', finished_at = now() WHERE id = p_run AND status = 'working' $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_draft(uuid), agents.draft_open(uuid), agents.keep_ready_honest() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_draft(uuid), agents.draft_open(uuid) TO app_agents;
-- Deleting a matter or a file covers drafts too.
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
    FOREACH t IN ARRAY ARRAY['cell_edits','cell_points','table_cells','table_rows','table_columns','table_fills','tables','findings','dates','limits','statements','issue_files','issue_runs','issues',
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
    + (SELECT count(*) FROM agents.issues WHERE firm_id = e.firm AND project_id = e.project AND sources <> agents.scrub(sources, e.document::text, p_passages)) INTO n;
  IF p_count_only THEN RETURN n; END IF;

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
DROP FUNCTION agents.abandon_draft(uuid);
DROP TABLE agents.draft_edits, agents.draft_blocks, agents.draft_sections, agents.draft_runs, agents.draft_files, agents.drafts;
DROP FUNCTION agents.keep_ready_honest(), agents.draft_open(uuid);
