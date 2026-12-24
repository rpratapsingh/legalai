-- +goose Up
-- Erasing: what the agents keep of a matter is now erased in Go, as agents_erase,
-- in services/agents/internal/erasing/agents.go (see core's migration of the same
-- name). agents.scrub stays.
-- Rules written for the services name them, so a role that logs in as no one
-- sees only the rules made for it.
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'agents' AND roles = '{public}' LOOP
    EXECUTE format('ALTER POLICY %I ON agents.%I TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT USAGE ON SCHEMA agents TO agents_erase;
GRANT EXECUTE ON FUNCTION agents.scrub(jsonb, text, text[]), agents.draft_open(uuid) TO agents_erase;
GRANT SELECT, DELETE ON agents.contract_decisions TO agents_erase;
CREATE POLICY erase ON agents.contract_decisions TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_decisions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.contract_edits TO agents_erase;
CREATE POLICY erase ON agents.contract_edits TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.contract_quotes TO agents_erase;
CREATE POLICY erase ON agents.contract_quotes TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_quotes AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.contract_rules TO agents_erase;
CREATE POLICY erase ON agents.contract_rules TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_rules AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.contract_runs TO agents_erase;
CREATE POLICY erase ON agents.contract_runs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.contract_reviews TO agents_erase;
CREATE POLICY erase ON agents.contract_reviews TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.contract_reviews AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.draft_edits TO agents_erase;
CREATE POLICY erase ON agents.draft_edits TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.draft_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (sources, kind, confirmed_by, confirmed_at, note) ON agents.draft_paragraphs TO agents_erase;
CREATE POLICY erase ON agents.draft_paragraphs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.draft_paragraphs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.draft_runs TO agents_erase;
CREATE POLICY erase ON agents.draft_runs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.draft_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.draft_sections TO agents_erase;
CREATE POLICY erase ON agents.draft_sections TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.draft_sections AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.draft_files TO agents_erase;
CREATE POLICY erase ON agents.draft_files TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.draft_files AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.drafts TO agents_erase;
CREATE POLICY erase ON agents.drafts TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.drafts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.cell_edits TO agents_erase;
CREATE POLICY erase ON agents.cell_edits TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.cell_edits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.cell_points TO agents_erase;
CREATE POLICY erase ON agents.cell_points TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.cell_points AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.table_cells TO agents_erase;
CREATE POLICY erase ON agents.table_cells TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.table_cells AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.table_rows TO agents_erase;
CREATE POLICY erase ON agents.table_rows TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.table_rows AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.table_columns TO agents_erase;
CREATE POLICY erase ON agents.table_columns TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.table_columns AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.table_fills TO agents_erase;
CREATE POLICY erase ON agents.table_fills TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.table_fills AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.tables TO agents_erase;
CREATE POLICY erase ON agents.tables TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.tables AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.date_checks TO agents_erase;
CREATE POLICY erase ON agents.date_checks TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.date_checks AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.dates TO agents_erase;
CREATE POLICY erase ON agents.dates TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.dates AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.time_limits TO agents_erase;
CREATE POLICY erase ON agents.time_limits TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.time_limits AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.statements TO agents_erase;
CREATE POLICY erase ON agents.statements TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.statements AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.problem_files TO agents_erase;
CREATE POLICY erase ON agents.problem_files TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.problem_files AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.problem_runs TO agents_erase;
CREATE POLICY erase ON agents.problem_runs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.problem_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (sources) ON agents.problems TO agents_erase;
CREATE POLICY erase ON agents.problems TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.problems AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.parts TO agents_erase;
CREATE POLICY erase ON agents.parts TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.parts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.chronology_runs TO agents_erase;
CREATE POLICY erase ON agents.chronology_runs TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.chronology_runs AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (sources) ON agents.part_points TO agents_erase;
CREATE POLICY erase ON agents.part_points TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.part_points AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.part_versions TO agents_erase;
CREATE POLICY erase ON agents.part_versions TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.part_versions AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.task_parts TO agents_erase;
CREATE POLICY erase ON agents.task_parts TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.task_parts AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (result, input) ON agents.steps TO agents_erase;
CREATE POLICY erase ON agents.steps TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.steps AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (body, title) ON agents.task_passages TO agents_erase;
CREATE POLICY erase ON agents.task_passages TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.task_passages AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.turns TO agents_erase;
CREATE POLICY erase ON agents.turns TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.turns AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (data) ON agents.events TO agents_erase;
CREATE POLICY erase ON agents.events TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.events AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE, UPDATE (status) ON agents.tasks TO agents_erase;
CREATE POLICY erase ON agents.tasks TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.tasks AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, DELETE ON agents.notes TO agents_erase;
CREATE POLICY erase ON agents.notes TO agents_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON agents.notes AS RESTRICTIVE TO agents_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
-- A changed paragraph takes its draft out of "ready" (agents.keep_ready_honest).
GRANT UPDATE (ready_by, ready_at) ON agents.drafts TO agents_erase;
DROP FUNCTION agents.erase(uuid,text[],boolean);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION agents.erase(p_deletion uuid, p_passages text[], p_count_only boolean)
 RETURNS bigint
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
DECLARE n bigint := 0; one bigint; e record; t text; read_it uuid[];
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.file IS NULL THEN
    -- Children before parents. A test fails when a table of a matter is missing here.
    FOREACH t IN ARRAY ARRAY['contract_decisions','contract_edits','contract_quotes','contract_rules','contract_runs','contract_reviews','draft_edits','draft_paragraphs','draft_runs','draft_sections','draft_files','drafts','cell_edits','cell_points','table_cells','table_rows','table_columns','table_fills','tables','date_checks','dates','time_limits','statements','problem_files','problem_runs','problems',
      'parts','chronology_runs','part_points','part_versions','task_parts','steps','task_passages','turns','events','tasks','notes'] LOOP
      IF p_count_only THEN EXECUTE format('SELECT count(*) FROM agents.%I WHERE firm_id = $1 AND matter_id = $2', t) INTO one USING e.firm, e.matter;
      ELSE EXECUTE format('DELETE FROM agents.%I WHERE firm_id = $1 AND matter_id = $2', t) USING e.firm, e.matter; GET DIAGNOSTICS one = ROW_COUNT; END IF;
      n := n + one;
    END LOOP;
    RETURN n;
  END IF;
  SELECT array_agg(DISTINCT x.task_id) INTO read_it FROM (
    SELECT task_id FROM agents.task_passages WHERE firm_id = e.firm AND matter_id = e.matter AND kind = 'file' AND passage_id::text = ANY (p_passages) AND body <> '(erased)'
    UNION SELECT task_id FROM agents.task_parts WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file) x;
  SELECT coalesce(array_length(read_it, 1), 0)
    + (SELECT count(*) FROM agents.dates WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.time_limits WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.parts WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.problem_files WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.table_rows WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.problems WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> agents.scrub(sources, e.file::text, p_passages))
    + (SELECT count(*) FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.draft_files WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file)
    + (SELECT count(*) FROM agents.draft_paragraphs WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> agents.scrub(sources, e.file::text, p_passages)) INTO n;
  IF p_count_only THEN RETURN n; END IF;

  -- A review says nothing without its contract, and repeats its words throughout.
  DELETE FROM agents.contract_decisions WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file);
  DELETE FROM agents.contract_edits WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file);
  DELETE FROM agents.contract_quotes WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file);
  DELETE FROM agents.contract_rules WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file);
  DELETE FROM agents.contract_runs WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file);
  DELETE FROM agents.contract_reviews WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  -- What rested on the file stays in the draft, but must be checked again.
  UPDATE agents.draft_paragraphs SET sources = agents.scrub(sources, e.file::text, p_passages), kind = CASE kind WHEN 'sourced' THEN 'check' ELSE kind END, confirmed_by = NULL, confirmed_at = NULL, note = 'A file this rests on was erased.'
    WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> agents.scrub(sources, e.file::text, p_passages);
  DELETE FROM agents.draft_files WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.date_checks WHERE firm_id = e.firm AND matter_id = e.matter AND (date_id IN (SELECT id FROM agents.dates WHERE file_id = e.file) OR time_limit_id IN (SELECT id FROM agents.time_limits WHERE file_id = e.file));
  DELETE FROM agents.dates WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.time_limits WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.parts WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.statements WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.problem_files WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  UPDATE agents.problems SET sources = agents.scrub(sources, e.file::text, p_passages) WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> agents.scrub(sources, e.file::text, p_passages);
  DELETE FROM agents.cell_edits WHERE firm_id = e.firm AND matter_id = e.matter AND cell_id IN (SELECT id FROM agents.table_cells WHERE file_id = e.file);
  DELETE FROM agents.cell_points WHERE firm_id = e.firm AND matter_id = e.matter AND cell_id IN (SELECT id FROM agents.table_cells WHERE file_id = e.file);
  DELETE FROM agents.table_cells WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.table_rows WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  DELETE FROM agents.part_points WHERE firm_id = e.firm AND matter_id = e.matter AND version_id IN (SELECT v.id FROM agents.part_versions v JOIN agents.task_parts p ON p.id = v.part_id WHERE p.file_id = e.file);
  DELETE FROM agents.part_versions WHERE firm_id = e.firm AND matter_id = e.matter AND part_id IN (SELECT id FROM agents.task_parts WHERE file_id = e.file);
  DELETE FROM agents.task_parts WHERE firm_id = e.firm AND matter_id = e.matter AND file_id = e.file;
  UPDATE agents.part_points SET sources = agents.scrub(sources, e.file::text, p_passages) WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> agents.scrub(sources, e.file::text, p_passages);
  UPDATE agents.tasks SET status = 'stopped' WHERE id = ANY (read_it) AND status IN ('working', 'waiting');
  DELETE FROM agents.turns WHERE task_id = ANY (read_it);
  UPDATE agents.steps SET result = '', input = '{}' WHERE task_id = ANY (read_it);
  DELETE FROM agents.events WHERE task_id = ANY (read_it) AND kind NOT IN ('message', 'paragraph');
  UPDATE agents.events SET data = agents.scrub(data, e.file::text, p_passages) WHERE task_id = ANY (read_it);
  UPDATE agents.task_passages SET body = '(erased)', title = 'Erased file' WHERE firm_id = e.firm AND matter_id = e.matter AND passage_id::text = ANY (p_passages);
  RETURN n;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.erase(uuid,text[],boolean) TO app_agents;

