-- +goose Up
-- Which login proves an address. Our own staff write this, never a firm's admin:
-- whoever could claim a domain could open the accounts behind it.
CREATE TABLE IF NOT EXISTS core.firm_logins (
  domain text PRIMARY KEY CHECK (domain = lower(domain) AND domain ~ '^[a-z0-9.-]+\.[a-z]+$'), firm_id uuid NOT NULL REFERENCES core.firms, provider text NOT NULL CHECK (provider <> ''));
CREATE INDEX IF NOT EXISTS firm_logins_firm ON core.firm_logins (firm_id);
ALTER TABLE core.firm_logins ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS own_firm ON core.firm_logins;
CREATE POLICY own_firm ON core.firm_logins FOR SELECT USING (firm_id = (SELECT core.my_firm()));
GRANT SELECT ON core.firm_logins TO app_core;
-- A firm without a line here uses the main login and no other.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT CASE WHEN EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm)
    THEN EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm AND domain = split_part(lower(p_email), '@', 2) AND provider = p_provider)
    ELSE p_provider = 'main' END $$;
-- +goose StatementEnd
-- Where the sign-in page sends someone. An unknown domain gets the main login,
-- so the answer does not say which firms are customers.
-- +goose StatementBegin
CREATE FUNCTION core.login_for(p_domain text) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT coalesce((SELECT provider FROM core.firm_logins WHERE domain = lower(p_domain)), 'main') $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) RETURNS boolean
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
-- Copies of the older version, which know one login only, go on during a release.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$ SELECT core.start_session(p_email, p_hash, 'main') $$;
-- +goose StatementEnd

-- User sync: a firm's own directory adds and removes people and groups. Its key is
-- kept only as a hash.
ALTER TABLE core.people ADD COLUMN external_id text, ADD COLUMN synced boolean NOT NULL DEFAULT false;
ALTER TABLE core.groups ADD COLUMN external_id text, ADD COLUMN synced boolean NOT NULL DEFAULT false;
CREATE TABLE core.sync_keys (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL REFERENCES core.firms, hash bytea NOT NULL UNIQUE, created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), last_used timestamptz, revoked_at timestamptz,
  FOREIGN KEY (firm_id, created_by) REFERENCES core.people (firm_id, id));
