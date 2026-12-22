-- +goose Up
-- The activity log holds who did what and when, with IDs and short fixed words.
-- The database itself refuses anything that could be words from a matter, so this
-- does not depend on every caller being careful.
-- +goose StatementBegin
CREATE FUNCTION core.only_ids(p jsonb) RETURNS boolean LANGUAGE sql IMMUTABLE SET search_path = pg_catalog AS $$
  SELECT NOT EXISTS (SELECT 1 FROM jsonb_path_query(p, 'strict $.**') v WHERE jsonb_typeof(v) = 'string' AND (v #>> '{}') !~ '^[a-z0-9_-]{0,40}$') $$;
-- +goose StatementEnd
ALTER TABLE core.audit_events ADD CONSTRAINT only_ids CHECK (core.only_ids(detail));
CREATE INDEX ON core.audit_events (firm_id, id DESC);
CREATE INDEX ON core.audit_events (firm_id, matter_id, id DESC);
CREATE INDEX ON core.audit_events (firm_id, person_id, action, at DESC);
-- Nobody changes an entry, whoever they are. The time is always the real one.
-- +goose StatementBegin
CREATE FUNCTION core.keep_log() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN RAISE EXCEPTION 'the activity log cannot be changed' USING ERRCODE = '42501'; END $$;
-- +goose StatementEnd
CREATE TRIGGER never_changed BEFORE UPDATE OR DELETE ON core.audit_events FOR EACH ROW EXECUTE FUNCTION core.keep_log();
REVOKE INSERT ON core.audit_events FROM app_core;
GRANT INSERT (firm_id, person_id, matter_id, action, detail) ON core.audit_events TO app_core;

-- What people look at and ask. Looking at the same thing again within the hour is
-- one entry, so reloading a page does not fill the log.
-- +goose StatementBegin
CREATE FUNCTION core.log_use(p_matter uuid, p_action text, p_item uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d jsonb := CASE WHEN p_item IS NULL THEN '{}' ELSE jsonb_build_object('item', p_item) END;
BEGIN
  IF p_action = 'log.opened' AND p_matter IS NULL THEN PERFORM core.must_be_admin();
  ELSIF p_action NOT IN ('matter.opened', 'question.asked', 'source.opened', 'files.searched', 'log.opened')
    OR NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = p_matter) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  IF p_action LIKE '%.opened' AND EXISTS (SELECT 1 FROM core.audit_events WHERE firm_id = core.my_firm() AND person_id = core.me() AND action = p_action
      AND at > now() - interval '1 hour' AND matter_id IS NOT DISTINCT FROM p_matter AND detail = d) THEN RETURN; END IF;
  PERFORM core.note_change(p_matter, p_action, d);
END $$;
-- +goose StatementEnd
-- Signing in is refused for someone who was deactivated, and the firm can see it.
-- A wrong password is known only to the firm's own login.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u core.people;
BEGIN
  SELECT * INTO u FROM core.people WHERE lower(email) = lower(p_email);
  IF NOT FOUND THEN RETURN false; END IF;
  INSERT INTO core.audit_events (firm_id, person_id, action) VALUES (u.firm_id, u.id, CASE WHEN u.active THEN 'session.started' ELSE 'session.refused' END);
  IF u.active THEN INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES (p_hash, u.firm_id, u.id); END IF;
  RETURN u.active;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.end_session(p_hash bytea) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  WITH s AS (DELETE FROM core.sessions WHERE token_hash = p_hash RETURNING firm_id, person_id)
  INSERT INTO core.audit_events (firm_id, person_id, action) SELECT firm_id, person_id, 'session.ended' FROM s $$;
-- +goose StatementEnd
-- An admin reads the whole firm's log, an owner that of one matter.
--   A matter that a wall hides from the admin is "restricted": no name, no details.
--   A wall that concerns the admin is left out altogether.
--   An owner sees no walls, because only admins know about those.
-- +goose StatementBegin
CREATE FUNCTION core.read_log(p_owner boolean, p_matter uuid, p_person uuid, p_kinds text[], p_from timestamptz, p_to timestamptz, p_before bigint, p_limit int)
RETURNS TABLE (id bigint, at timestamptz, who text, action text, matter text, client text, restricted boolean, about text, detail jsonb)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
#variable_conflict use_column
BEGIN
  IF NOT p_owner THEN PERFORM core.must_be_admin();
  ELSIF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  RETURN QUERY
  SELECT e.id, e.at, coalesce(nullif(w.name, ''), w.email), e.action,
    CASE WHEN h.hidden THEN NULL ELSE p.name END, CASE WHEN h.hidden THEN NULL ELSE c.name END, h.hidden,
    CASE WHEN h.hidden THEN NULL ELSE coalesce(nullif(u.name, ''), u.email, g.name) END,
    CASE WHEN h.hidden THEN '{}' ELSE e.detail || jsonb_build_object('gone', e.matter_id IS NOT NULL AND p.id IS NULL) END
  FROM core.audit_events e
  LEFT JOIN core.people w ON w.firm_id = e.firm_id AND w.id = e.person_id
  LEFT JOIN core.matters p ON p.firm_id = e.firm_id AND p.id = e.matter_id
  LEFT JOIN core.clients c ON c.firm_id = e.firm_id AND c.id = coalesce(p.client_id, (e.detail->>'client')::uuid)
  LEFT JOIN core.people u ON u.firm_id = e.firm_id AND u.id = (e.detail->>'person')::uuid
  LEFT JOIN core.groups g ON g.firm_id = e.firm_id AND g.id = (e.detail->>'group')::uuid
  CROSS JOIN LATERAL (SELECT NOT p_owner AND core.walled(e.firm_id, core.me(), c.id, e.matter_id) AS hidden) h
  WHERE e.firm_id = core.my_firm() AND (p_before IS NULL OR e.id < p_before)
    AND (p_person IS NULL OR e.person_id = p_person) AND (p_kinds IS NULL OR split_part(e.action, '.', 1) = ANY (p_kinds) OR e.action = ANY (p_kinds))
    AND (p_from IS NULL OR e.at >= p_from) AND (p_to IS NULL OR e.at < p_to)
    AND (p_matter IS NULL OR e.matter_id = p_matter AND NOT h.hidden)
    AND NOT (e.action LIKE 'wall.%' AND (p_owner OR core.against_me((e.detail->>'person')::uuid, (e.detail->>'group')::uuid)))
  ORDER BY e.id DESC LIMIT least(p_limit, 20001);
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.only_ids(jsonb), core.keep_log(), core.log_use(uuid,text,uuid), core.read_log(boolean,uuid,uuid,text[],timestamptz,timestamptz,bigint,int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.only_ids(jsonb) TO app_core;
GRANT EXECUTE ON FUNCTION core.log_use(uuid,text,uuid) TO app_core, app_research;
GRANT EXECUTE ON FUNCTION core.read_log(boolean,uuid,uuid,text[],timestamptz,timestamptz,bigint,int) TO app_core;
-- +goose Down
DROP FUNCTION core.read_log(boolean,uuid,uuid,text[],timestamptz,timestamptz,bigint,int), core.log_use(uuid,text,uuid);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  WITH u AS (SELECT firm_id, id FROM core.people WHERE lower(email) = lower(p_email) AND active),
  s AS (INSERT INTO core.sessions (token_hash, firm_id, person_id) SELECT p_hash, firm_id, id FROM u RETURNING firm_id, person_id)
  INSERT INTO core.audit_events (firm_id, person_id, action) SELECT firm_id, person_id, 'session.started' FROM s;
  RETURN FOUND;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.end_session(p_hash bytea) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$ DELETE FROM core.sessions WHERE token_hash = p_hash $$;
-- +goose StatementEnd
DROP TRIGGER never_changed ON core.audit_events;
DROP FUNCTION core.keep_log();
ALTER TABLE core.audit_events DROP CONSTRAINT only_ids;
DROP FUNCTION core.only_ids(jsonb);
DROP INDEX core.audit_events_firm_id_id_idx, core.audit_events_firm_id_matter_id_id_idx, core.audit_events_firm_id_person_id_action_at_idx;
REVOKE INSERT (firm_id, person_id, matter_id, action, detail) ON core.audit_events FROM app_core;
GRANT INSERT ON core.audit_events TO app_core;
