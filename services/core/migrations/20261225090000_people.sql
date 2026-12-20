-- +goose Up
-- People and groups, run by the firm's admins. An admin decides who belongs to
-- the firm. Who may open a matter is decided by the matter's owner, and an admin
-- gains no sight of a matter from anything here.
ALTER TABLE core.users ADD COLUMN name text NOT NULL DEFAULT '';
CREATE TABLE core.groups (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, name text NOT NULL CHECK (name <> ''), created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (firm_id, id));
CREATE UNIQUE INDEX ON core.groups (firm_id, lower(name));
CREATE TABLE core.group_members (
  firm_id uuid NOT NULL, group_id uuid NOT NULL, user_id uuid NOT NULL, PRIMARY KEY (firm_id, group_id, user_id),
  FOREIGN KEY (firm_id, group_id) REFERENCES core.groups (firm_id, id) ON DELETE CASCADE, FOREIGN KEY (firm_id, user_id) REFERENCES core.users (firm_id, id));
CREATE INDEX ON core.group_members (firm_id, user_id);
CREATE TABLE core.project_groups (
  firm_id uuid NOT NULL, project_id uuid NOT NULL, group_id uuid NOT NULL, role text NOT NULL CHECK (role IN ('owner','editor','viewer')), PRIMARY KEY (firm_id, project_id, group_id),
  FOREIGN KEY (firm_id, project_id) REFERENCES core.projects (firm_id, id) ON DELETE CASCADE, FOREIGN KEY (firm_id, group_id) REFERENCES core.groups (firm_id, id) ON DELETE CASCADE);
CREATE INDEX ON core.project_groups (firm_id, group_id);
-- The one place that decides access now counts groups too. A person who is on a
-- matter in several ways gets the strongest role. A wall still beats them all.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_user::text, 0));
  DELETE FROM core.project_access WHERE firm_id = p_firm AND user_id = p_user;
  INSERT INTO core.project_access (firm_id, user_id, project_id, role)
  SELECT p_firm, p_user, p.id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))]
  FROM (SELECT project_id, role FROM core.project_members WHERE firm_id = p_firm AND user_id = p_user
        UNION ALL SELECT pg.project_id, pg.role FROM core.project_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
          WHERE pg.firm_id = p_firm AND gm.user_id = p_user) g
  JOIN core.projects p ON p.firm_id = p_firm AND p.id = g.project_id
  WHERE EXISTS (SELECT 1 FROM core.users u WHERE u.firm_id = p_firm AND u.id = p_user AND u.active)
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p_firm AND w.user_id = p_user AND (w.project_id = p.id OR w.client_id = p.client_id))
  GROUP BY p.id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_group_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u uuid;
BEGIN
  -- In a fixed order, so two changes at the same time cannot wait for each other.
  FOR u IN SELECT user_id FROM core.group_members WHERE firm_id = coalesce(NEW.firm_id, OLD.firm_id) AND group_id = coalesce(NEW.group_id, OLD.group_id) ORDER BY user_id LOOP
    PERFORM core.refresh_access(coalesce(NEW.firm_id, OLD.firm_id), u);
  END LOOP;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER group_members_changed AFTER INSERT OR UPDATE OR DELETE ON core.group_members FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER project_groups_changed AFTER INSERT OR UPDATE OR DELETE ON core.project_groups FOR EACH ROW EXECUTE FUNCTION core.refresh_group_trigger();

