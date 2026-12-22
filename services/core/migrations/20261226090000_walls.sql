-- +goose Up
-- Walls for groups as well as people, and walls that can be lifted. A lifted wall
-- is kept, so the firm can always show who was kept apart from what, and when.
ALTER TABLE core.ethical_walls ALTER COLUMN person_id DROP NOT NULL, ADD COLUMN group_id uuid, ADD COLUMN old_group uuid, ADD COLUMN lifted_at timestamptz, ADD COLUMN lifted_by uuid,
  ADD CONSTRAINT one_side CHECK (num_nonnulls(person_id, group_id, old_group) = 1), ADD CONSTRAINT old_is_lifted CHECK (old_group IS NULL OR lifted_at IS NOT NULL),
  ADD FOREIGN KEY (firm_id, group_id) REFERENCES core.groups (firm_id, id);
CREATE UNIQUE INDEX one_open_wall ON core.ethical_walls (firm_id, person_id, group_id, client_id, matter_id) NULLS NOT DISTINCT WHERE lifted_at IS NULL;
CREATE INDEX ON core.ethical_walls (firm_id, group_id) WHERE lifted_at IS NULL;
-- The one question every other function asks.
-- +goose StatementBegin
CREATE FUNCTION core.walled(p_firm uuid, p_person uuid, p_client uuid, p_matter uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p_firm AND w.lifted_at IS NULL AND (w.client_id = p_client OR w.matter_id = p_matter)
    AND (w.person_id = p_person OR w.group_id IN (SELECT m.group_id FROM core.group_members m WHERE m.firm_id = p_firm AND m.person_id = p_person))) $$;
-- +goose StatementEnd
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
    AND NOT core.walled(p_firm, p_person, p.client_id, p.id)
  GROUP BY p.id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.can_see_client(p_client uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT NOT core.walled(core.my_firm(), core.me(), p_client, NULL)
    AND EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = core.me() AND u.active)
    AND (EXISTS (SELECT 1 FROM core.matter_access a JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id
          WHERE a.firm_id = core.my_firm() AND a.person_id = core.me() AND p.client_id = p_client)
      OR EXISTS (SELECT 1 FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = p_client AND c.created_by = core.me()
          AND NOT EXISTS (SELECT 1 FROM core.matters p WHERE p.firm_id = c.firm_id AND p.client_id = c.id)))
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.matters_without_owner() RETURNS TABLE (matter uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = p.firm_id AND a.matter_id = p.id AND a.role = 'owner')
      AND NOT core.walled(p.firm_id, core.me(), p.client_id, p.id)
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_wall_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE w core.ethical_walls := coalesce(NEW, OLD); u uuid;
BEGIN
  FOR u IN SELECT w.person_id WHERE w.person_id IS NOT NULL UNION SELECT person_id FROM core.group_members WHERE firm_id = w.firm_id AND group_id = w.group_id ORDER BY 1 LOOP
    PERFORM core.refresh_access(w.firm_id, u);
  END LOOP;
  RETURN NULL;
END $$;
-- +goose StatementEnd
DROP TRIGGER walls_changed ON core.ethical_walls;
CREATE TRIGGER walls_changed AFTER INSERT OR UPDATE OR DELETE ON core.ethical_walls FOR EACH ROW EXECUTE FUNCTION core.refresh_wall_trigger();

