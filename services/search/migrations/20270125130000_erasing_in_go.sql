-- +goose Up
-- Erasing: a matter's or file's passages are now listed and erased in Go, as
-- search_erase, in services/search/internal/store/erase.go (see core's migration
-- of the same name).
-- Rules written for the services name them, so a role that logs in as no one
-- sees only the rules made for it.
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'search' AND roles = '{public}' LOOP
    EXECUTE format('ALTER POLICY %I ON search.%I TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT USAGE ON SCHEMA search TO search_erase;
GRANT SELECT (id, firm_id, matter_id, file_id), DELETE ON search.passages TO search_erase;
CREATE POLICY erase ON search.passages TO search_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON search.passages AS RESTRICTIVE TO search_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP FUNCTION search.erase(uuid,boolean), search.erasing(uuid), search.list_erasing(uuid,uuid,integer);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION search.erase(p_deletion uuid, p_count_only boolean)
 RETURNS bigint
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'search'
AS $function$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF p_count_only THEN SELECT count(*) INTO n FROM search.passages WHERE firm_id = e.firm AND matter_id = e.matter AND (e.file IS NULL OR file_id = e.file);
  ELSE DELETE FROM search.passages WHERE firm_id = e.firm AND matter_id = e.matter AND (e.file IS NULL OR file_id = e.file); GET DIAGNOSTICS n = ROW_COUNT; END IF;
  RETURN n;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION search.erase(uuid,boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION search.erase(uuid,boolean) TO app_search;

-- +goose StatementBegin
CREATE FUNCTION search.erasing(p_deletion uuid)
 RETURNS TABLE(firm uuid, matter uuid, file uuid)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'search'
AS $function$ SELECT firm, matter, file FROM core.erasing(p_deletion) $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION search.erasing(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION search.erasing(uuid) TO app_search;

-- +goose StatementBegin
CREATE FUNCTION search.list_erasing(p_deletion uuid, p_after uuid, p_limit integer)
 RETURNS SETOF uuid
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'search'
AS $function$
  SELECT p.id FROM search.passages p JOIN core.erasing(p_deletion) e ON p.firm_id = e.firm AND p.matter_id = e.matter AND (e.file IS NULL OR p.file_id = e.file)
  WHERE p_after IS NULL OR p.id > p_after ORDER BY p.id LIMIT p_limit $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION search.list_erasing(uuid,uuid,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION search.list_erasing(uuid,uuid,integer) TO app_search;

DROP POLICY erasing_only ON search.passages;
DROP POLICY erase ON search.passages;
REVOKE ALL ON search.passages FROM search_erase;
REVOKE USAGE ON SCHEMA search FROM search_erase;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'search' AND roles @> '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] AND roles <@ '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] LOOP
    EXECUTE format('ALTER POLICY %I ON search.%I TO public', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
