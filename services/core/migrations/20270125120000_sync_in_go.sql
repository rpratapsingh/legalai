-- +goose Up
-- Moving business steps into Go: user sync (SCIM) is now Go, in
-- services/core/internal/scim/steps.go, instead of the functions
-- core.sync_people, sync_groups, sync_save_person, sync_save_group, sync_members
-- and sync_delete_group.
--
-- core.sync_firm stays: it checks a firm's key before anyone is known, which is
-- signing in. It now also notes the key's hash for the transaction. Each request
-- then runs as core_sync, a role that logs in as no one and that core becomes
-- for one transaction (infra/local/postgres/01-roles.sql). Every rule for it asks
-- core.sync_key_ok, which looks the noted hash up among the firm's keys that are
-- not revoked. Core cannot read those hashes, so it cannot act as the directory
-- without being sent a real key.
--
-- What core_sync may do: read and save the firm's people other than our
-- reviewers, and only ever take away admin rights; read and save the groups the
-- directory keeps, and who is in them; sign a person out; see the firm's
-- logins and whether an open wall uses a group. The directory's groups are
-- changed by nothing else (core.keep_synced now asks for the key, not a setting
-- any session can make).

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.sync_firm(p_key bytea) RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE k core.sync_keys;
BEGIN
  SELECT * INTO k FROM core.sync_keys WHERE hash = p_key AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'unknown key' USING ERRCODE = '28000'; END IF;
  IF k.last_used IS NULL OR k.last_used < now() - interval '1 minute' THEN UPDATE core.sync_keys SET last_used = now() WHERE id = k.id; END IF;
  PERFORM set_config('app.firm_id', k.firm_id::text, true), set_config('app.person_id', k.created_by::text, true), set_config('app.sync_key', encode(p_key, 'hex'), true);
  RETURN k.firm_id;
END $$;
-- +goose StatementEnd

-- Whether this transaction was sent a real key of the firm it acts for. It reads
-- the keys past the row rules, and says only yes or no.
-- +goose StatementBegin
CREATE FUNCTION core.sync_key_ok() RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.sync_keys WHERE hash = decode(coalesce(current_setting('app.sync_key', true), ''), 'hex')
    AND firm_id = core.my_firm() AND revoked_at IS NULL) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_key_ok() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_key_ok() TO app_core, core_sync;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.keep_synced() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced)
     AND NOT (current_user = 'core_sync' AND core.sync_key_ok()) THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $$;
-- +goose StatementEnd

-- User sync only ever takes admin rights away.
-- +goose StatementBegin
CREATE FUNCTION core.keep_sync_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
BEGIN
  IF current_user = 'core_sync' AND NEW.is_admin AND NOT OLD.is_admin THEN RAISE EXCEPTION 'user sync does not make admins' USING ERRCODE = '42501'; END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_sync_rules BEFORE UPDATE ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_sync_rules();

GRANT USAGE ON SCHEMA core TO core_sync;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.only_ids(jsonb) TO core_sync;
GRANT SELECT (id, firm_id, email, name, active, external_id, is_admin, is_reviewer),
  INSERT (id, firm_id, email, name, active, external_id, synced),
  UPDATE (email, name, active, is_admin, external_id, synced) ON core.people TO core_sync;
CREATE POLICY sync_read ON core.people FOR SELECT TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok() AND NOT is_reviewer);
CREATE POLICY sync_add ON core.people FOR INSERT TO core_sync WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok() AND synced);
CREATE POLICY sync_change ON core.people FOR UPDATE TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok() AND NOT is_reviewer) WITH CHECK (synced);

GRANT SELECT (id, firm_id, name, external_id, synced), INSERT (id, firm_id, name, external_id, synced), UPDATE (name, external_id), DELETE ON core.groups TO core_sync;
CREATE POLICY sync_groups ON core.groups TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok() AND synced) WITH CHECK (firm_id = (SELECT core.my_firm()) AND synced);