ALTER TABLE core.sync_keys ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
CREATE FUNCTION core.add_sync_key(p_id uuid, p_hash bytea) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  INSERT INTO core.sync_keys (id, firm_id, hash, created_by) VALUES (p_id, core.my_firm(), p_hash, core.me());
  PERFORM core.note_change(NULL, 'sync.key_added', jsonb_build_object('key', p_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.revoke_sync_key(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.sync_keys SET revoked_at = now() WHERE firm_id = core.my_firm() AND id = p_id AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'sync.key_revoked', jsonb_build_object('key', p_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.list_sync_keys() RETURNS TABLE (id uuid, created_by text, created_at timestamptz, last_used timestamptz)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT k.id, coalesce(nullif(u.name, ''), u.email), k.created_at, k.last_used FROM core.sync_keys k JOIN core.people u ON u.firm_id = k.firm_id AND u.id = k.created_by
    WHERE k.firm_id = core.my_firm() AND k.revoked_at IS NULL ORDER BY k.created_at DESC;
END $$;
-- +goose StatementEnd
-- Every sync function starts here. The key names the firm, and nothing a directory
-- sends can name another. What it does is logged under the admin who made the key.
-- +goose StatementBegin
CREATE FUNCTION core.sync_firm(p_key bytea) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE k core.sync_keys;
BEGIN
  SELECT * INTO k FROM core.sync_keys WHERE hash = p_key AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'unknown key' USING ERRCODE = '28000'; END IF;
  IF k.last_used IS NULL OR k.last_used < now() - interval '1 minute' THEN UPDATE core.sync_keys SET last_used = now() WHERE id = k.id; END IF;
  PERFORM set_config('app.firm_id', k.firm_id::text, true), set_config('app.person_id', k.created_by::text, true), set_config('app.sync', 'on', true);
  RETURN k.firm_id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.sync_people(p_key bytea, p_id uuid, p_email text, p_external text, p_skip int, p_limit int)
RETURNS TABLE (id uuid, external_id text, email text, name text, active boolean, total bigint)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  RETURN QUERY SELECT u.id, coalesce(u.external_id, ''), u.email, u.name, u.active, count(*) OVER () FROM core.people u WHERE u.firm_id = f AND NOT u.is_reviewer
    AND (p_id IS NULL OR u.id = p_id) AND (p_email IS NULL OR lower(u.email) = lower(p_email)) AND (p_external IS NULL OR u.external_id = p_external) ORDER BY u.email, u.id OFFSET p_skip LIMIT p_limit;
END $$;
-- +goose StatementEnd
-- A directory never makes an admin. It may remove the last one, because someone who
-- left must lose access whatever else is true; our staff can then name another.
-- +goose StatementBegin
CREATE FUNCTION core.sync_save_person(p_key bytea, p_id uuid, p_external text, p_email text, p_name text, p_active boolean) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key); old core.people; new_id uuid := p_id;
BEGIN
  IF EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = f) AND NOT EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = f AND domain = split_part(lower(p_email), '@', 2)) THEN
    RAISE EXCEPTION 'not an address of this firm' USING ERRCODE = '23514'; END IF;
  IF EXISTS (SELECT 1 FROM core.people WHERE lower(email) = lower(p_email) AND id IS DISTINCT FROM p_id) THEN RAISE EXCEPTION 'address taken' USING ERRCODE = '23505'; END IF;
  IF p_id IS NULL THEN
    new_id := gen_random_uuid();
    INSERT INTO core.people (id, firm_id, email, name, active, external_id, synced) VALUES (new_id, f, lower(p_email), p_name, p_active, nullif(p_external, ''), true);
  ELSE
    SELECT * INTO old FROM core.people WHERE firm_id = f AND id = p_id AND NOT is_reviewer FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
    UPDATE core.people SET email = lower(p_email), name = p_name, active = p_active, is_admin = is_admin AND p_active, external_id = nullif(p_external, ''), synced = true WHERE firm_id = f AND id = p_id;
    IF NOT p_active OR lower(old.email) <> lower(p_email) THEN DELETE FROM core.sessions WHERE firm_id = f AND person_id = p_id; END IF;
    IF (old.email, old.name, old.active) IS NOT DISTINCT FROM (lower(p_email), p_name, p_active) THEN RETURN new_id; END IF; -- nothing worth an entry
  END IF;
  PERFORM core.note_change(NULL, 'sync.person', jsonb_build_object('person', new_id, 'active', p_active));
  RETURN new_id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.sync_groups(p_key bytea, p_id uuid, p_name text, p_external text, p_skip int, p_limit int)
RETURNS TABLE (id uuid, external_id text, name text, members uuid[], total bigint)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  RETURN QUERY SELECT g.id, coalesce(g.external_id, ''), g.name, ARRAY(SELECT m.person_id FROM core.group_members m WHERE m.firm_id = f AND m.group_id = g.id ORDER BY m.person_id), count(*) OVER ()
    FROM core.groups g WHERE g.firm_id = f AND g.synced AND (p_id IS NULL OR g.id = p_id) AND (p_name IS NULL OR lower(g.name) = lower(p_name)) AND (p_external IS NULL OR g.external_id = p_external) ORDER BY lower(g.name), g.id OFFSET p_skip LIMIT p_limit;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.sync_save_group(p_key bytea, p_id uuid, p_external text, p_name text) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key); new_id uuid := coalesce(p_id, gen_random_uuid());
BEGIN
  IF p_id IS NULL THEN INSERT INTO core.groups (id, firm_id, name, external_id, synced) VALUES (new_id, f, p_name, nullif(p_external, ''), true);
  ELSE
    UPDATE core.groups SET name = p_name, external_id = nullif(p_external, '') WHERE firm_id = f AND id = p_id AND synced;
    IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  END IF;
  PERFORM core.note_change(NULL, 'sync.group', jsonb_build_object('group', new_id));
  RETURN new_id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.sync_members(p_key bytea, p_group uuid, p_people uuid[], p_how text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key); added int := 0; removed int := 0;
BEGIN
  PERFORM 1 FROM core.groups WHERE firm_id = f AND id = p_group AND synced FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  IF p_how <> 'remove' AND EXISTS (SELECT 1 FROM unnest(p_people) x WHERE NOT EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = f AND u.id = x AND NOT u.is_reviewer)) THEN RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
  IF p_how = 'remove' THEN DELETE FROM core.group_members WHERE firm_id = f AND group_id = p_group AND person_id = ANY (p_people); GET DIAGNOSTICS removed = ROW_COUNT;
  ELSE
    IF p_how = 'replace' THEN DELETE FROM core.group_members WHERE firm_id = f AND group_id = p_group AND person_id <> ALL (p_people); GET DIAGNOSTICS removed = ROW_COUNT; END IF;
    INSERT INTO core.group_members SELECT f, p_group, x FROM (SELECT DISTINCT unnest(p_people) x ORDER BY 1) y ON CONFLICT DO NOTHING; GET DIAGNOSTICS added = ROW_COUNT;
  END IF;
  IF added + removed > 0 THEN PERFORM core.note_change(NULL, 'sync.members', jsonb_build_object('group', p_group, 'added', added, 'removed', removed)); END IF;
