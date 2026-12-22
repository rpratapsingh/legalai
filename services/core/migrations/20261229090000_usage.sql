-- +goose Up
-- What the models were used for: numbers and IDs, one row per day, person, matter
-- and kind of work. A day and a month begin at midnight in India.
ALTER TABLE core.firms ADD COLUMN monthly_tokens bigint CHECK (monthly_tokens > 0);
CREATE TABLE core.usage (
  day date NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, matter_id uuid NOT NULL, person_id uuid NOT NULL, job text NOT NULL, model text NOT NULL,
  calls bigint NOT NULL, input_tokens bigint NOT NULL, output_tokens bigint NOT NULL, cached_tokens bigint NOT NULL,
  PRIMARY KEY (firm_id, day, matter_id, person_id, job, model));
CREATE TABLE core.usage_reports (id uuid PRIMARY KEY, at timestamptz NOT NULL DEFAULT now());
ALTER TABLE core.usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.usage_reports ENABLE ROW LEVEL SECURITY;
-- The same report counts once, however often it is sent.
-- +goose StatementBegin
CREATE FUNCTION core.record_usage(p_report uuid, p_used jsonb) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.tokens_this_month() RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT coalesce(sum(input_tokens + output_tokens), 0)::bigint FROM core.usage WHERE firm_id = core.my_firm() AND day >= date_trunc('month', now() AT TIME ZONE 'Asia/Kolkata')::date $$;
-- +goose StatementEnd
-- Asked when new work starts, and only then, so running work always finishes.
-- +goose StatementBegin
CREATE FUNCTION core.check_usage() RETURNS void
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF core.tokens_this_month() >= (SELECT monthly_tokens FROM core.firms WHERE id = core.my_firm()) THEN RAISE EXCEPTION 'the monthly limit is used up' USING ERRCODE = '53400'; END IF;
END $$;
-- +goose StatementEnd
-- For admins. Matters behind a wall against the admin are added up without a name.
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
-- +goose StatementBegin
CREATE FUNCTION core.set_usage_limit(p_tokens bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.firms SET monthly_tokens = p_tokens WHERE id = core.my_firm();
  PERFORM core.note_change(NULL, 'usage.limit', jsonb_build_object('tokens', p_tokens));
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.record_usage(uuid,jsonb), core.tokens_this_month(), core.check_usage(), core.read_usage(date), core.set_usage_limit(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.record_usage(uuid,jsonb), core.tokens_this_month(), core.check_usage(), core.read_usage(date), core.set_usage_limit(bigint) TO app_core;
GRANT EXECUTE ON FUNCTION core.check_usage() TO app_research;
-- +goose Down
DROP FUNCTION core.set_usage_limit(bigint), core.read_usage(date), core.check_usage(), core.tokens_this_month(), core.record_usage(uuid,jsonb);
DROP TABLE core.usage_reports, core.usage;
ALTER TABLE core.firms DROP COLUMN monthly_tokens;