GRANT SELECT, INSERT, DELETE ON core.group_members TO core_sync;
CREATE POLICY sync_members ON core.group_members TO core_sync
  USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok() AND EXISTS (SELECT 1 FROM core.groups g WHERE g.firm_id = group_members.firm_id AND g.id = group_members.group_id AND g.synced))
  WITH CHECK (firm_id = (SELECT core.my_firm())
    AND EXISTS (SELECT 1 FROM core.groups g WHERE g.firm_id = group_members.firm_id AND g.id = group_members.group_id AND g.synced)
    AND EXISTS (SELECT 1 FROM core.people p WHERE p.firm_id = group_members.firm_id AND p.id = group_members.person_id AND NOT p.is_reviewer));

GRANT SELECT (firm_id, person_id), DELETE ON core.sessions TO core_sync;
CREATE POLICY sync_sign_out ON core.sessions TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok());
GRANT SELECT ON core.firm_logins TO core_sync;
CREATE POLICY sync_logins ON core.firm_logins FOR SELECT TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok());
GRANT SELECT (firm_id, group_id, lifted_at) ON core.ethical_walls TO core_sync;
CREATE POLICY sync_walls ON core.ethical_walls FOR SELECT TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok());
GRANT INSERT (firm_id, person_id, matter_id, action, detail) ON core.activity TO core_sync;

-- Other rules on these tables are for everyone, such as the firm's colleagues
-- reading each other. For core_sync each one must also have the key: a
-- restrictive rule is added to every other.
CREATE POLICY sync_key ON core.people AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.groups AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.group_members AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.sessions AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.firm_logins AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.ethical_walls AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
CREATE POLICY sync_key ON core.activity AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