END $$;
-- +goose StatementEnd
-- A group that a wall uses stays, or deleting it in a directory would lift the wall.
-- +goose StatementBegin
CREATE FUNCTION core.sync_delete_group(p_key bytea, p_group uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  PERFORM 1 FROM core.groups WHERE firm_id = f AND id = p_group AND synced FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  IF EXISTS (SELECT 1 FROM core.ethical_walls WHERE firm_id = f AND group_id = p_group AND lifted_at IS NULL) THEN RAISE EXCEPTION 'a wall uses it' USING ERRCODE = '55006'; END IF;
  UPDATE core.ethical_walls SET group_id = NULL, old_group = p_group WHERE firm_id = f AND group_id = p_group;
  DELETE FROM core.group_members WHERE firm_id = f AND group_id = p_group;
  DELETE FROM core.groups WHERE firm_id = f AND id = p_group;
  PERFORM core.note_change(NULL, 'sync.group_deleted', jsonb_build_object('group', p_group));
END $$;
-- +goose StatementEnd
-- What the directory keeps, only the directory changes. Otherwise the next sync
-- would undo an admin's change without a word.
-- +goose StatementBegin
CREATE FUNCTION core.keep_synced() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF coalesce(current_setting('app.sync', true), '') <> 'on' AND EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced) THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $$;
-- +goose StatementEnd
CREATE TRIGGER synced_only BEFORE UPDATE OR DELETE ON core.groups FOR EACH ROW EXECUTE FUNCTION core.keep_synced();
CREATE TRIGGER synced_only BEFORE INSERT OR UPDATE OR DELETE ON core.group_members FOR EACH ROW EXECUTE FUNCTION core.keep_synced();
REVOKE ALL ON FUNCTION core.login_fits(uuid,text,text), core.login_for(text), core.start_session(text,bytea,text), core.add_sync_key(uuid,bytea), core.revoke_sync_key(uuid), core.list_sync_keys(), core.sync_firm(bytea), core.sync_people(bytea,uuid,text,text,int,int),
  core.sync_save_person(bytea,uuid,text,text,text,boolean), core.sync_groups(bytea,uuid,text,text,int,int), core.sync_save_group(bytea,uuid,text,text), core.sync_members(bytea,uuid,uuid[],text), core.sync_delete_group(bytea,uuid), core.keep_synced() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.login_for(text), core.start_session(text,bytea,text), core.add_sync_key(uuid,bytea), core.revoke_sync_key(uuid), core.list_sync_keys(), core.sync_firm(bytea), core.sync_people(bytea,uuid,text,text,int,int),
  core.sync_save_person(bytea,uuid,text,text,text,boolean), core.sync_groups(bytea,uuid,text,text,int,int), core.sync_save_group(bytea,uuid,text,text), core.sync_members(bytea,uuid,uuid[],text), core.sync_delete_group(bytea,uuid) TO app_core;
-- +goose Down
DROP TRIGGER synced_only ON core.groups;
DROP TRIGGER synced_only ON core.group_members;
DROP FUNCTION core.keep_synced(), core.sync_delete_group(bytea,uuid), core.sync_members(bytea,uuid,uuid[],text), core.sync_save_group(bytea,uuid,text,text), core.sync_groups(bytea,uuid,text,text,int,int), core.sync_save_person(bytea,uuid,text,text,text,boolean),
  core.sync_people(bytea,uuid,text,text,int,int), core.sync_firm(bytea), core.list_sync_keys(), core.revoke_sync_key(uuid), core.add_sync_key(uuid,bytea);
DROP TABLE core.sync_keys;
ALTER TABLE core.groups DROP COLUMN external_id, DROP COLUMN synced;
ALTER TABLE core.people DROP COLUMN external_id, DROP COLUMN synced;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u core.people;
BEGIN
  SELECT * INTO u FROM core.people WHERE lower(email) = lower(p_email);
  -- The older version knows one login only, so a firm with its own stays out.
  IF NOT FOUND OR NOT core.login_fits(u.firm_id, u.email, 'main') THEN RETURN false; END IF;
  INSERT INTO core.audit_events (firm_id, person_id, action) VALUES (u.firm_id, u.id, CASE WHEN u.active THEN 'session.started' ELSE 'session.refused' END);
  IF u.active THEN INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES (p_hash, u.firm_id, u.id); END IF;
  RETURN u.active;
END $$;
-- +goose StatementEnd
DROP FUNCTION core.start_session(text,bytea,text), core.login_for(text);
-- firm_logins and login_fits stay, because dropping them would open those firms to the main login.
