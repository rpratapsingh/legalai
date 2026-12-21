-- +goose Up
-- Takes out what quotes an erased file, wherever it sits in stored JSON: the
-- source stays as a place marked "Erased file", without its words.
-- +goose StatementBegin
CREATE FUNCTION research.scrub(p jsonb, p_document text, p_passages text[]) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, research AS $$
BEGIN
  IF jsonb_typeof(p) = 'array' THEN RETURN coalesce((SELECT jsonb_agg(research.scrub(v, p_document, p_passages) ORDER BY n) FROM jsonb_array_elements(p) WITH ORDINALITY x(v, n)), '[]');
  ELSIF jsonb_typeof(p) = 'object' THEN
    IF p->>'passageId' = ANY (p_passages) OR p->>'documentId' = p_document THEN
      RETURN (SELECT jsonb_object_agg(k, CASE WHEN k = 'title' THEN to_jsonb('Erased file'::text) WHEN k IN ('quote', 'text', 'body', 'sentence') THEN to_jsonb(''::text) ELSE v END) FROM jsonb_each(p) x(k, v));
    END IF;
    RETURN coalesce((SELECT jsonb_object_agg(k, research.scrub(v, p_document, p_passages)) FROM jsonb_each(p) x(k, v)), '{}');
  END IF;
  RETURN p;
END $$;
-- +goose StatementEnd
-- Acts only on what core.erasing allows: approved, due and not held. A whole
-- matter loses its threads. For one file, answers stay and its quotes go.
-- +goose StatementBegin
CREATE FUNCTION research.erase(p_deletion uuid, p_passages text[], p_count_only boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, research AS $$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.document IS NULL THEN
    SELECT (SELECT count(*) FROM research.threads WHERE firm_id = e.firm AND project_id = e.project) + (SELECT count(*) FROM research.questions WHERE firm_id = e.firm AND project_id = e.project)
      + (SELECT count(*) FROM research.paragraphs WHERE firm_id = e.firm AND project_id = e.project) INTO n;
    IF NOT p_count_only THEN DELETE FROM research.threads WHERE firm_id = e.firm AND project_id = e.project; END IF;
    RETURN n;
  END IF;
  SELECT count(*) INTO n FROM research.paragraphs WHERE firm_id = e.firm AND project_id = e.project AND sources <> research.scrub(sources, e.document::text, p_passages);
  IF NOT p_count_only THEN
    UPDATE research.paragraphs SET sources = research.scrub(sources, e.document::text, p_passages) WHERE firm_id = e.firm AND project_id = e.project AND sources <> research.scrub(sources, e.document::text, p_passages);
  END IF;
  RETURN n;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION research.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION research.erase(uuid,text[],boolean) TO app_research;
-- +goose Down
DROP FUNCTION research.erase(uuid,text[],boolean), research.scrub(jsonb,text,text[]);
