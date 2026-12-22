-- +goose Up
-- People and groups, run by the firm's admins. An admin decides who belongs to
-- the firm. Who may open a matter is decided by the matter's owner, and an admin
-- gains no sight of a matter from anything here.
ALTER TABLE core.people ADD COLUMN name text NOT NULL DEFAULT '';
CREATE TABLE core.groups (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, name text NOT NULL CHECK (name <> ''), created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (firm_id, id));
CREATE UNIQUE INDEX ON core.groups (firm_id, lower(name));
CREATE TABLE core.group_members (
  firm_id uuid NOT NULL, group_id uuid NOT NULL, person_id uuid NOT NULL, PRIMARY KEY (firm_id, group_id, person_id),
  FOREIGN KEY (firm_id, group_id) REFERENCES core.groups (firm_id, id) ON DELETE CASCADE, FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id));
CREATE INDEX ON core.group_members (firm_id, person_id);
CREATE TABLE core.matter_groups (
  firm_id uuid NOT NULL, matter_id uuid NOT NULL, group_id uuid NOT NULL, role text NOT NULL CHECK (role IN ('owner','editor','viewer')), PRIMARY KEY (firm_id, matter_id, group_id),
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE, FOREIGN KEY (firm_id, group_id) REFERENCES core.groups (firm_id, id) ON DELETE CASCADE);
CREATE INDEX ON core.matter_groups (firm_id, group_id);
-- The one place that decides access now counts groups too. A person who is on a
-- matter in several ways gets the strongest role. A wall still beats them all.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_person::text, 0));
  DELETE FROM core.matter_access WHERE firm_id = p_firm AND person_id = p_person;
  INSERT INTO core.matter_access (firm_id, person_id, matter_id, role)
  SELECT p_firm, p_person, p.id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))]
  FROM (SELECT matter_id, role FROM core.matter_members WHERE firm_id = p_firm AND person_id = p_person
        UNION ALL SELECT pg.matter_id, pg.role FROM core.matter_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
          WHERE pg.firm_id = p_firm AND gm.person_id = p_person) g
  JOIN core.matters p ON p.firm_id = p_firm AND p.id = g.matter_id
  WHERE EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = p_firm AND u.id = p_person AND u.active)
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p_firm AND w.person_id = p_person AND (w.matter_id = p.id OR w.client_id = p.client_id))
  GROUP BY p.id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_group_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u uuid;
BEGIN
  -- In a fixed order, so two changes at the same time cannot wait for each other.
  FOR u IN SELECT person_id FROM core.group_members WHERE firm_id = coalesce(NEW.firm_id, OLD.firm_id) AND group_id = coalesce(NEW.group_id, OLD.group_id) ORDER BY person_id LOOP
    PERFORM core.refresh_access(coalesce(NEW.firm_id, OLD.firm_id), u);
  END LOOP;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER group_members_changed AFTER INSERT OR UPDATE OR DELETE ON core.group_members FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER matter_groups_changed AFTER INSERT OR UPDATE OR DELETE ON core.matter_groups FOR EACH ROW EXECUTE FUNCTION core.refresh_group_trigger();

