-- +goose Up
-- Moving business steps into Go, fifth area: people, groups, groups on a matter,
-- password settings and user sync keys are now Go, in services/core/internal/people.
-- Only a firm's admins may change people, groups, password settings and sync
-- keys, and only a matter's owner the groups on it. The database also keeps:
--  * a firm always keeps an active admin (core.keep_an_admin);
--  * someone who is made inactive is signed out everywhere at once;
--  * a lifted wall remembers the group it named when that group is deleted;
--  * an admin never changes their own group memberships, and never one of our
--    reviewers;
--  * a group the firm's directory keeps is changed only by user sync. Until now
--    a session could set app.sync and change one; now only the user sync
--    functions, which run with their owner's rights, may.
-- A sync key's hash is never readable by core.

-- +goose StatementBegin
CREATE FUNCTION core.keep_an_admin() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
BEGIN
  IF current_user = 'app_core' AND NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = NEW.firm_id AND is_admin AND active) THEN
    RAISE EXCEPTION 'a firm needs an admin' USING ERRCODE = '23514'; END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_an_admin AFTER UPDATE OF is_admin, active ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_an_admin();

-- +goose StatementBegin
CREATE FUNCTION core.sign_out_inactive() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  DELETE FROM core.sessions WHERE firm_id = NEW.firm_id AND person_id = NEW.id;
  RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.sign_out_inactive() FROM PUBLIC;
CREATE TRIGGER sign_out AFTER UPDATE OF active ON core.people FOR EACH ROW WHEN (OLD.active AND NOT NEW.active) EXECUTE FUNCTION core.sign_out_inactive();

-- +goose StatementBegin
CREATE FUNCTION core.keep_lifted_walls() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  UPDATE core.ethical_walls SET group_id = NULL, old_group = OLD.id WHERE firm_id = OLD.firm_id AND group_id = OLD.id AND lifted_at IS NOT NULL;
  RETURN OLD;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.keep_lifted_walls() FROM PUBLIC;
CREATE TRIGGER keep_lifted_walls BEFORE DELETE ON core.groups FOR EACH ROW EXECUTE FUNCTION core.keep_lifted_walls();

-- +goose StatementBegin
-- It no longer runs with its owner's rights, so current_user is whoever made the
-- change: the owner inside the user sync functions, app_core anywhere else.
CREATE OR REPLACE FUNCTION core.keep_synced() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, core AS $$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced)
     AND (coalesce(current_setting('app.sync', true), '') <> 'on' OR current_user = 'app_core') THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $$;
-- +goose StatementEnd

GRANT INSERT (id, firm_id, email, name, is_admin), UPDATE (name, is_admin, active) ON core.people TO app_core;
CREATE POLICY admins_add ON core.people FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT INSERT (id, firm_id, name), UPDATE (name), DELETE ON core.groups TO app_core;
CREATE POLICY admins_add ON core.groups FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_change ON core.groups FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_remove ON core.groups FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT INSERT (firm_id, group_id, person_id), DELETE ON core.group_members TO app_core;
CREATE POLICY admins_add ON core.group_members FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin())
  AND person_id <> (SELECT core.me()) AND EXISTS (SELECT 1 FROM core.people p WHERE p.firm_id = group_members.firm_id AND p.id = group_members.person_id AND NOT p.is_reviewer));
CREATE POLICY admins_remove ON core.group_members FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND person_id <> (SELECT core.me()));
GRANT INSERT (firm_id, matter_id, group_id, role), UPDATE (role), DELETE ON core.matter_groups TO app_core;
CREATE POLICY owner_adds ON core.matter_groups FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));
CREATE POLICY owner_changes ON core.matter_groups FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));
CREATE POLICY owner_removes ON core.matter_groups FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));
GRANT UPDATE (password_code) ON core.firms TO app_core;
GRANT SELECT (id, firm_id, created_by, created_at, last_used, revoked_at), INSERT (id, firm_id, hash, created_by), UPDATE (revoked_at) ON core.sync_keys TO app_core;
CREATE POLICY admins_read ON core.sync_keys FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_add ON core.sync_keys FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND created_by = (SELECT core.me()));
CREATE POLICY admins_revoke ON core.sync_keys FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));

