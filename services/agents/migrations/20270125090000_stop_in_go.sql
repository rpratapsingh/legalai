-- +goose Up
-- Moving business steps into Go: stopping the work of someone who may no longer
-- edit the matter is now Go, in services/agents/internal/job (Stop), instead of
-- the six functions agents.abandon, abandon_contract, abandon_draft,
-- abandon_problems, abandon_table and abandon_task.
--
-- Nobody is signed in then, and the person's own rights no longer reach the
-- matter, so the step switches to agents_stop: a role that logs in as no one and
-- that app_agents may become for one transaction, without gaining its rights
-- otherwise (infra/local/postgres/01-roles.sql). It sees only IDs and states, and
-- changes only a state. agents.keep_stop_only allows a change only from a state of
-- work in progress to stopped, and writes the note and the time itself.
GRANT USAGE ON SCHEMA agents TO agents_stop;

-- +goose StatementBegin
CREATE FUNCTION agents.keep_stop_only() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, agents AS $$
DECLARE fixed jsonb := '{}';
BEGIN
  IF current_user <> 'agents_stop' THEN RETURN NEW; END IF;
  -- TG_ARGV: the column for the note or '-', 'finished' when the row keeps an end time, and the states of work in progress.
  IF NEW.status <> 'stopped' OR NOT (OLD.status = ANY (TG_ARGV[2]::text[])) THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
  IF TG_ARGV[0] <> '-' THEN fixed := fixed || jsonb_build_object(TG_ARGV[0], 'The person who started this can no longer edit the matter.'); END IF;
  IF TG_ARGV[1] = 'finished' THEN fixed := fixed || jsonb_build_object('finished_at', now()); END IF;
  NEW := jsonb_populate_record(NEW, fixed);
  RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.keep_stop_only() FROM PUBLIC;

GRANT SELECT (id, status, run_id), UPDATE (status) ON agents.parts TO agents_stop;
CREATE POLICY stop_only ON agents.parts FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.parts FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.parts FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'no', '{waiting,reading,sorting}');

GRANT SELECT (id, status), UPDATE (status) ON agents.chronology_runs TO agents_stop;
CREATE POLICY stop_only ON agents.chronology_runs FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.chronology_runs FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.chronology_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{planning,waiting,working}');

GRANT SELECT (id, status, run_id), UPDATE (status) ON agents.contract_rules TO agents_stop;
CREATE POLICY stop_only ON agents.contract_rules FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.contract_rules FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.contract_rules FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,reading}');

GRANT SELECT (id, status), UPDATE (status) ON agents.contract_runs TO agents_stop;
CREATE POLICY stop_only ON agents.contract_runs FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.contract_runs FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.contract_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT SELECT (id, status, run_id), UPDATE (status) ON agents.draft_sections TO agents_stop;
CREATE POLICY stop_only ON agents.draft_sections FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.draft_sections FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.draft_sections FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,writing}');

GRANT SELECT (id, status), UPDATE (status) ON agents.draft_runs TO agents_stop;
CREATE POLICY stop_only ON agents.draft_runs FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.draft_runs FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.draft_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT SELECT (status, run_id), UPDATE (status) ON agents.problem_files TO agents_stop;
CREATE POLICY stop_only ON agents.problem_files FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.problem_files FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.problem_files FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'no', '{queued,reading}');

GRANT SELECT (id, status), UPDATE (status) ON agents.problem_runs TO agents_stop;
CREATE POLICY stop_only ON agents.problem_runs FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.problem_runs FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.problem_runs FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{working}');

GRANT SELECT (id, status, fill_id), UPDATE (status) ON agents.table_cells TO agents_stop;
CREATE POLICY stop_only ON agents.table_cells FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.table_cells FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.table_cells FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('note', 'no', '{queued,reading}');

GRANT SELECT (id, status), UPDATE (status) ON agents.table_fills TO agents_stop;
CREATE POLICY stop_only ON agents.table_fills FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.table_fills FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.table_fills FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{working}');

GRANT SELECT (id, status, part_id), UPDATE (status) ON agents.part_versions TO agents_stop;
CREATE POLICY stop_only ON agents.part_versions FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.part_versions FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.part_versions FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('-', 'finished', '{queued,working}');

GRANT SELECT (id, status), UPDATE (status) ON agents.tasks TO agents_stop;
CREATE POLICY stop_only ON agents.tasks FOR SELECT TO agents_stop USING (true);
CREATE POLICY stop_only_change ON agents.tasks FOR UPDATE TO agents_stop USING (true);
CREATE TRIGGER stop_only BEFORE UPDATE ON agents.tasks FOR EACH ROW EXECUTE FUNCTION agents.keep_stop_only('problem', 'finished', '{working,waiting}');

-- Stopping a task's parts reads which task each part belongs to.
GRANT SELECT (id, task_id) ON agents.task_parts TO agents_stop;
GRANT SELECT (kind) ON agents.part_versions TO agents_stop;
CREATE POLICY stop_only ON agents.task_parts FOR SELECT TO agents_stop USING (true);

-- A section still being written belongs to a draft that is not ready (a working
-- run keeps it open), so stopping it reopens nothing.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.keep_ready_honest() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, agents AS $$
DECLARE d uuid;
BEGIN
  IF current_user = 'agents_stop' THEN RETURN NEW; END IF;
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

DROP FUNCTION agents.abandon(uuid), agents.abandon_contract(uuid), agents.abandon_draft(uuid), agents.abandon_problems(uuid), agents.abandon_table(uuid), agents.abandon_task(uuid);

