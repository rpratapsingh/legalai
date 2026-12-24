-- +goose Up
-- Moving business steps into Go, the last area: erasing. What core does is now
-- Go in services/core/internal/work/erase.go, and each service erases its own
-- part in Go too, instead of the functions core.due_deletions, start_erasing,
-- count_erasing, finish_erasing, late_deletions, agents.erase, research.erase,
-- search.erase, search.erasing, search.list_erasing and modelgw.erase.
--
-- Each runs as a role of its own that logs in as no one and that the service
-- becomes for one transaction (infra/local/postgres/01-roles.sql): core_erase,
-- agents_erase, research_erase, search_erase and modelgw_erase. A restrictive
-- rule on every table they touch lets them reach only rows of a matter that is,
-- or one of whose files is, being erased now (core.erasing_in). Erasing a file
-- also blanks its words inside other saved rows of the matter, so it is the
-- matter that decides, not the file.
--
-- core_erase may list what is due and start it only when it is due and no legal
-- hold applies, save counts once, and finish (core.keep_erasing_rules).
-- Staying in the database: core.erasing, which says what a deletion being erased
-- covers, core.erasing_in, and agents.scrub and research.scrub, which blank an
-- erased file's words inside saved sources.

-- +goose StatementBegin
CREATE FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p_firm AND matter_id = p_matter AND state = 'erasing') $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.erasing_in(uuid, uuid) FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO core_erase, agents_erase, research_erase, search_erase, modelgw_erase;
GRANT EXECUTE ON FUNCTION core.erasing_in(uuid, uuid), core.erasing(uuid) TO core_erase, agents_erase, research_erase, search_erase, modelgw_erase;
GRANT EXECUTE ON FUNCTION core.held(uuid, uuid, uuid), core.lock_for_change(uuid), core.only_ids(jsonb), core.my_firm() TO core_erase;

-- Rules written for the services name them, so a role that logs in as no one
-- sees only the rules made for it.
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'core' AND roles = '{public}' LOOP
    EXECUTE format('ALTER POLICY %I ON core.%I TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd

GRANT SELECT, UPDATE (state, counts, erased_at) ON core.deletions TO core_erase;
CREATE POLICY erase_read ON core.deletions FOR SELECT TO core_erase USING (true);
CREATE POLICY erase_change ON core.deletions FOR UPDATE TO core_erase USING (true) WITH CHECK (true); -- core.keep_erasing_rules decides
-- +goose StatementBegin
CREATE FUNCTION core.keep_erasing_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
BEGIN
  IF current_user <> 'core_erase' THEN RETURN NEW; END IF;
  IF OLD.state = 'trash' AND NEW.state = 'erasing' AND NEW.counts = OLD.counts AND OLD.erase_after <= now() AND NOT core.held(OLD.firm_id, OLD.client_id, OLD.matter_id) THEN RETURN NEW; END IF;
  IF OLD.state = 'erasing' AND NEW.state = 'erasing' AND OLD.counts = '{}' THEN RETURN NEW; END IF;
  IF OLD.state = 'erasing' AND NEW.state = 'erased' THEN NEW.erased_at := now(); RETURN NEW; END IF;
  -- A file in the trash goes with its matter.
  IF OLD.state = 'trash' AND NEW.state = 'restored' AND OLD.file_id IS NOT NULL
     AND EXISTS (SELECT 1 FROM core.deletions d WHERE d.firm_id = OLD.firm_id AND d.matter_id = OLD.matter_id AND d.file_id IS NULL AND d.state = 'erasing') THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_erasing_rules BEFORE UPDATE ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.keep_erasing_rules();

GRANT SELECT (firm_id, matter_id, id), DELETE ON core.files TO core_erase;
CREATE POLICY erase ON core.files TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.files AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT (firm_id, matter_id), DELETE ON core.folders TO core_erase;
CREATE POLICY erase ON core.folders TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.folders AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT (firm_id, matter_id), DELETE ON core.work TO core_erase;
CREATE POLICY erase ON core.work TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.work AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT (firm_id, id), DELETE ON core.matters TO core_erase;
CREATE POLICY erase ON core.matters TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.matters AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, id)) WITH CHECK (core.erasing_in(firm_id, id));
GRANT INSERT (firm_id, person_id, matter_id, action) ON core.activity TO core_erase;
CREATE POLICY erase_log ON core.activity FOR INSERT TO core_erase WITH CHECK (action IN ('file.erased', 'deletion.erased') AND core.erasing_in(firm_id, matter_id));

-- User sync logs as the key's maker. It used the rule for everyone, which now
-- names the services, so it gets one of its own.
CREATE POLICY sync_log ON core.activity FOR INSERT TO core_sync WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));