DROP FUNCTION core.add_person(uuid, text, text, boolean);
DROP FUNCTION core.change_person(uuid, text, boolean, boolean);
DROP FUNCTION core.invite(uuid);
DROP FUNCTION core.save_group(uuid, text);
DROP FUNCTION core.delete_group(uuid);
DROP FUNCTION core.set_group_member(uuid, uuid, boolean);
DROP FUNCTION core.set_group_role(uuid, uuid, text);
DROP FUNCTION core.set_password_code(boolean);
DROP FUNCTION core.password_rules();
DROP FUNCTION core.add_sync_key(uuid, bytea);
DROP FUNCTION core.list_sync_keys();
DROP FUNCTION core.revoke_sync_key(uuid);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.password_rules()
 RETURNS TABLE(password boolean, code boolean)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT f.password_login AND NOT EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = f.id AND provider <> 'main'), f.password_code FROM core.firms f WHERE f.id = core.my_firm();
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.password_rules() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.password_rules() TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.add_person(p_id uuid, p_email text, p_name text, p_admin boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  IF EXISTS (SELECT 1 FROM core.people WHERE lower(email) = lower(p_email)) THEN RAISE EXCEPTION 'address taken' USING ERRCODE = '23505'; END IF;
  INSERT INTO core.people (id, firm_id, email, name, is_admin) VALUES (p_id, core.my_firm(), lower(p_email), p_name, p_admin);
  PERFORM core.note_change(NULL, 'person.added', jsonb_build_object('person', p_id, 'admin', p_admin));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.add_person(uuid, text, text, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.add_person(uuid, text, text, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.change_person(p_id uuid, p_name text, p_admin boolean, p_active boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE old core.people;
BEGIN
  PERFORM core.must_be_admin();
  PERFORM 1 FROM core.firms WHERE id = core.my_firm() FOR UPDATE; -- two admins cannot remove each other at the same moment
  SELECT * INTO old FROM core.people WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.people SET name = p_name, is_admin = p_admin AND p_active, active = p_active WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND is_admin AND active) THEN
    RAISE EXCEPTION 'a firm needs an admin' USING ERRCODE = '23514';
  END IF;
  IF NOT p_active THEN DELETE FROM core.sessions WHERE firm_id = core.my_firm() AND person_id = p_id; END IF;
  PERFORM core.note_change(NULL, 'person.changed', jsonb_build_object('person', p_id, 'admin', p_admin AND p_active, 'active', p_active));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.change_person(uuid, text, boolean, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.change_person(uuid, text, boolean, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.invite(p_person uuid)
 RETURNS TABLE(address text, code boolean)
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE r record;
BEGIN
  SELECT * INTO r FROM core.password_rules();
  SELECT u.email INTO address FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = p_person AND u.active AND NOT u.is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  IF NOT r.password THEN RAISE EXCEPTION 'the firm does not use passwords' USING ERRCODE = '23514'; END IF;
  code := r.code;
  PERFORM core.note_change(NULL, 'person.invited', jsonb_build_object('person', p_person));
  RETURN NEXT;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.invite(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.invite(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.save_group(p_id uuid, p_name text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  INSERT INTO core.groups (id, firm_id, name) VALUES (p_id, core.my_firm(), p_name) ON CONFLICT (firm_id, id) DO UPDATE SET name = EXCLUDED.name;
  PERFORM core.note_change(NULL, 'group.saved', jsonb_build_object('group', p_id));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.save_group(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.save_group(uuid, text) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.delete_group(p_id uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_id FOR UPDATE;
  IF EXISTS (SELECT 1 FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_id AND person_id = core.me())
    OR EXISTS (SELECT 1 FROM core.ethical_walls WHERE firm_id = core.my_firm() AND group_id = p_id AND lifted_at IS NULL) THEN
    RAISE EXCEPTION 'not now' USING ERRCODE = '23514';
  END IF;
  UPDATE core.ethical_walls SET group_id = NULL, old_group = p_id WHERE firm_id = core.my_firm() AND group_id = p_id;
  DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_id;
  DELETE FROM core.groups WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'group.deleted', jsonb_build_object('group', p_id));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.delete_group(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.delete_group(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_group_member(p_group uuid, p_person uuid, p_in boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  IF p_person = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND NOT is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  IF p_in THEN INSERT INTO core.group_members VALUES (core.my_firm(), p_group, p_person) ON CONFLICT DO NOTHING;
  ELSE DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_group AND person_id = p_person; END IF;
  PERFORM core.note_change(NULL, 'group.member', jsonb_build_object('group', p_group, 'person', p_person, 'in', p_in));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_group_member(uuid, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_group_member(uuid, uuid, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_group_role(p_matter uuid, p_group uuid, p_role text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group FOR UPDATE;
  IF p_role IS NULL THEN DELETE FROM core.matter_groups WHERE firm_id = core.my_firm() AND matter_id = p_matter AND group_id = p_group;
  ELSE INSERT INTO core.matter_groups VALUES (core.my_firm(), p_matter, p_group, p_role) ON CONFLICT (firm_id, matter_id, group_id) DO UPDATE SET role = EXCLUDED.role; END IF;
  PERFORM core.needs_owner(p_matter);
  PERFORM core.note_change(p_matter, 'group.role', jsonb_build_object('group', p_group, 'role', p_role));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_group_role(uuid, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_group_role(uuid, uuid, text) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_password_code(p_on boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT (SELECT password FROM core.password_rules()) THEN RAISE EXCEPTION 'the firm does not use passwords' USING ERRCODE = '23514'; END IF;
  UPDATE core.firms SET password_code = p_on WHERE id = core.my_firm() AND password_code <> p_on;
  IF FOUND THEN PERFORM core.note_change(NULL, 'person.password_code', jsonb_build_object('in', p_on)); END IF;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_password_code(boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_password_code(boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.add_sync_key(p_id uuid, p_hash bytea)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  INSERT INTO core.sync_keys (id, firm_id, hash, created_by) VALUES (p_id, core.my_firm(), p_hash, core.me());
  PERFORM core.note_change(NULL, 'sync.key_added', jsonb_build_object('key', p_id));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.add_sync_key(uuid, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.add_sync_key(uuid, bytea) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.list_sync_keys()
 RETURNS TABLE(id uuid, created_by text, created_at timestamp with time zone, last_used timestamp with time zone)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT k.id, coalesce(nullif(u.name, ''), u.email), k.created_at, k.last_used FROM core.sync_keys k JOIN core.people u ON u.firm_id = k.firm_id AND u.id = k.created_by
    WHERE k.firm_id = core.my_firm() AND k.revoked_at IS NULL ORDER BY k.created_at DESC;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.list_sync_keys() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.list_sync_keys() TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.revoke_sync_key(p_id uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.sync_keys SET revoked_at = now() WHERE firm_id = core.my_firm() AND id = p_id AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'sync.key_revoked', jsonb_build_object('key', p_id));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.revoke_sync_key(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.revoke_sync_key(uuid) TO app_core;
DROP POLICY admins_revoke ON core.sync_keys;
DROP POLICY admins_add ON core.sync_keys;
DROP POLICY admins_read ON core.sync_keys;
REVOKE SELECT (id, firm_id, created_by, created_at, last_used, revoked_at), INSERT (id, firm_id, hash, created_by), UPDATE (revoked_at) ON core.sync_keys FROM app_core;
REVOKE UPDATE (password_code) ON core.firms FROM app_core;
DROP POLICY owner_removes ON core.matter_groups;
DROP POLICY owner_changes ON core.matter_groups;
DROP POLICY owner_adds ON core.matter_groups;
REVOKE INSERT (firm_id, matter_id, group_id, role), UPDATE (role), DELETE ON core.matter_groups FROM app_core;
DROP POLICY admins_remove ON core.group_members;
DROP POLICY admins_add ON core.group_members;
REVOKE INSERT (firm_id, group_id, person_id), DELETE ON core.group_members FROM app_core;
DROP POLICY admins_remove ON core.groups;
DROP POLICY admins_change ON core.groups;
DROP POLICY admins_add ON core.groups;
REVOKE INSERT (id, firm_id, name), UPDATE (name), DELETE ON core.groups FROM app_core;
DROP POLICY admins_add ON core.people;
REVOKE INSERT (id, firm_id, email, name, is_admin), UPDATE (name, is_admin, active) ON core.people FROM app_core;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.keep_synced()
 RETURNS trigger
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF coalesce(current_setting('app.sync', true), '') <> 'on' AND EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced) THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $function$;
-- +goose StatementEnd
DROP TRIGGER keep_lifted_walls ON core.groups;
DROP FUNCTION core.keep_lifted_walls();
DROP TRIGGER sign_out ON core.people;
DROP FUNCTION core.sign_out_inactive();
DROP TRIGGER keep_an_admin ON core.people;
DROP FUNCTION core.keep_an_admin();
