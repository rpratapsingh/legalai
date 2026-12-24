-- +goose Up
-- Erasing: the records of a matter's model calls, and an erased file's words in
-- them, are now erased in Go, as modelgw_erase, in
-- services/modelgw/internal/modelcalls/erase.go (see core's migration of the same
-- name).
-- Rules written for the services name them, so a role that logs in as no one
-- sees only the rules made for it.
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'modelgw' AND roles = '{public}' LOOP
    EXECUTE format('ALTER POLICY %I ON modelgw.%I TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
GRANT USAGE ON SCHEMA modelgw TO modelgw_erase;
GRANT SELECT, DELETE, UPDATE (reply, turns, reply_calls, erased) ON modelgw.model_calls TO modelgw_erase;
CREATE POLICY erase ON modelgw.model_calls TO modelgw_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON modelgw.model_calls AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, UPDATE (text, erased) ON modelgw.model_call_sources TO modelgw_erase;
CREATE POLICY erase ON modelgw.model_call_sources TO modelgw_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON modelgw.model_call_sources AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP FUNCTION modelgw.erase(uuid,text[],boolean);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION modelgw.erase(p_deletion uuid, p_passages text[], p_count_only boolean)
 RETURNS bigint
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'modelgw'
AS $function$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.file IS NULL THEN
    SELECT count(*) INTO n FROM modelgw.model_calls WHERE firm_id = e.firm AND matter_id = e.matter;
    IF NOT p_count_only THEN DELETE FROM modelgw.model_calls WHERE firm_id = e.firm AND matter_id = e.matter; END IF;
    RETURN n;
  END IF;
  SELECT count(*) INTO n FROM modelgw.model_calls c WHERE c.firm_id = e.firm AND c.matter_id = e.matter AND c.passages && p_passages
    AND (c.reply <> '' OR c.turns <> '[]' OR c.reply_calls <> '[]' OR EXISTS (SELECT 1 FROM modelgw.model_call_sources s WHERE s.call_id = c.id AND s.passage_id = ANY (p_passages) AND s.text <> ''));
  IF NOT p_count_only THEN
    UPDATE modelgw.model_call_sources SET text = '', erased = true WHERE firm_id = e.firm AND matter_id = e.matter AND passage_id = ANY (p_passages) AND text <> '';
    UPDATE modelgw.model_calls SET reply = '', turns = '[]', reply_calls = '[]', erased = true
    WHERE firm_id = e.firm AND matter_id = e.matter AND passages && p_passages AND (reply <> '' OR turns <> '[]' OR reply_calls <> '[]' OR NOT erased);
  END IF;
  RETURN n;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION modelgw.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION modelgw.erase(uuid,text[],boolean) TO app_modelgw;

DROP POLICY erasing_only ON modelgw.model_call_sources;
DROP POLICY erase ON modelgw.model_call_sources;
REVOKE ALL ON modelgw.model_call_sources FROM modelgw_erase;
DROP POLICY erasing_only ON modelgw.model_calls;
DROP POLICY erase ON modelgw.model_calls;
REVOKE ALL ON modelgw.model_calls FROM modelgw_erase;
REVOKE USAGE ON SCHEMA modelgw FROM modelgw_erase;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'modelgw' AND roles @> '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] AND roles <@ '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] LOOP
    EXECUTE format('ALTER POLICY %I ON modelgw.%I TO public', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
