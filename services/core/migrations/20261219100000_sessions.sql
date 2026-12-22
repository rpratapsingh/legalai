-- +goose Up
-- Only a hash of the session ID is stored, so a copy of this table opens nothing.
CREATE TABLE core.sessions (
  token_hash bytea PRIMARY KEY, firm_id uuid NOT NULL, person_id uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), last_seen timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id) ON DELETE CASCADE);
ALTER TABLE core.sessions ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
CREATE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  WITH u AS (SELECT firm_id, id FROM core.people WHERE lower(email) = lower(p_email) AND active),
  s AS (INSERT INTO core.sessions (token_hash, firm_id, person_id) SELECT p_hash, firm_id, id FROM u RETURNING firm_id, person_id)
  INSERT INTO core.audit_events (firm_id, person_id, action) SELECT firm_id, person_id, 'session.started' FROM s;
  RETURN FOUND;
END $$;
-- +goose StatementEnd
-- A session ends after 1 hour idle, 12 hours in total, or when the person is deactivated.
-- +goose StatementBegin
CREATE FUNCTION core.use_session(p_hash bytea) RETURNS TABLE (firm uuid, person uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  SELECT s.firm_id, s.person_id INTO firm, person FROM core.sessions s
    JOIN core.people u ON u.firm_id = s.firm_id AND u.id = s.person_id AND u.active
    WHERE s.token_hash = p_hash AND s.last_seen > now() - interval '1 hour' AND s.created_at > now() - interval '12 hours';
  IF FOUND THEN
    UPDATE core.sessions SET last_seen = now() WHERE token_hash = p_hash AND last_seen < now() - interval '1 minute';
    RETURN NEXT;
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.end_session(p_hash bytea) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$ DELETE FROM core.sessions WHERE token_hash = p_hash $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.start_session(text,bytea), core.use_session(bytea), core.end_session(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.start_session(text,bytea), core.use_session(bytea), core.end_session(bytea) TO app_core;
-- +goose Down
DROP FUNCTION core.end_session, core.use_session, core.start_session;
DROP TABLE core.sessions;
