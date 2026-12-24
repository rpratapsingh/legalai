-- +goose Up
-- The first area of moving business steps out of the database (the plan in the
-- guide's code tab): the Usage screen and its monthly limit are now Go, in
-- services/core/internal/usage. What stays here is who may see what:
--  * core.am_admin() says whether the person asking is an active admin. It needs no
--    owner's rights: core may read its own firm's people.
--  * A firm's admins may read its usage rows and change its monthly limit, and
--    nothing else of the firm row.
--  * core.admin_matters names the matters of the firm for its admins, without any
--    content, and never names one behind a wall against that admin.
-- core.check_usage stays: research calls it too, so it is the doorway between them.
-- +goose StatementBegin
CREATE FUNCTION core.am_admin() RETURNS boolean LANGUAGE sql STABLE SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.am_admin() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.am_admin() TO app_core;

CREATE POLICY admins_read ON core.usage FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT SELECT ON core.usage TO app_core;

CREATE POLICY admins_change ON core.firms FOR UPDATE TO app_core
  USING (id = (SELECT core.my_firm()) AND (SELECT core.am_admin())) WITH CHECK (id = (SELECT core.my_firm()));
GRANT UPDATE (monthly_tokens) ON core.firms TO app_core;

-- Owned by the migrator, so it reads matters past the row rules; it shows rows
-- only to an admin of that firm, and the walls against them as two lists, found once.
CREATE VIEW core.admin_matters WITH (security_barrier) AS
  WITH mine AS (
    SELECT w.matter_id, w.client_id FROM core.ethical_walls w
    WHERE w.firm_id = core.my_firm() AND w.lifted_at IS NULL
      AND (w.person_id = core.me() OR w.group_id IN (SELECT g.group_id FROM core.group_members g WHERE g.firm_id = core.my_firm() AND g.person_id = core.me())))
  SELECT m.firm_id, m.id, m.client_id, h.hidden AS restricted,
    CASE WHEN h.hidden THEN NULL ELSE m.name END AS name, CASE WHEN h.hidden THEN NULL ELSE c.name END AS client
  FROM core.matters m JOIN core.clients c ON c.firm_id = m.firm_id AND c.id = m.client_id
  CROSS JOIN LATERAL (SELECT m.id IN (SELECT mine.matter_id FROM mine WHERE mine.matter_id IS NOT NULL)
    OR m.client_id IN (SELECT mine.client_id FROM mine WHERE mine.client_id IS NOT NULL)) h(hidden)
  WHERE m.firm_id = core.my_firm() AND core.am_admin();
GRANT SELECT ON core.admin_matters TO app_core;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.check_usage() RETURNS void LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF (SELECT coalesce(sum(input_tokens + output_tokens), 0) FROM core.usage WHERE firm_id = core.my_firm() AND day >= date_trunc('month', now() AT TIME ZONE 'Asia/Kolkata')::date)
     >= (SELECT monthly_tokens FROM core.firms WHERE id = core.my_firm()) THEN
    RAISE EXCEPTION 'the monthly limit is used up' USING ERRCODE = '53400';
  END IF;
END $$;
-- +goose StatementEnd

DROP FUNCTION core.read_usage(date, text, int, text, int);
DROP FUNCTION core.set_usage_limit(bigint);
DROP FUNCTION core.tokens_this_month();

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.tokens_this_month()
 RETURNS bigint
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  SELECT coalesce(sum(input_tokens + output_tokens), 0)::bigint FROM core.usage WHERE firm_id = core.my_firm() AND day >= date_trunc('month', now() AT TIME ZONE 'Asia/Kolkata')::date $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.tokens_this_month() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.tokens_this_month() TO app_core;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.check_usage()
 RETURNS void
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF core.tokens_this_month() >= (SELECT monthly_tokens FROM core.firms WHERE id = core.my_firm()) THEN RAISE EXCEPTION 'the monthly limit is used up' USING ERRCODE = '53400'; END IF;
END $function$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_usage_limit(p_tokens bigint)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.firms SET monthly_tokens = p_tokens WHERE id = core.my_firm();
  PERFORM core.note_change(NULL, 'usage.limit', jsonb_build_object('tokens', p_tokens));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_usage_limit(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_usage_limit(bigint) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.read_usage(p_month date, p_people text DEFAULT ''::text, p_people_page integer DEFAULT 1, p_matters text DEFAULT ''::text, p_matters_page integer DEFAULT 1)
 RETURNS TABLE(by text, name text, client text, restricted boolean, calls bigint, tokens bigint, more bigint)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
 SET jit TO 'off'
AS $function$
DECLARE
  -- A search is plain words: % and _ mean themselves.
  people_like text := '%' || replace(replace(replace(coalesce(p_people, ''), '\', '\\'), '%', '\%'), '_', '\_') || '%';
  matters_like text := '%' || replace(replace(replace(coalesce(p_matters, ''), '\', '\\'), '%', '\%'), '_', '\_') || '%';
  people_from int := (greatest(p_people_page, 1) - 1) * 50;
  matters_from int := (greatest(p_matters_page, 1) - 1) * 50;
  whole_list boolean := coalesce(p_matters, '') = '' AND greatest(p_matters_page, 1) = 1;
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY
  WITH u AS (
    SELECT x.job, x.person_id, x.matter_id, x.calls, x.input_tokens + x.output_tokens AS tokens FROM core.usage x
    WHERE x.firm_id = core.my_firm() AND x.day >= date_trunc('month', p_month)::date AND x.day < (date_trunc('month', p_month) + interval '1 month')::date),
  -- The walls between this admin and matters or clients, found once.
  mine AS (
    SELECT w.matter_id, w.client_id FROM core.ethical_walls w
    WHERE w.firm_id = core.my_firm() AND w.lifted_at IS NULL
      AND (w.person_id = core.me() OR w.group_id IN (SELECT g.group_id FROM core.group_members g WHERE g.firm_id = core.my_firm() AND g.person_id = core.me()))),
  people AS (
    SELECT coalesce(nullif(p.name, ''), p.email) AS name, sum(u.calls)::bigint AS calls, sum(u.tokens)::bigint AS tokens,
      row_number() OVER (ORDER BY sum(u.tokens) DESC, p.id) AS n
    FROM u JOIN core.people p ON p.firm_id = core.my_firm() AND p.id = u.person_id
    WHERE p.name ILIKE people_like OR p.email ILIKE people_like GROUP BY p.firm_id, p.id),
  per_matter AS (
    SELECT u.matter_id, sum(u.calls)::bigint AS calls, sum(u.tokens)::bigint AS tokens FROM u GROUP BY u.matter_id),
  matters AS (
    SELECT g.calls, g.tokens, p.name, c.name AS client, p.id IS NULL AS gone,
      (g.matter_id IN (SELECT mine.matter_id FROM mine WHERE mine.matter_id IS NOT NULL)
        OR p.client_id IN (SELECT mine.client_id FROM mine WHERE mine.client_id IS NOT NULL)) AS hidden
    FROM per_matter g LEFT JOIN core.matters p ON p.firm_id = core.my_firm() AND p.id = g.matter_id
    LEFT JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id),
  named AS (
    SELECT m.name, m.client, m.calls, m.tokens, row_number() OVER (ORDER BY m.tokens DESC, m.name, m.client) AS n
    FROM matters m WHERE NOT m.hidden AND NOT m.gone AND (m.name ILIKE matters_like OR m.client ILIKE matters_like))
  SELECT 'job', u.job, NULL::text, false, sum(u.calls)::bigint, sum(u.tokens)::bigint, 0::bigint FROM u GROUP BY u.job
  UNION ALL SELECT 'person', p.name, NULL, false, p.calls, p.tokens, 0 FROM people p WHERE p.n > people_from AND p.n <= people_from + 50
  UNION ALL SELECT 'person-found', NULL, NULL, false, coalesce(sum(p.calls) FILTER (WHERE p.n <= people_from OR p.n > people_from + 50), 0)::bigint,
    coalesce(sum(p.tokens) FILTER (WHERE p.n <= people_from OR p.n > people_from + 50), 0)::bigint, count(*) FROM people p
  UNION ALL SELECT 'matter', m.name, m.client, false, m.calls, m.tokens, 0 FROM named m WHERE m.n > matters_from AND m.n <= matters_from + 50
  UNION ALL SELECT 'matter-found', NULL, NULL, false, coalesce(sum(m.calls) FILTER (WHERE m.n <= matters_from OR m.n > matters_from + 50), 0)::bigint,
    coalesce(sum(m.tokens) FILTER (WHERE m.n <= matters_from OR m.n > matters_from + 50), 0)::bigint, count(*) FROM named m
  UNION ALL SELECT 'matter', NULL, NULL, true, sum(m.calls)::bigint, sum(m.tokens)::bigint, 0 FROM matters m WHERE whole_list AND m.hidden HAVING count(*) > 0
  UNION ALL SELECT 'matter', NULL, NULL, false, sum(m.calls)::bigint, sum(m.tokens)::bigint, 0 FROM matters m WHERE whole_list AND m.gone AND NOT m.hidden HAVING count(*) > 0
  ORDER BY 1, 6 DESC, 2;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.read_usage(date, text, int, text, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.read_usage(date, text, int, text, int) TO app_core;
DROP VIEW core.admin_matters;
REVOKE UPDATE (monthly_tokens) ON core.firms FROM app_core;
DROP POLICY admins_change ON core.firms;
REVOKE SELECT ON core.usage FROM app_core;
DROP POLICY admins_read ON core.usage;
DROP FUNCTION core.am_admin();