DROP POLICY erasing_only ON agents.notes;
DROP POLICY erase ON agents.notes;
REVOKE ALL ON agents.notes FROM agents_erase;
DROP POLICY erasing_only ON agents.tasks;
DROP POLICY erase ON agents.tasks;
REVOKE ALL ON agents.tasks FROM agents_erase;
DROP POLICY erasing_only ON agents.events;
DROP POLICY erase ON agents.events;
REVOKE ALL ON agents.events FROM agents_erase;
DROP POLICY erasing_only ON agents.turns;
DROP POLICY erase ON agents.turns;
REVOKE ALL ON agents.turns FROM agents_erase;
DROP POLICY erasing_only ON agents.task_passages;
DROP POLICY erase ON agents.task_passages;
REVOKE ALL ON agents.task_passages FROM agents_erase;
DROP POLICY erasing_only ON agents.steps;
DROP POLICY erase ON agents.steps;
REVOKE ALL ON agents.steps FROM agents_erase;
DROP POLICY erasing_only ON agents.task_parts;
DROP POLICY erase ON agents.task_parts;
REVOKE ALL ON agents.task_parts FROM agents_erase;
DROP POLICY erasing_only ON agents.part_versions;
DROP POLICY erase ON agents.part_versions;
REVOKE ALL ON agents.part_versions FROM agents_erase;
DROP POLICY erasing_only ON agents.part_points;
DROP POLICY erase ON agents.part_points;
REVOKE ALL ON agents.part_points FROM agents_erase;
DROP POLICY erasing_only ON agents.chronology_runs;
DROP POLICY erase ON agents.chronology_runs;
REVOKE ALL ON agents.chronology_runs FROM agents_erase;
DROP POLICY erasing_only ON agents.parts;
DROP POLICY erase ON agents.parts;
REVOKE ALL ON agents.parts FROM agents_erase;
DROP POLICY erasing_only ON agents.problems;
DROP POLICY erase ON agents.problems;
REVOKE ALL ON agents.problems FROM agents_erase;
DROP POLICY erasing_only ON agents.problem_runs;
DROP POLICY erase ON agents.problem_runs;
REVOKE ALL ON agents.problem_runs FROM agents_erase;
DROP POLICY erasing_only ON agents.problem_files;
DROP POLICY erase ON agents.problem_files;
REVOKE ALL ON agents.problem_files FROM agents_erase;
DROP POLICY erasing_only ON agents.statements;
DROP POLICY erase ON agents.statements;
REVOKE ALL ON agents.statements FROM agents_erase;
DROP POLICY erasing_only ON agents.time_limits;
DROP POLICY erase ON agents.time_limits;
REVOKE ALL ON agents.time_limits FROM agents_erase;
DROP POLICY erasing_only ON agents.dates;
DROP POLICY erase ON agents.dates;
REVOKE ALL ON agents.dates FROM agents_erase;
DROP POLICY erasing_only ON agents.date_checks;
DROP POLICY erase ON agents.date_checks;
REVOKE ALL ON agents.date_checks FROM agents_erase;
DROP POLICY erasing_only ON agents.tables;
DROP POLICY erase ON agents.tables;
REVOKE ALL ON agents.tables FROM agents_erase;
DROP POLICY erasing_only ON agents.table_fills;
DROP POLICY erase ON agents.table_fills;
REVOKE ALL ON agents.table_fills FROM agents_erase;
DROP POLICY erasing_only ON agents.table_columns;
DROP POLICY erase ON agents.table_columns;
REVOKE ALL ON agents.table_columns FROM agents_erase;
DROP POLICY erasing_only ON agents.table_rows;
DROP POLICY erase ON agents.table_rows;
REVOKE ALL ON agents.table_rows FROM agents_erase;
DROP POLICY erasing_only ON agents.table_cells;
DROP POLICY erase ON agents.table_cells;
REVOKE ALL ON agents.table_cells FROM agents_erase;
DROP POLICY erasing_only ON agents.cell_points;
DROP POLICY erase ON agents.cell_points;
REVOKE ALL ON agents.cell_points FROM agents_erase;
DROP POLICY erasing_only ON agents.cell_edits;
DROP POLICY erase ON agents.cell_edits;
REVOKE ALL ON agents.cell_edits FROM agents_erase;
DROP POLICY erasing_only ON agents.drafts;
DROP POLICY erase ON agents.drafts;
REVOKE ALL ON agents.drafts FROM agents_erase;
DROP POLICY erasing_only ON agents.draft_files;
DROP POLICY erase ON agents.draft_files;
REVOKE ALL ON agents.draft_files FROM agents_erase;
DROP POLICY erasing_only ON agents.draft_sections;
DROP POLICY erase ON agents.draft_sections;
REVOKE ALL ON agents.draft_sections FROM agents_erase;
DROP POLICY erasing_only ON agents.draft_runs;
DROP POLICY erase ON agents.draft_runs;
REVOKE ALL ON agents.draft_runs FROM agents_erase;
DROP POLICY erasing_only ON agents.draft_paragraphs;
DROP POLICY erase ON agents.draft_paragraphs;
REVOKE ALL ON agents.draft_paragraphs FROM agents_erase;
DROP POLICY erasing_only ON agents.draft_edits;
DROP POLICY erase ON agents.draft_edits;
REVOKE ALL ON agents.draft_edits FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_reviews;
DROP POLICY erase ON agents.contract_reviews;
REVOKE ALL ON agents.contract_reviews FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_runs;
DROP POLICY erase ON agents.contract_runs;
REVOKE ALL ON agents.contract_runs FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_rules;
DROP POLICY erase ON agents.contract_rules;
REVOKE ALL ON agents.contract_rules FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_quotes;
DROP POLICY erase ON agents.contract_quotes;
REVOKE ALL ON agents.contract_quotes FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_edits;
DROP POLICY erase ON agents.contract_edits;
REVOKE ALL ON agents.contract_edits FROM agents_erase;
DROP POLICY erasing_only ON agents.contract_decisions;
DROP POLICY erase ON agents.contract_decisions;
REVOKE ALL ON agents.contract_decisions FROM agents_erase;
REVOKE EXECUTE ON FUNCTION agents.scrub(jsonb, text, text[]), agents.draft_open(uuid) FROM agents_erase;
REVOKE USAGE ON SCHEMA agents FROM agents_erase;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'agents' AND roles @> '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] AND roles <@ '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] LOOP
    EXECUTE format('ALTER POLICY %I ON agents.%I TO public', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
