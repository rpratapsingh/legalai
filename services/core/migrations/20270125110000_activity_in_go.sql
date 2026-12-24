-- +goose Up
-- Moving business steps into Go: the calls other services made into core's
-- database are now core's API, and core does them in Go.
--  * core.check_usage is usage.Check. Research asks through ActivityService.
--    Anyone may read core.month_use: their own firm's total and limit, never
--    whose use it was.
--  * core.log_use is activity.Use. Research asks through ActivityService. A
--    person may read their own entries of the last hour, so something opened
--    again is logged once.
--  * core.log_decision is activity.Decision. Agents ask through DecisionService.
--  * core.record_usage is usage.Record. The model gateway's reports come with no
--    one signed in, so it runs as core_usage: a role that logs in as no one and
--    that core becomes for one transaction (infra/local/postgres/01-roles.sql). It
--    may add to the usage counts and the reports seen, and see whose firm a
--    person is in through core.person_firms, and nothing else.
CREATE VIEW core.month_use WITH (security_barrier) AS
  SELECT f.id AS firm_id, f.monthly_tokens,
    (SELECT coalesce(sum(u.input_tokens + u.output_tokens), 0)::bigint FROM core.usage u
     WHERE u.firm_id = f.id AND u.day >= date_trunc('month', now() AT TIME ZONE 'Asia/Kolkata')::date) AS used
  FROM core.firms f WHERE f.id = (SELECT core.my_firm());
GRANT SELECT ON core.month_use TO app_core;

GRANT SELECT ON core.activity TO app_core;
CREATE POLICY own_recent ON core.activity FOR SELECT TO app_core
  USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()) AND at > now() - interval '1 hour');

GRANT USAGE ON SCHEMA core TO core_usage;
CREATE VIEW core.person_firms WITH (security_barrier) AS SELECT firm_id, id FROM core.people;
GRANT SELECT ON core.person_firms TO core_usage;
GRANT SELECT (id, at), INSERT (id), DELETE ON core.usage_reports TO core_usage;
GRANT SELECT (day, firm_id, matter_id, person_id, job, model, calls, input_tokens, output_tokens, cached_tokens),
  INSERT (day, firm_id, matter_id, person_id, job, model, calls, input_tokens, output_tokens, cached_tokens),
  UPDATE (calls, input_tokens, output_tokens, cached_tokens) ON core.usage TO core_usage;
CREATE POLICY reports ON core.usage_reports TO core_usage USING (true) WITH CHECK (true);
CREATE POLICY counts ON core.usage TO core_usage USING (true) WITH CHECK (true);

DROP FUNCTION core.check_usage(), core.log_use(uuid, text, uuid), core.record_usage(uuid, jsonb), core.log_decision(uuid, text, uuid, text, uuid);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.check_usage()
 RETURNS void
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF (SELECT coalesce(sum(input_tokens + output_tokens), 0) FROM core.usage WHERE firm_id = core.my_firm() AND day >= date_trunc('month', now() AT TIME ZONE 'Asia/Kolkata')::date)
     >= (SELECT monthly_tokens FROM core.firms WHERE id = core.my_firm()) THEN
    RAISE EXCEPTION 'the monthly limit is used up' USING ERRCODE = '53400';
  END IF;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.check_usage() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.check_usage() TO app_core, app_research;

-- +goose StatementBegin
CREATE FUNCTION core.log_decision(p_matter uuid, p_on text, p_item uuid, p_how text, p_in uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF p_on NOT IN ('date', 'time_limit', 'date_check', 'problem', 'cell', 'rule', 'edit', 'draft', 'section', 'paragraph', 'note')
    OR p_how !~ '^[a-z_]{1,20}$' OR p_item IS NULL
    OR NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = p_matter AND role IN ('owner', 'editor')) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  PERFORM core.note_change(p_matter, 'decision.made', jsonb_strip_nulls(jsonb_build_object('on', p_on, 'item', p_item, 'how', p_how, 'of', p_in)));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.log_decision(uuid, text, uuid, text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.log_decision(uuid, text, uuid, text, uuid) TO app_agents;

-- +goose StatementBegin
CREATE FUNCTION core.log_use(p_matter uuid, p_action text, p_item uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE d jsonb := CASE WHEN p_item IS NULL THEN '{}' ELSE jsonb_build_object('item', p_item) END;
BEGIN
  IF p_action = 'activity.opened' AND p_matter IS NULL THEN PERFORM core.must_be_admin();
  ELSIF p_action NOT IN ('matter.opened', 'question.asked', 'source.opened', 'files.searched', 'activity.opened', 'model_call.opened')
    OR NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = p_matter) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  IF p_action LIKE '%.opened' AND EXISTS (SELECT 1 FROM core.activity WHERE firm_id = core.my_firm() AND person_id = core.me() AND action = p_action
      AND at > now() - interval '1 hour' AND matter_id IS NOT DISTINCT FROM p_matter AND detail = d) THEN RETURN; END IF;
  PERFORM core.note_change(p_matter, p_action, d);
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.log_use(uuid, text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.log_use(uuid, text, uuid) TO app_core, app_research;

-- +goose StatementBegin
CREATE FUNCTION core.record_usage(p_report uuid, p_used jsonb)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  INSERT INTO core.usage_reports (id) VALUES (p_report) ON CONFLICT DO NOTHING;
  IF NOT FOUND THEN RETURN; END IF;
  DELETE FROM core.usage_reports WHERE at < now() - interval '7 days';
  INSERT INTO core.usage (day, firm_id, matter_id, person_id, job, model, calls, input_tokens, output_tokens, cached_tokens)
    SELECT (to_timestamp(u.at) AT TIME ZONE 'Asia/Kolkata')::date, u.firm, u.matter, u.person, u.job, u.model, sum(u.calls), sum(u.input), sum(u.output), sum(u.cached)
    FROM jsonb_to_recordset(p_used) u(at bigint, firm uuid, matter uuid, person uuid, job text, model text, calls bigint, input bigint, output bigint, cached bigint)
    JOIN core.people p ON p.firm_id = u.firm AND p.id = u.person GROUP BY 1, 2, 3, 4, 5, 6 ORDER BY 2, 1, 3, 4, 5, 6
  ON CONFLICT (firm_id, day, matter_id, person_id, job, model) DO UPDATE SET calls = usage.calls + EXCLUDED.calls, input_tokens = usage.input_tokens + EXCLUDED.input_tokens,
    output_tokens = usage.output_tokens + EXCLUDED.output_tokens, cached_tokens = usage.cached_tokens + EXCLUDED.cached_tokens;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.record_usage(uuid, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.record_usage(uuid, jsonb) TO app_core;

DROP POLICY counts ON core.usage;
DROP POLICY reports ON core.usage_reports;
REVOKE ALL ON core.usage FROM core_usage;
REVOKE ALL ON core.usage_reports FROM core_usage;
DROP VIEW core.person_firms;
REVOKE USAGE ON SCHEMA core FROM core_usage;
DROP POLICY own_recent ON core.activity;
REVOKE SELECT ON core.activity FROM app_core;
DROP VIEW core.month_use;