DROP FUNCTION core.sync_people(bytea, uuid, text, text, integer, integer), core.sync_groups(bytea, uuid, text, text, integer, integer),
  core.sync_save_person(bytea, uuid, text, text, text, boolean), core.sync_save_group(bytea, uuid, text, text),
  core.sync_members(bytea, uuid, uuid[], text), core.sync_delete_group(bytea, uuid);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.sync_delete_group(p_key bytea, p_group uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  PERFORM 1 FROM core.groups WHERE firm_id = f AND id = p_group AND synced FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  IF EXISTS (SELECT 1 FROM core.ethical_walls WHERE firm_id = f AND group_id = p_group AND lifted_at IS NULL) THEN RAISE EXCEPTION 'a wall uses it' USING ERRCODE = '55006'; END IF;
  UPDATE core.ethical_walls SET group_id = NULL, old_group = p_group WHERE firm_id = f AND group_id = p_group;
  DELETE FROM core.group_members WHERE firm_id = f AND group_id = p_group;
  DELETE FROM core.groups WHERE firm_id = f AND id = p_group;
  PERFORM core.note_change(NULL, 'sync.group_deleted', jsonb_build_object('group', p_group));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_delete_group(bytea, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_delete_group(bytea, uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.sync_groups(p_key bytea, p_id uuid, p_name text, p_external text, p_skip integer, p_limit integer)
 RETURNS TABLE(id uuid, external_id text, name text, members uuid[], total bigint)
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  RETURN QUERY SELECT g.id, coalesce(g.external_id, ''), g.name, ARRAY(SELECT m.person_id FROM core.group_members m WHERE m.firm_id = f AND m.group_id = g.id ORDER BY m.person_id), count(*) OVER ()
    FROM core.groups g WHERE g.firm_id = f AND g.synced AND (p_id IS NULL OR g.id = p_id) AND (p_name IS NULL OR lower(g.name) = lower(p_name)) AND (p_external IS NULL OR g.external_id = p_external) ORDER BY lower(g.name), g.id OFFSET p_skip LIMIT p_limit;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_groups(bytea, uuid, text, text, integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_groups(bytea, uuid, text, text, integer, integer) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.sync_members(p_key bytea, p_group uuid, p_people uuid[], p_how text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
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
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_members(bytea, uuid, uuid[], text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_members(bytea, uuid, uuid[], text) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.sync_people(p_key bytea, p_id uuid, p_email text, p_external text, p_skip integer, p_limit integer)
 RETURNS TABLE(id uuid, external_id text, email text, name text, active boolean, total bigint)
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE f uuid := core.sync_firm(p_key);
BEGIN
  RETURN QUERY SELECT u.id, coalesce(u.external_id, ''), u.email, u.name, u.active, count(*) OVER () FROM core.people u WHERE u.firm_id = f AND NOT u.is_reviewer
    AND (p_id IS NULL OR u.id = p_id) AND (p_email IS NULL OR lower(u.email) = lower(p_email)) AND (p_external IS NULL OR u.external_id = p_external) ORDER BY u.email, u.id OFFSET p_skip LIMIT p_limit;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_people(bytea, uuid, text, text, integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_people(bytea, uuid, text, text, integer, integer) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.sync_save_group(p_key bytea, p_id uuid, p_external text, p_name text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE f uuid := core.sync_firm(p_key); new_id uuid := coalesce(p_id, gen_random_uuid());
BEGIN
  IF p_id IS NULL THEN INSERT INTO core.groups (id, firm_id, name, external_id, synced) VALUES (new_id, f, p_name, nullif(p_external, ''), true);
  ELSE
    UPDATE core.groups SET name = p_name, external_id = nullif(p_external, '') WHERE firm_id = f AND id = p_id AND synced;
    IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  END IF;
  PERFORM core.note_change(NULL, 'sync.group', jsonb_build_object('group', new_id));
  RETURN new_id;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_save_group(bytea, uuid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_save_group(bytea, uuid, text, text) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.sync_save_person(p_key bytea, p_id uuid, p_external text, p_email text, p_name text, p_active boolean)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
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
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sync_save_person(bytea, uuid, text, text, text, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.sync_save_person(bytea, uuid, text, text, text, boolean) TO app_core;

DROP POLICY sync_key ON core.people;
DROP POLICY sync_key ON core.groups;
DROP POLICY sync_key ON core.group_members;
DROP POLICY sync_key ON core.sessions;
DROP POLICY sync_key ON core.firm_logins;
DROP POLICY sync_key ON core.ethical_walls;
DROP POLICY sync_key ON core.activity;
REVOKE INSERT ON core.activity FROM core_sync;
DROP POLICY sync_walls ON core.ethical_walls;
REVOKE ALL ON core.ethical_walls FROM core_sync;
DROP POLICY sync_logins ON core.firm_logins;
REVOKE ALL ON core.firm_logins FROM core_sync;
DROP POLICY sync_sign_out ON core.sessions;
REVOKE ALL ON core.sessions FROM core_sync;
DROP POLICY sync_members ON core.group_members;
REVOKE ALL ON core.group_members FROM core_sync;
DROP POLICY sync_groups ON core.groups;
REVOKE ALL ON core.groups FROM core_sync;
DROP POLICY sync_change ON core.people;
DROP POLICY sync_add ON core.people;
DROP POLICY sync_read ON core.people;
REVOKE ALL ON core.people FROM core_sync;
REVOKE EXECUTE ON FUNCTION core.my_firm(), core.me(), core.only_ids(jsonb) FROM core_sync;
REVOKE USAGE ON SCHEMA core FROM core_sync;
DROP TRIGGER keep_sync_rules ON core.people;
DROP FUNCTION core.keep_sync_rules();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.keep_synced() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced)
     AND (coalesce(current_setting('app.sync', true), '') <> 'on' OR current_user = 'app_core') THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $$;
-- +goose StatementEnd
DROP FUNCTION core.sync_key_ok();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.sync_firm(p_key bytea)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE k core.sync_keys;
BEGIN
  SELECT * INTO k FROM core.sync_keys WHERE hash = p_key AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'unknown key' USING ERRCODE = '28000'; END IF;
  IF k.last_used IS NULL OR k.last_used < now() - interval '1 minute' THEN UPDATE core.sync_keys SET last_used = now() WHERE id = k.id; END IF;
  PERFORM set_config('app.firm_id', k.firm_id::text, true), set_config('app.person_id', k.created_by::text, true), set_config('app.sync', 'on', true);
  RETURN k.firm_id;
END $function$;
-- +goose StatementEnd
