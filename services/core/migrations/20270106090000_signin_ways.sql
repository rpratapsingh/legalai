-- +goose Up
-- Three ways to sign in for firms without a login of their own: a password, and a
-- Microsoft or Google account. The last two count only with a proof that our staff
-- entered: the firm's own Microsoft tenant or Google Workspace. Anyone can make a
-- tenant and claim any address in it, so an address alone proves nothing.
CREATE TABLE core.firm_ways (
  firm_id uuid NOT NULL REFERENCES core.firms, way text NOT NULL CHECK (way IN ('microsoft','google')), proof text NOT NULL,
  PRIMARY KEY (firm_id, way, proof),
  CHECK (way <> 'microsoft' OR proof ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' AND proof <> '9188040d-6c67-4c5b-b112-36a304b66dad'), -- that one is every private Microsoft account
  CHECK (way <> 'google' OR proof = lower(proof) AND proof ~ '^[a-z0-9.-]+\.[a-z]+$'));
ALTER TABLE core.firm_ways ENABLE ROW LEVEL SECURITY;
CREATE POLICY own_firm ON core.firm_ways FOR SELECT USING (firm_id = (SELECT core.my_firm()));
GRANT SELECT ON core.firm_ways TO app_core;
ALTER TABLE core.firms ADD COLUMN password_login boolean NOT NULL DEFAULT true, ADD COLUMN password_code boolean NOT NULL DEFAULT false;
-- An address whose domain has a login of the firm's own uses that and nothing else,
-- whatever is set here. A domain listed with 'main' only limits which addresses count.
-- 'main' is a password alone. 'code' is a login that always asks for a code as well.
-- +goose StatementBegin
CREATE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text, p_proof text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT CASE
    WHEN d.own IS NULL AND EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm) THEN false
    WHEN d.own <> 'main' THEN p_provider = d.own
    WHEN p_provider IN ('microsoft','google') THEN EXISTS (SELECT 1 FROM core.firm_ways WHERE firm_id = p_firm AND way = p_provider AND proof = lower(p_proof))
    ELSE EXISTS (SELECT 1 FROM core.firms WHERE id = p_firm AND password_login AND p_provider = CASE WHEN password_code THEN 'code' ELSE 'main' END) END
  FROM (SELECT (SELECT provider FROM core.firm_logins WHERE firm_id = p_firm AND domain = split_part(lower(p_email), '@', 2)) AS own) d $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$ SELECT core.login_fits(p_firm, p_email, p_provider, '') $$;
-- +goose StatementEnd
-- Where an address goes. Everything unknown goes to the main login.
-- +goose StatementBegin
CREATE FUNCTION core.login_for_address(p_email text) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT coalesce((SELECT nullif(provider, 'main') FROM core.firm_logins WHERE domain = split_part(lower(p_email), '@', 2)),
    (SELECT 'code' FROM core.people u JOIN core.firms f ON f.id = u.firm_id WHERE lower(u.email) = lower(p_email) AND f.password_login AND f.password_code), 'main') $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text, p_proof text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u core.people; fits boolean;
BEGIN
  SELECT * INTO u FROM core.people WHERE lower(email) = lower(p_email);
  IF NOT FOUND THEN RETURN false; END IF;
  fits := core.login_fits(u.firm_id, u.email, p_provider, p_proof);
  INSERT INTO core.audit_events (firm_id, person_id, action) VALUES (u.firm_id, u.id, CASE WHEN NOT fits THEN 'session.wrong_login' WHEN u.active THEN 'session.started' ELSE 'session.refused' END);
  IF NOT fits OR NOT u.active THEN RETURN false; END IF;
  INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES (p_hash, u.firm_id, u.id);
  RETURN true;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$ SELECT core.start_session(p_email, p_hash, p_provider, '') $$;
-- +goose StatementEnd
-- What an admin sees and may change. Which ways there are stays with our staff.
-- +goose StatementBegin
CREATE FUNCTION core.password_rules() RETURNS TABLE (password boolean, code boolean)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT f.password_login AND NOT EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = f.id AND provider <> 'main'), f.password_code FROM core.firms f WHERE f.id = core.my_firm();
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_password_code(p_on boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT (SELECT password FROM core.password_rules()) THEN RAISE EXCEPTION 'the firm does not use passwords' USING ERRCODE = '23514'; END IF;
  UPDATE core.firms SET password_code = p_on WHERE id = core.my_firm() AND password_code <> p_on;
  IF FOUND THEN PERFORM core.note_change(NULL, 'person.password_code', jsonb_build_object('in', p_on)); END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.invite(p_person uuid) RETURNS TABLE (address text, code boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE r record;
BEGIN
  SELECT * INTO r FROM core.password_rules();
  SELECT u.email INTO address FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = p_person AND u.active AND NOT u.is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  IF NOT r.password THEN RAISE EXCEPTION 'the firm does not use passwords' USING ERRCODE = '23514'; END IF;
  code := r.code;
  PERFORM core.note_change(NULL, 'person.invited', jsonb_build_object('person', p_person));
  RETURN NEXT;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.login_fits(uuid,text,text,text), core.login_for_address(text), core.start_session(text,bytea,text,text), core.password_rules(), core.set_password_code(boolean), core.invite(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.login_for_address(text), core.start_session(text,bytea,text,text), core.password_rules(), core.set_password_code(boolean), core.invite(uuid) TO app_core;
-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u core.people; fits boolean;
BEGIN
  SELECT * INTO u FROM core.people WHERE lower(email) = lower(p_email);
  IF NOT FOUND THEN RETURN false; END IF;
  fits := core.login_fits(u.firm_id, u.email, p_provider);
  INSERT INTO core.audit_events (firm_id, person_id, action) VALUES (u.firm_id, u.id, CASE WHEN NOT fits THEN 'session.wrong_login' WHEN u.active THEN 'session.started' ELSE 'session.refused' END);
  IF NOT fits OR NOT u.active THEN RETURN false; END IF;
  INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES (p_hash, u.firm_id, u.id);
  RETURN true;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT CASE WHEN EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm)
    THEN EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm AND domain = split_part(lower(p_email), '@', 2) AND provider = p_provider)
    ELSE p_provider = 'main' END $$;
-- +goose StatementEnd
DROP FUNCTION core.invite(uuid), core.set_password_code(boolean), core.password_rules(), core.start_session(text,bytea,text,text), core.login_for_address(text), core.login_fits(uuid,text,text,text);
ALTER TABLE core.firms DROP COLUMN password_login, DROP COLUMN password_code;
DROP TABLE core.firm_ways;