-- +goose StatementBegin
CREATE FUNCTION core.must_be_admin() RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.note_change(p_matter uuid, p_action text, p_detail jsonb) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  INSERT INTO core.audit_events (firm_id, person_id, matter_id, action, detail) VALUES (core.my_firm(), core.me(), p_matter, p_action, p_detail) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.add_person(p_id uuid, p_email text, p_name text, p_admin boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  IF EXISTS (SELECT 1 FROM core.people WHERE lower(email) = lower(p_email)) THEN RAISE EXCEPTION 'address taken' USING ERRCODE = '23505'; END IF;
  INSERT INTO core.people (id, firm_id, email, name, is_admin) VALUES (p_id, core.my_firm(), lower(p_email), p_name, p_admin);
  PERFORM core.note_change(NULL, 'person.added', jsonb_build_object('person', p_id, 'admin', p_admin));
END $$;
-- +goose StatementEnd
-- Deactivating ends every session at once. Work that runs for the person asks for
-- their identity at each step, so it stops at the next one.
-- +goose StatementBegin
CREATE FUNCTION core.change_person(p_id uuid, p_name text, p_admin boolean, p_active boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
CREATE FUNCTION core.set_group_member(p_group uuid, p_person uuid, p_in boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND NOT is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  IF p_in THEN INSERT INTO core.group_members VALUES (core.my_firm(), p_group, p_person) ON CONFLICT DO NOTHING;
  ELSE DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_group AND person_id = p_person; END IF;
  PERFORM core.note_change(NULL, 'group.member', jsonb_build_object('group', p_group, 'person', p_person, 'in', p_in));
END $$;
-- +goose StatementEnd
-- A matter always keeps an owner who can really open it.
-- +goose StatementBegin
CREATE FUNCTION core.needs_owner(p_matter uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND matter_id = p_matter AND role = 'owner') THEN
    RAISE EXCEPTION 'a matter needs an owner' USING ERRCODE = '23514';
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_member(p_matter uuid, p_person uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN
    DELETE FROM core.matter_members WHERE firm_id = core.my_firm() AND matter_id = p_matter AND person_id = p_person;
  ELSE
    PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active;
    IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
    INSERT INTO core.matter_members VALUES (core.my_firm(), p_matter, p_person, p_role)
    ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = EXCLUDED.role;
  END IF;
  PERFORM core.needs_owner(p_matter);
  PERFORM core.note_change(p_matter, 'member.changed', jsonb_build_object('person', p_person, 'role', p_role));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_group_role(p_matter uuid, p_group uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN DELETE FROM core.matter_groups WHERE firm_id = core.my_firm() AND matter_id = p_matter AND group_id = p_group;
  ELSE INSERT INTO core.matter_groups VALUES (core.my_firm(), p_matter, p_group, p_role) ON CONFLICT (firm_id, matter_id, group_id) DO UPDATE SET role = EXCLUDED.role; END IF;
  PERFORM core.needs_owner(p_matter);
  PERFORM core.note_change(p_matter, 'group.role', jsonb_build_object('group', p_group, 'role', p_role));
END $$;
-- +goose StatementEnd
-- Matters nobody can manage any more, for example because their owner left. A wall
-- against the admin hides the matter here as well.
-- +goose StatementBegin
CREATE FUNCTION core.matters_without_owner() RETURNS TABLE (matter uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = p.firm_id AND a.matter_id = p.id AND a.role = 'owner')
      AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p.firm_id AND w.person_id = core.me() AND (w.matter_id = p.id OR w.client_id = p.client_id))
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- An admin names the new owner and can never be that person. Otherwise an admin
-- could open any matter by first deactivating its owner.
-- +goose StatementBegin
CREATE FUNCTION core.give_owner(p_matter uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  PERFORM 1 FROM core.matters_without_owner() WHERE matter = p_matter;
  IF NOT FOUND THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active AND id <> core.me();
  IF NOT FOUND THEN RAISE EXCEPTION 'choose another person' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.matter_members VALUES (core.my_firm(), p_matter, p_person, 'owner') ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = 'owner';
  PERFORM core.needs_owner(p_matter); -- false for someone behind a wall
  PERFORM core.note_change(p_matter, 'owner.given', jsonb_build_object('person', p_person));
END $$;
-- +goose StatementEnd
ALTER TABLE core.groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.matter_groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY colleagues ON core.groups FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY colleagues ON core.group_members FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY visible ON core.matter_groups FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matter_groups.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matter_groups.matter_id));
GRANT SELECT ON core.groups, core.group_members, core.matter_groups TO app_core;
REVOKE ALL ON FUNCTION core.refresh_group_trigger(), core.must_be_admin(), core.note_change(uuid,text,jsonb), core.add_person(uuid,text,text,boolean), core.change_person(uuid,text,boolean,boolean), core.save_group(uuid,text),
  core.delete_group(uuid), core.set_group_member(uuid,uuid,boolean), core.needs_owner(uuid), core.set_group_role(uuid,uuid,text), core.matters_without_owner(), core.give_owner(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.must_be_admin(), core.add_person(uuid,text,text,boolean), core.change_person(uuid,text,boolean,boolean), core.save_group(uuid,text), core.delete_group(uuid),
  core.set_group_member(uuid,uuid,boolean), core.set_group_role(uuid,uuid,text), core.matters_without_owner(), core.give_owner(uuid,uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.give_owner(uuid,uuid), core.matters_without_owner(), core.set_group_role(uuid,uuid,text), core.set_group_member(uuid,uuid,boolean), core.delete_group(uuid), core.save_group(uuid,text),
  core.change_person(uuid,text,boolean,boolean), core.add_person(uuid,text,text,boolean);
DROP TABLE core.matter_groups, core.group_members, core.groups;
DROP FUNCTION core.refresh_group_trigger();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_person::text, 0));
  DELETE FROM core.matter_access WHERE firm_id = p_firm AND person_id = p_person;
  INSERT INTO core.matter_access (firm_id, person_id, matter_id, role)
  SELECT m.firm_id, m.person_id, m.matter_id, m.role FROM core.matter_members m
  JOIN core.matters p ON p.firm_id = m.firm_id AND p.id = m.matter_id JOIN core.people u ON u.firm_id = m.firm_id AND u.id = m.person_id AND u.active
  WHERE m.firm_id = p_firm AND m.person_id = p_person
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = m.firm_id AND w.person_id = m.person_id AND (w.matter_id = p.id OR w.client_id = p.client_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_member(p_matter uuid, p_person uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  IF p_role IS NULL THEN
    DELETE FROM core.matter_members WHERE firm_id = core.my_firm() AND matter_id = p_matter AND person_id = p_person;
  ELSE
    INSERT INTO core.matter_members VALUES (core.my_firm(), p_matter, p_person, p_role)
    ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = EXCLUDED.role;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM core.matter_members WHERE firm_id = core.my_firm() AND matter_id = p_matter AND role = 'owner') THEN
    RAISE EXCEPTION 'a matter needs an owner' USING ERRCODE = '23514';
  END IF;
  INSERT INTO core.audit_events (firm_id, person_id, matter_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_matter, 'member.changed', jsonb_build_object('person', p_person, 'role', p_role));
END $$;
-- +goose StatementEnd
DROP FUNCTION core.needs_owner(uuid), core.note_change(uuid,text,jsonb), core.must_be_admin();
ALTER TABLE core.people DROP COLUMN name;