-- Changes to a group take turns on its row. Without that, someone who joins a
-- group at the moment it gets a wall would slip past it. An admin cannot change
-- their own groups, because leaving one could lift a wall against them.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_group_member(p_group uuid, p_person uuid, p_in boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_group_role(p_matter uuid, p_group uuid, p_role text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group FOR UPDATE;
  IF p_role IS NULL THEN DELETE FROM core.matter_groups WHERE firm_id = core.my_firm() AND matter_id = p_matter AND group_id = p_group;
  ELSE INSERT INTO core.matter_groups VALUES (core.my_firm(), p_matter, p_group, p_role) ON CONFLICT (firm_id, matter_id, group_id) DO UPDATE SET role = EXCLUDED.role; END IF;
  PERFORM core.needs_owner(p_matter);
  PERFORM core.note_change(p_matter, 'group.role', jsonb_build_object('group', p_group, 'role', p_role));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.delete_group(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
END $$;
-- +goose StatementEnd
DROP FUNCTION core.add_wall(uuid,uuid,uuid,text);
-- Nobody puts up or takes down a wall against themselves, so an admin can never
-- open a matter they were kept from.
-- +goose StatementBegin
CREATE FUNCTION core.against_me(p_person uuid, p_group uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT coalesce(p_person = core.me(), false) OR EXISTS (SELECT 1 FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_group AND person_id = core.me()) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.add_wall(p_id uuid, p_person uuid, p_group uuid, p_client uuid, p_matter uuid, p_reason text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  IF p_group IS NOT NULL THEN PERFORM 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = p_group FOR UPDATE; END IF;
  IF core.against_me(p_person, p_group) THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
  IF p_matter IS NOT NULL AND NOT EXISTS (SELECT 1 FROM core.matters p WHERE p.firm_id = core.my_firm() AND p.id = p_matter AND NOT core.walled(p.firm_id, core.me(), p.client_id, p.id))
    OR p_client IS NOT NULL AND (core.walled(core.my_firm(), core.me(), p_client, NULL) OR NOT EXISTS (SELECT 1 FROM core.clients WHERE firm_id = core.my_firm() AND id = p_client)) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  INSERT INTO core.ethical_walls (id, firm_id, person_id, group_id, client_id, matter_id, reason, created_by)
  VALUES (p_id, core.my_firm(), p_person, p_group, p_client, p_matter, p_reason, core.me());
  PERFORM core.note_change(p_matter, 'wall.added', jsonb_build_object('wall', p_id, 'person', p_person, 'group', p_group, 'client', p_client));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.lift_wall(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE w core.ethical_walls;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO w FROM core.ethical_walls WHERE firm_id = core.my_firm() AND id = p_id AND lifted_at IS NULL FOR UPDATE;
  IF NOT FOUND OR core.against_me(w.person_id, w.group_id) OR core.hidden_from_me(w.client_id, w.matter_id) THEN RAISE EXCEPTION 'no such wall' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = p_id;
  PERFORM core.note_change(w.matter_id, 'wall.lifted', jsonb_build_object('wall', p_id, 'person', w.person_id, 'group', w.group_id, 'client', w.client_id));
END $$;
-- +goose StatementEnd
-- True for a client or matter that a wall hides from the person asking.
-- +goose StatementBegin
CREATE FUNCTION core.hidden_from_me(p_client uuid, p_matter uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT core.walled(core.my_firm(), core.me(), coalesce(p_client, (SELECT client_id FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter)), p_matter) $$;
-- +goose StatementEnd
-- An admin sees every wall except those that concern the admin.
-- +goose StatementBegin
CREATE FUNCTION core.list_walls() RETURNS TABLE (id uuid, person uuid, team uuid, who text, client uuid, matter uuid, target text, client_name text, reason text, created_at timestamptz, created_by text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT w.id, w.person_id, w.group_id, coalesce(nullif(u.name, ''), u.email, g.name), w.client_id, w.matter_id, coalesce(p.name, c.name), c.name, w.reason, w.created_at, coalesce(nullif(b.name, ''), b.email)
    FROM core.ethical_walls w LEFT JOIN core.people u ON u.firm_id = w.firm_id AND u.id = w.person_id LEFT JOIN core.groups g ON g.firm_id = w.firm_id AND g.id = w.group_id
    LEFT JOIN core.matters p ON p.firm_id = w.firm_id AND p.id = w.matter_id JOIN core.clients c ON c.firm_id = w.firm_id AND c.id = coalesce(w.client_id, p.client_id)
    LEFT JOIN core.people b ON b.firm_id = w.firm_id AND b.id = w.created_by
    WHERE w.firm_id = core.my_firm() AND w.lifted_at IS NULL AND NOT core.against_me(w.person_id, w.group_id) AND NOT core.hidden_from_me(w.client_id, w.matter_id)
    ORDER BY w.created_at DESC, w.id;
END $$;
-- +goose StatementEnd
-- Names only, so an admin can say which client or matter a wall is for.
-- +goose StatementBegin
CREATE FUNCTION core.wall_targets(p_text text) RETURNS TABLE (client uuid, matter uuid, name text, client_name text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT x.client, x.matter, x.name, x.client_name FROM (
      SELECT c.id AS client, NULL::uuid AS matter, c.name, c.name AS client_name FROM core.clients c WHERE c.firm_id = core.my_firm()
      UNION ALL SELECT NULL, p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id WHERE p.firm_id = core.my_firm()) x
    WHERE position(lower(p_text) IN lower(x.name)) > 0 AND NOT core.hidden_from_me(x.client, x.matter)
    ORDER BY x.matter IS NOT NULL, lower(x.name), lower(x.client_name), x.client, x.matter LIMIT 20;
END $$;
-- +goose StatementEnd
-- Tells a matter's owner who was added and still cannot open it, without why.
-- +goose StatementBegin
CREATE FUNCTION core.kept_out(p_matter uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT u.id FROM core.people u WHERE core.is_owner(p_matter) AND u.firm_id = core.my_firm() AND u.active
    AND (EXISTS (SELECT 1 FROM core.matter_members m WHERE m.firm_id = u.firm_id AND m.person_id = u.id AND m.matter_id = p_matter)
      OR EXISTS (SELECT 1 FROM core.matter_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = u.firm_id AND g.matter_id = p_matter AND m.person_id = u.id))
    AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = u.firm_id AND a.person_id = u.id AND a.matter_id = p_matter) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.walled(uuid,uuid,uuid,uuid), core.refresh_wall_trigger(), core.against_me(uuid,uuid), core.hidden_from_me(uuid,uuid), core.add_wall(uuid,uuid,uuid,uuid,uuid,text), core.lift_wall(uuid), core.list_walls(), core.wall_targets(text), core.kept_out(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.add_wall(uuid,uuid,uuid,uuid,uuid,text), core.lift_wall(uuid), core.list_walls(), core.wall_targets(text), core.kept_out(uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.kept_out(uuid), core.wall_targets(text), core.list_walls(), core.lift_wall(uuid), core.add_wall(uuid,uuid,uuid,uuid,uuid,text);
DELETE FROM core.ethical_walls WHERE person_id IS NULL OR lifted_at IS NOT NULL;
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
CREATE OR REPLACE FUNCTION core.can_see_client(p_client uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT NOT EXISTS (SELECT 1 FROM core.ethical_walls w
      WHERE w.firm_id = core.my_firm() AND w.person_id = core.me() AND w.client_id = p_client)
    AND EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = core.me() AND u.active)
    AND (EXISTS (SELECT 1 FROM core.matter_access a JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id
          WHERE a.firm_id = core.my_firm() AND a.person_id = core.me() AND p.client_id = p_client)
      OR EXISTS (SELECT 1 FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = p_client AND c.created_by = core.me()
          AND NOT EXISTS (SELECT 1 FROM core.matters p WHERE p.firm_id = c.firm_id AND p.client_id = c.id)))
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.matters_without_owner() RETURNS TABLE (matter uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = p.firm_id AND a.matter_id = p.id AND a.role = 'owner')
      AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p.firm_id AND w.person_id = core.me() AND (w.matter_id = p.id OR w.client_id = p.client_id))
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_group_member(p_group uuid, p_person uuid, p_in boolean) RETURNS void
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
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.set_group_role(p_matter uuid, p_group uuid, p_role text) RETURNS void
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
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.delete_group(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_id;
  DELETE FROM core.groups WHERE firm_id = core.my_firm() AND id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such group' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'group.deleted', jsonb_build_object('group', p_id));
END $$;
-- +goose StatementEnd
DROP TRIGGER walls_changed ON core.ethical_walls;
CREATE TRIGGER walls_changed AFTER INSERT OR UPDATE OR DELETE ON core.ethical_walls FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
DROP FUNCTION core.hidden_from_me(uuid,uuid), core.against_me(uuid,uuid), core.refresh_wall_trigger(), core.walled(uuid,uuid,uuid,uuid);
DROP INDEX core.one_open_wall;
ALTER TABLE core.ethical_walls DROP CONSTRAINT one_side, DROP CONSTRAINT old_is_lifted, DROP COLUMN group_id, DROP COLUMN old_group, DROP COLUMN lifted_at, DROP COLUMN lifted_by, ALTER COLUMN person_id SET NOT NULL;
-- +goose StatementBegin
CREATE FUNCTION core.add_wall(p_person uuid, p_client uuid, p_matter uuid, p_reason text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
  INSERT INTO core.ethical_walls (firm_id, person_id, client_id, matter_id, reason, created_by)
  VALUES (core.my_firm(), p_person, p_client, p_matter, p_reason, core.me());
  INSERT INTO core.audit_events (firm_id, person_id, matter_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_matter, 'wall.added', jsonb_build_object('person', p_person, 'client', p_client));
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.add_wall(uuid,uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.add_wall(uuid,uuid,uuid,text) TO app_core;