DROP FUNCTION core.count_erasing(uuid,jsonb), core.due_deletions(), core.finish_erasing(uuid), core.late_deletions(), core.start_erasing(uuid);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.count_erasing(p_id uuid, p_counts jsonb)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  UPDATE core.deletions SET counts = p_counts WHERE id = p_id AND state = 'erasing' AND counts = '{}' $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.count_erasing(uuid,jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.count_erasing(uuid,jsonb) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.due_deletions()
 RETURNS SETOF uuid
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  SELECT d.id FROM core.deletions d WHERE d.state = 'erasing' OR d.state = 'trash' AND d.erase_after <= now() AND NOT core.held(d.firm_id, d.client_id, d.matter_id) ORDER BY d.erase_after LIMIT 200 $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.due_deletions() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.due_deletions() TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.finish_erasing(p_id uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE d core.deletions; files bigint;
BEGIN
  SELECT * INTO d FROM core.deletions WHERE id = p_id FOR UPDATE;
  IF d.state = 'erased' THEN RETURN; END IF; -- the same call again
  IF d.state IS DISTINCT FROM 'erasing' THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  SELECT count(*) INTO files FROM core.files WHERE firm_id = d.firm_id AND matter_id = d.matter_id AND (d.file_id IS NULL OR id = d.file_id);
  DELETE FROM core.files WHERE firm_id = d.firm_id AND matter_id = d.matter_id AND (d.file_id IS NULL OR id = d.file_id);
  IF d.file_id IS NULL THEN
    UPDATE core.deletions SET state = 'restored' WHERE firm_id = d.firm_id AND matter_id = d.matter_id AND file_id IS NOT NULL AND state = 'trash'; -- gone with the matter
    DELETE FROM core.folders WHERE firm_id = d.firm_id AND matter_id = d.matter_id;
    DELETE FROM core.work WHERE firm_id = d.firm_id AND matter_id = d.matter_id;
    DELETE FROM core.matters WHERE firm_id = d.firm_id AND id = d.matter_id;
  END IF;
  UPDATE core.deletions SET state = 'erased', erased_at = now(), counts = counts || jsonb_build_object('files', files) WHERE id = p_id;
  INSERT INTO core.activity (firm_id, person_id, matter_id, action) VALUES (d.firm_id, coalesce(d.decided_by, d.asked_by), d.matter_id, CASE WHEN d.file_id IS NULL THEN 'deletion.erased' ELSE 'file.erased' END);
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.finish_erasing(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.finish_erasing(uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.late_deletions()
 RETURNS bigint
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  SELECT count(*) FROM core.deletions d WHERE d.state IN ('trash', 'erasing') AND d.erase_after < now() - interval '1 day' AND (d.state = 'erasing' OR NOT core.held(d.firm_id, d.client_id, d.matter_id)) $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.late_deletions() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.late_deletions() TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.start_erasing(p_id uuid)
 RETURNS TABLE(firm uuid, matter uuid, file uuid)
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE d core.deletions;
BEGIN
  SELECT * INTO d FROM core.deletions WHERE id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF d.state = 'trash' THEN
    PERFORM core.lock_matter(d.firm_id, d.matter_id);
    UPDATE core.deletions SET state = 'erasing' WHERE id = p_id AND state = 'trash' AND erase_after <= now() AND NOT core.held(d.firm_id, d.client_id, d.matter_id);
  END IF;
  RETURN QUERY SELECT firm_id, matter_id, file_id FROM core.deletions WHERE id = p_id AND state = 'erasing';
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.start_erasing(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.start_erasing(uuid) TO app_core;

DROP POLICY erase_log ON core.activity;
DROP POLICY sync_log ON core.activity;
REVOKE INSERT ON core.activity FROM core_erase;
DROP POLICY erasing_only ON core.matters;
DROP POLICY erase ON core.matters;
REVOKE ALL ON core.matters FROM core_erase;
DROP POLICY erasing_only ON core.work;
DROP POLICY erase ON core.work;
REVOKE ALL ON core.work FROM core_erase;
DROP POLICY erasing_only ON core.folders;
DROP POLICY erase ON core.folders;
REVOKE ALL ON core.folders FROM core_erase;
DROP POLICY erasing_only ON core.files;
DROP POLICY erase ON core.files;
REVOKE ALL ON core.files FROM core_erase;
DROP TRIGGER keep_erasing_rules ON core.deletions;
DROP FUNCTION core.keep_erasing_rules();
DROP POLICY erase_change ON core.deletions;
DROP POLICY erase_read ON core.deletions;
REVOKE ALL ON core.deletions FROM core_erase;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT tablename, policyname FROM pg_policies WHERE schemaname = 'core' AND roles @> '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] AND roles <@ '{app_core,app_research,app_agents,app_ingest,app_search,app_modelgw,app_corpus,app_control}'::name[] LOOP
    EXECUTE format('ALTER POLICY %I ON core.%I TO public', r.policyname, r.tablename);
  END LOOP;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION core.held(uuid, uuid, uuid), core.lock_for_change(uuid), core.only_ids(jsonb), core.my_firm() FROM core_erase;
REVOKE EXECUTE ON FUNCTION core.erasing(uuid) FROM core_erase, agents_erase, research_erase, search_erase, modelgw_erase;
DROP FUNCTION core.erasing_in(uuid, uuid);
REVOKE USAGE ON SCHEMA core FROM core_erase, agents_erase, research_erase, search_erase, modelgw_erase;
