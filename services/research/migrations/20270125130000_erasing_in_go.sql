-- +goose Up
-- Erasing: a matter's threads, and an erased file's words in answers, are now
-- erased in Go, as research_erase, in services/research/internal/threads/erase.go
-- (see core's migration of the same name). research.scrub stays.
-- Rules written for the services name them, so a role that logs in as no one
-- sees only the rules made for it.
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'research' AND roles = '{public}' LOOP
    EXECUTE format('ALTER POLICY %I ON research.%I TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT USAGE ON SCHEMA research TO research_erase;
GRANT EXECUTE ON FUNCTION research.scrub(jsonb, text, text[]) TO research_erase;
GRANT SELECT, DELETE ON research.threads TO research_erase;
CREATE POLICY erase ON research.threads TO research_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON research.threads AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT ON research.questions TO research_erase;
CREATE POLICY erase ON research.questions TO research_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON research.questions AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, UPDATE (sources) ON research.paragraphs TO research_erase;
CREATE POLICY erase ON research.paragraphs TO research_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON research.paragraphs AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP FUNCTION research.erase(uuid,text[],boolean);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION research.erase(p_deletion uuid, p_passages text[], p_count_only boolean)
 RETURNS bigint
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'research'
AS $function$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.file IS NULL THEN
    SELECT (SELECT count(*) FROM research.threads WHERE firm_id = e.firm AND matter_id = e.matter) + (SELECT count(*) FROM research.questions WHERE firm_id = e.firm AND matter_id = e.matter)
      + (SELECT count(*) FROM research.paragraphs WHERE firm_id = e.firm AND matter_id = e.matter) INTO n;
    IF NOT p_count_only THEN DELETE FROM research.threads WHERE firm_id = e.firm AND matter_id = e.matter; END IF;
    RETURN n;
  END IF;
  SELECT count(*) INTO n FROM research.paragraphs WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> research.scrub(sources, e.file::text, p_passages);
  IF NOT p_count_only THEN
    UPDATE research.paragraphs SET sources = research.scrub(sources, e.file::text, p_passages) WHERE firm_id = e.firm AND matter_id = e.matter AND sources <> research.scrub(sources, e.file::text, p_passages);
  END IF;
  RETURN n;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION research.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION research.erase(uuid,text[],boolean) TO app_research;

DROP POLICY erasing_only ON research.paragraphs;
DROP POLICY erase ON research.paragraphs;
REVOKE ALL ON research.paragraphs FROM research_erase;
DROP POLICY erasing_only ON research.questions;
DROP POLICY erase ON research.questions;
REVOKE ALL ON research.questions FROM research_erase;
DROP POLICY erasing_only ON research.threads;
DROP POLICY erase ON research.threads;
REVOKE ALL ON research.threads FROM research_erase;
REVOKE EXECUTE ON FUNCTION research.scrub(jsonb, text, text[]) FROM research_erase;
REVOKE USAGE ON SCHEMA research FROM research_erase;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'research' AND roles @> '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] AND roles <@ '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] LOOP
    EXECUTE format('ALTER POLICY %I ON research.%I TO public', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