-- +goose StatementBegin
CREATE FUNCTION core.must_be_admin() RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.users WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.note_change(p_project uuid, p_action text, p_detail jsonb) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  INSERT INTO core.audit_events (firm_id, user_id, project_id, action, detail) VALUES (core.my_firm(), core.me(), p_project, p_action, p_detail) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.add_person(p_id uuid, p_email text, p_name text, p_admin boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  IF EXISTS (SELECT 1 FROM core.users WHERE lower(email) = lower(p_email)) THEN RAISE EXCEPTION 'address taken' USING ERRCODE = '23505'; END IF;
  INSERT INTO core.users (id, firm_id, email, name, is_admin) VALUES (p_id, core.my_firm(), lower(p_email), p_name, p_admin);
  PERFORM core.note_change(NULL, 'person.added', jsonb_build_object('user', p_id, 'admin', p_admin));
END $$;
-- +goose StatementEnd
-- Deactivating ends every session at once. Work that runs for the person asks for
-- their identity at each step, so it stops at the next one.
-- +goose StatementBegin
CREATE FUNCTION core.change_person(p_id uuid, p_name text, p_admin boolean, p_active boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE old core.users;
BEGIN
  PERFORM core.must_be_admin();
  PERFORM 1 FROM core.firms WHERE id = core.my_firm() FOR UPDATE; -- two admins cannot remove each other at the same moment
  SELECT * INTO old FROM core.users WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.users SET name = p_name, is_admin = p_admin AND p_active, active = p_active WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT EXISTS (SELECT 1 FROM core.users WHERE firm_id = core.my_firm() AND is_admin AND active) THEN
    RAISE EXCEPTION 'a firm needs an admin' USING ERRCODE = '23514';
  END IF;
  IF NOT p_active THEN DELETE FROM core.sessions WHERE firm_id = core.my_firm() AND user_id = p_id; END IF;
  PERFORM core.note_change(NULL, 'person.changed', jsonb_build_object('user', p_id, 'admin', p_admin AND p_active, 'active', p_active));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.save_group(p_id uuid, p_name text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  INSERT INTO core.groups (id, firm_id, name) VALUES (p_id, core.my_firm(), p_name) ON CONFLICT (firm_id, id) DO UPDATE SET name = EXCLUDED.name;
  PERFORM core.note_change(NULL, 'group.saved', jsonb_build_object('group', p_id));
END $$;
-- +goose StatementEnd
-- Removing a group must refresh its people, so its members go first. A matter
-- that loses its last owner this way shows up for an admin.
-- +goose StatementBegin
CREATE FUNCTION core.delete_group(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_id;
  DELETE FROM core.groups WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'group.deleted', jsonb_build_object('group', p_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_group_member(p_group uuid, p_user uuid, p_in boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.users WHERE firm_id = core.my_firm() AND id = p_user AND NOT is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  IF p_in THEN INSERT INTO core.group_members VALUES (core.my_firm(), p_group, p_user) ON CONFLICT DO NOTHING;
  ELSE DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_group AND user_id = p_user; END IF;
  PERFORM core.note_change(NULL, 'group.member', jsonb_build_object('group', p_group, 'user', p_user, 'in', p_in));
END $$;
-- +goose StatementEnd
-- A matter always keeps an owner who can really open it.
-- +goose StatementBegin
CREATE FUNCTION core.needs_owner(p_project uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.project_access WHERE firm_id = core.my_firm() AND project_id = p_project AND role = 'owner') THEN
    RAISE EXCEPTION 'a project needs an owner' USING ERRCODE = '23514';
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_member(p_project uuid, p_user uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.projects WHERE firm_id = core.my_firm() AND id = p_project FOR UPDATE;
  IF NOT core.is_owner(p_project) THEN RAISE EXCEPTION 'project not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN
    DELETE FROM core.project_members WHERE firm_id = core.my_firm() AND project_id = p_project AND user_id = p_user;
  ELSE
    PERFORM 1 FROM core.users WHERE firm_id = core.my_firm() AND id = p_user AND active;
    IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
    INSERT INTO core.project_members VALUES (core.my_firm(), p_project, p_user, p_role)
    ON CONFLICT (firm_id, project_id, user_id) DO UPDATE SET role = EXCLUDED.role;
  END IF;
  PERFORM core.needs_owner(p_project);
  PERFORM core.note_change(p_project, 'member.changed', jsonb_build_object('user', p_user, 'role', p_role));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_group_role(p_project uuid, p_group uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.projects WHERE firm_id = core.my_firm() AND id = p_project FOR UPDATE;
  IF NOT core.is_owner(p_project) THEN RAISE EXCEPTION 'project not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN DELETE FROM core.project_groups WHERE firm_id = core.my_firm() AND project_id = p_project AND group_id = p_group;
  ELSE INSERT INTO core.project_groups VALUES (core.my_firm(), p_project, p_group, p_role) ON CONFLICT (firm_id, project_id, group_id) DO UPDATE SET role = EXCLUDED.role; END IF;
  PERFORM core.needs_owner(p_project);
  PERFORM core.note_change(p_project, 'group.role', jsonb_build_object('group', p_group, 'role', p_role));
END $$;
-- +goose StatementEnd
-- Matters nobody can manage any more, for example because their owner left. A wall
-- against the admin hides the matter here as well.
-- +goose StatementBegin
CREATE FUNCTION core.matters_without_owner() RETURNS TABLE (project uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.projects p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = p.firm_id AND a.project_id = p.id AND a.role = 'owner')
      AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p.firm_id AND w.user_id = core.me() AND (w.project_id = p.id OR w.client_id = p.client_id))
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- An admin names the new owner and can never be that person. Otherwise an admin
-- could open any matter by first deactivating its owner.
-- +goose StatementBegin
CREATE FUNCTION core.give_owner(p_project uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.projects WHERE firm_id = core.my_firm() AND id = p_project FOR UPDATE;
  PERFORM 1 FROM core.matters_without_owner() WHERE project = p_project;
  IF NOT FOUND THEN RAISE EXCEPTION 'project not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.users WHERE firm_id = core.my_firm() AND id = p_user AND active AND id <> core.me();
  IF NOT FOUND THEN RAISE EXCEPTION 'choose another person' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.project_members VALUES (core.my_firm(), p_project, p_user, 'owner') ON CONFLICT (firm_id, project_id, user_id) DO UPDATE SET role = 'owner';
  PERFORM core.needs_owner(p_project); -- false for someone behind a wall
  PERFORM core.note_change(p_project, 'owner.given', jsonb_build_object('user', p_user));
END $$;
-- +goose StatementEnd
ALTER TABLE core.groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.project_groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY colleagues ON core.groups FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY colleagues ON core.group_members FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY visible ON core.project_groups FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = project_groups.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = project_groups.project_id));
GRANT SELECT ON core.groups, core.group_members, core.project_groups TO app_core;
REVOKE ALL ON FUNCTION core.refresh_group_trigger(), core.must_be_admin(), core.note_change(uuid,text,jsonb), core.add_person(uuid,text,text,boolean), core.change_person(uuid,text,boolean,boolean), core.save_group(uuid,text),
  core.delete_group(uuid), core.set_group_member(uuid,uuid,boolean), core.needs_owner(uuid), core.set_group_role(uuid,uuid,text), core.matters_without_owner(), core.give_owner(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.must_be_admin(), core.add_person(uuid,text,text,boolean), core.change_person(uuid,text,boolean,boolean), core.save_group(uuid,text), core.delete_group(uuid),
  core.set_group_member(uuid,uuid,boolean), core.set_group_role(uuid,uuid,text), core.matters_without_owner(), core.give_owner(uuid,uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.give_owner(uuid,uuid), core.matters_without_owner(), core.set_group_role(uuid,uuid,text), core.set_group_member(uuid,uuid,boolean), core.delete_group(uuid), core.save_group(uuid,text),
  core.change_person(uuid,text,boolean,boolean), core.add_person(uuid,text,text,boolean);
DROP TABLE core.project_groups, core.group_members, core.groups;
DROP FUNCTION core.refresh_group_trigger();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_user::text, 0));
  DELETE FROM core.project_access WHERE firm_id = p_firm AND user_id = p_user;
  INSERT INTO core.project_access (firm_id, user_id, project_id, role)
  SELECT m.firm_id, m.user_id, m.project_id, m.role FROM core.project_members m
  JOIN core.projects p ON p.firm_id = m.firm_id AND p.id = m.project_id JOIN core.users u ON u.firm_id = m.firm_id AND u.id = m.user_id AND u.active
  WHERE m.firm_id = p_firm AND m.user_id = p_user
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = m.firm_id AND w.user_id = m.user_id AND (w.project_id = p.id OR w.client_id = p.client_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_member(p_project uuid, p_user uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.projects WHERE firm_id = core.my_firm() AND id = p_project FOR UPDATE;
  IF NOT core.is_owner(p_project) THEN RAISE EXCEPTION 'project not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN
    DELETE FROM core.project_members WHERE firm_id = core.my_firm() AND project_id = p_project AND user_id = p_user;
  ELSE
    INSERT INTO core.project_members VALUES (core.my_firm(), p_project, p_user, p_role)
    ON CONFLICT (firm_id, project_id, user_id) DO UPDATE SET role = EXCLUDED.role;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM core.project_members WHERE firm_id = core.my_firm() AND project_id = p_project AND role = 'owner') THEN
    RAISE EXCEPTION 'a project needs an owner' USING ERRCODE = '23514';
  END IF;
  INSERT INTO core.audit_events (firm_id, user_id, project_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_project, 'member.changed', jsonb_build_object('user', p_user, 'role', p_role));
END $$;
-- +goose StatementEnd
DROP FUNCTION core.needs_owner(uuid), core.note_change(uuid,text,jsonb), core.must_be_admin();
ALTER TABLE core.users DROP COLUMN name;
