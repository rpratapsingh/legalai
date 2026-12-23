-- +goose Up
-- The usage screen checked walls once for every usage row of the month, and sent
-- every person and every matter: about 2 seconds and 14,264 lines in the load
-- test (infra/load/README.md). Now it adds up first, finds the admin's walls as
-- two hashed lists, and sends one page of 50 people and one of 50 matters, most
-- used first. Each list can be searched: people by name or email, matters by
-- their name or their client's. A "found" row says how many match and adds up
-- the ones not on this page, so the shares still make sense. Restricted matters
-- and deleted ones have a line of their own on the first page of the full list;
-- a search never finds a restricted matter by its name.
DROP FUNCTION core.read_usage(date);
-- +goose StatementBegin
CREATE FUNCTION core.read_usage(p_month date, p_people text DEFAULT '', p_people_page int DEFAULT 1, p_matters text DEFAULT '', p_matters_page int DEFAULT 1)
RETURNS TABLE (by text, name text, client text, restricted boolean, calls bigint, tokens bigint, more bigint)
-- Postgres compiles a query it guesses to be costly (JIT). For an earlier version
-- of this one that took 478 ms of 618 in the load test. Never here.
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core SET jit = off AS $$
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
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.read_usage(date,text,int,text,int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.read_usage(date,text,int,text,int) TO app_core;

-- +goose Down
DROP FUNCTION core.read_usage(date,text,int,text,int);
-- +goose StatementBegin
CREATE FUNCTION core.read_usage(p_month date) RETURNS TABLE (by text, name text, client text, restricted boolean, calls bigint, tokens bigint)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY WITH u AS (SELECT * FROM core.usage x WHERE x.firm_id = core.my_firm() AND x.day >= date_trunc('month', p_month)::date AND x.day < (date_trunc('month', p_month) + interval '1 month')::date)
  SELECT 'job', u.job, NULL, false, sum(u.calls)::bigint, sum(u.input_tokens + u.output_tokens)::bigint FROM u GROUP BY u.job
  UNION ALL SELECT 'person', coalesce(nullif(p.name, ''), p.email), NULL, false, sum(u.calls)::bigint, sum(u.input_tokens + u.output_tokens)::bigint FROM u JOIN core.people p ON p.firm_id = u.firm_id AND p.id = u.person_id GROUP BY p.id, 2
  UNION ALL SELECT 'matter', m.name, m.client, m.hidden, sum(u.calls)::bigint, sum(u.input_tokens + u.output_tokens)::bigint FROM u
    LEFT JOIN core.matters p ON p.firm_id = u.firm_id AND p.id = u.matter_id LEFT JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    CROSS JOIN LATERAL (SELECT core.walled(u.firm_id, core.me(), p.client_id, u.matter_id) AS hidden) h
    CROSS JOIN LATERAL (SELECT CASE WHEN h.hidden THEN NULL ELSE p.id END AS id, CASE WHEN h.hidden THEN NULL ELSE p.name END AS name, CASE WHEN h.hidden THEN NULL ELSE c.name END AS client, h.hidden) m
    GROUP BY m.id, m.name, m.client, m.hidden
  ORDER BY 1, 6 DESC, 2;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.read_usage(date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.read_usage(date) TO app_core;
