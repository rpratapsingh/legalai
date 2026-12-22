-- +goose Up
-- The panel inside Word may not get cookies, so it holds a key of its own. The key
-- hangs on the session it was made from: it goes when that session ends, and when
-- the person is deactivated. Only a hash is stored.
CREATE TABLE core.addin_keys (
  key_hash bytea PRIMARY KEY, token_hash bytea NOT NULL REFERENCES core.sessions (token_hash) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX ON core.addin_keys (token_hash, created_at);
ALTER TABLE core.addin_keys ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
CREATE FUNCTION core.start_addin(p_session bytea, p_key bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid; p uuid;
BEGIN
  SELECT firm, person INTO f, p FROM core.session_identity(p_session) WHERE NOT reviewer;
  IF NOT FOUND THEN RETURN false; END IF;
  INSERT INTO core.addin_keys (key_hash, token_hash) VALUES (p_key, p_session);
  -- One for each open document is plenty; the oldest go.
  DELETE FROM core.addin_keys WHERE token_hash = p_session AND key_hash NOT IN
    (SELECT key_hash FROM core.addin_keys WHERE token_hash = p_session ORDER BY created_at DESC LIMIT 20);
  INSERT INTO core.audit_events (firm_id, person_id, action) VALUES (f, p, 'session.addin');
  RETURN true;
END $$;
-- +goose StatementEnd
-- Using the panel counts as using the session, so its limits stay the same.
-- +goose StatementBegin
CREATE FUNCTION core.addin_identity(p_key bytea) RETURNS TABLE (firm uuid, person uuid)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT s.firm, s.person FROM core.addin_keys k CROSS JOIN LATERAL core.session_identity(k.token_hash) s WHERE k.key_hash = p_key AND NOT s.reviewer $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.end_addin(p_key bytea) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$ DELETE FROM core.addin_keys WHERE key_hash = p_key $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.start_addin(bytea,bytea), core.addin_identity(bytea), core.end_addin(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.start_addin(bytea,bytea), core.addin_identity(bytea), core.end_addin(bytea) TO app_core;
-- +goose Down
DROP FUNCTION core.end_addin, core.addin_identity, core.start_addin;
DROP TABLE core.addin_keys;