-- +goose Down

-- +goose StatementBegin
CREATE FUNCTION agents.abandon(p_run uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.parts SET status = 'stopped' WHERE run_id = p_run AND status IN ('waiting','reading','sorting');
  UPDATE agents.chronology_runs SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_run AND status IN ('planning','waiting','working') $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon(uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION agents.abandon_contract(p_run uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.contract_rules SET status = 'stopped', note = 'The person who started this can no longer edit the matter.' WHERE run_id = p_run AND status IN ('queued','reading');
  UPDATE agents.contract_runs SET status = 'stopped', finished_at = now() WHERE id = p_run AND status = 'working' $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_contract(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_contract(uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION agents.abandon_draft(p_run uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.draft_sections SET status = 'stopped', note = 'The person who started this can no longer edit the matter.' WHERE run_id = p_run AND status IN ('queued','writing');
  UPDATE agents.draft_runs SET status = 'stopped', finished_at = now() WHERE id = p_run AND status = 'working' $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_draft(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_draft(uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION agents.abandon_problems(p_run uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.problem_files SET status='stopped' WHERE run_id=p_run AND status IN ('queued','reading');
  UPDATE agents.problem_runs SET status='stopped', finished_at=now(), problem='The person who started this can no longer edit the matter.' WHERE id=p_run AND status='working' $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_problems(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_problems(uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION agents.abandon_table(p_fill uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.table_cells SET status='stopped', note='The person who started this can no longer edit the matter.' WHERE fill_id=p_fill AND status IN ('queued','reading');
  UPDATE agents.table_fills SET status='stopped', finished_at=now() WHERE id=p_fill AND status='working' $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_table(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_table(uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION agents.abandon_task(p_task uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'agents'
AS $function$
  UPDATE agents.part_versions v SET status = 'stopped', finished_at = now() FROM agents.task_parts p
    WHERE p.id = v.part_id AND (p.task_id = p_task AND v.kind = 'first' OR v.id = p_task) AND v.status IN ('queued','working');
  UPDATE agents.tasks SET status = 'stopped', finished_at = now(), problem = 'The person who started this can no longer edit the matter.'
    WHERE id = p_task AND status IN ('working','waiting') $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION agents.abandon_task(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION agents.abandon_task(uuid) TO app_agents;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION agents.keep_ready_honest() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, agents AS $$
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
DROP POLICY stop_only ON agents.task_parts;
REVOKE ALL ON agents.task_parts FROM agents_stop;

DROP TRIGGER stop_only ON agents.parts;
DROP POLICY stop_only_change ON agents.parts;
DROP POLICY stop_only ON agents.parts;
REVOKE ALL ON agents.parts FROM agents_stop;

DROP TRIGGER stop_only ON agents.chronology_runs;
DROP POLICY stop_only_change ON agents.chronology_runs;
DROP POLICY stop_only ON agents.chronology_runs;
REVOKE ALL ON agents.chronology_runs FROM agents_stop;

DROP TRIGGER stop_only ON agents.contract_rules;
DROP POLICY stop_only_change ON agents.contract_rules;
DROP POLICY stop_only ON agents.contract_rules;
REVOKE ALL ON agents.contract_rules FROM agents_stop;

DROP TRIGGER stop_only ON agents.contract_runs;
DROP POLICY stop_only_change ON agents.contract_runs;
DROP POLICY stop_only ON agents.contract_runs;
REVOKE ALL ON agents.contract_runs FROM agents_stop;

DROP TRIGGER stop_only ON agents.draft_sections;
DROP POLICY stop_only_change ON agents.draft_sections;
DROP POLICY stop_only ON agents.draft_sections;
REVOKE ALL ON agents.draft_sections FROM agents_stop;

DROP TRIGGER stop_only ON agents.draft_runs;
DROP POLICY stop_only_change ON agents.draft_runs;
DROP POLICY stop_only ON agents.draft_runs;
REVOKE ALL ON agents.draft_runs FROM agents_stop;

DROP TRIGGER stop_only ON agents.problem_files;
DROP POLICY stop_only_change ON agents.problem_files;
DROP POLICY stop_only ON agents.problem_files;
REVOKE ALL ON agents.problem_files FROM agents_stop;

DROP TRIGGER stop_only ON agents.problem_runs;
DROP POLICY stop_only_change ON agents.problem_runs;
DROP POLICY stop_only ON agents.problem_runs;
REVOKE ALL ON agents.problem_runs FROM agents_stop;

DROP TRIGGER stop_only ON agents.table_cells;
DROP POLICY stop_only_change ON agents.table_cells;
DROP POLICY stop_only ON agents.table_cells;
REVOKE ALL ON agents.table_cells FROM agents_stop;

DROP TRIGGER stop_only ON agents.table_fills;
DROP POLICY stop_only_change ON agents.table_fills;
DROP POLICY stop_only ON agents.table_fills;
REVOKE ALL ON agents.table_fills FROM agents_stop;

DROP TRIGGER stop_only ON agents.part_versions;
DROP POLICY stop_only_change ON agents.part_versions;
DROP POLICY stop_only ON agents.part_versions;
REVOKE ALL ON agents.part_versions FROM agents_stop;

DROP TRIGGER stop_only ON agents.tasks;
DROP POLICY stop_only_change ON agents.tasks;
DROP POLICY stop_only ON agents.tasks;
REVOKE ALL ON agents.tasks FROM agents_stop;

DROP FUNCTION agents.keep_stop_only();
REVOKE USAGE ON SCHEMA agents FROM agents_stop;
