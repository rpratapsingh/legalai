-- +goose Up
-- Takes out what quotes an erased file, wherever it sits in stored JSON: the
-- source stays as a place marked "Erased file", without its words.
-- +goose StatementBegin
CREATE FUNCTION agents.scrub(p jsonb, p_document text, p_passages text[]) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, agents AS $$
BEGIN
  IF jsonb_typeof(p) = 'array' THEN RETURN coalesce((SELECT jsonb_agg(agents.scrub(v, p_document, p_passages) ORDER BY n) FROM jsonb_array_elements(p) WITH ORDINALITY x(v, n)), '[]');
  ELSIF jsonb_typeof(p) = 'object' THEN
    IF p->>'passageId' = ANY (p_passages) OR p->>'documentId' = p_document THEN
      RETURN (SELECT jsonb_object_agg(k, CASE WHEN k = 'title' THEN to_jsonb('Erased file'::text) WHEN k IN ('quote', 'text', 'body', 'sentence') THEN to_jsonb(''::text) ELSE v END) FROM jsonb_each(p) x(k, v));
    END IF;
    RETURN coalesce((SELECT jsonb_object_agg(k, agents.scrub(v, p_document, p_passages)) FROM jsonb_each(p) x(k, v)), '{}');
  END IF;
  RETURN p;
END $$;
-- +goose StatementEnd
-- Acts only on what core.erasing allows: approved, due and not held.
-- A whole matter loses every row. For one file, everything found in it goes, and
-- so do the working notes of each task that read it, because they repeat its
-- words. Finished answers stay, without its quotes.
-- +goose StatementBegin
CREATE FUNCTION agents.erase(p_deletion uuid, p_passages text[], p_count_only boolean) RETURNS bigint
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
REVOKE ALL ON FUNCTION agents.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.erase(uuid,text[],boolean) TO app_agents;
-- +goose Down
DROP FUNCTION agents.erase(uuid,text[],boolean), agents.scrub(jsonb,text,text[]);
