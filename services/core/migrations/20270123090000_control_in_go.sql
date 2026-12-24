-- +goose Up
-- Moving business steps into Go, seventh area: ethical walls and legal holds are
-- now Go, in services/core/internal/control. Core
-- may read and write walls and holds itself, as an admin. The database keeps,
-- whatever Go sends:
--  * only an active admin puts up or lifts a wall, never one against themselves
--    or their own group, and never on a client or matter walled from them; the
--    group is locked first, so nobody joins it meanwhile (core.keep_control_rules);
--  * only an admin places a hold, and lifting it takes two admins: one asks, and
--    another lifts it;
--  * a hold takes its matter's and client's names from the database, locks what
--    it covers, and is refused once erasing has begun (core.fill_hold);
--  * an admin sees clients only through core.admin_clients, as core.admin_matters
--    does for matters: a name, or nothing when it is walled from them.
-- Three functions stay:
--  * core.read_log, which reads the log for an admin and hides each entry about a
--    matter walled from them. As a view it read the whole log for every page,
--    about twenty times slower: a page's limit cannot reach inside a view that
--    hides rows;
--  * core.kept_out, which reads other people's access;
--  * core.log_decision, through which the agents service writes to core's log.

CREATE VIEW core.admin_clients WITH (security_barrier) AS
  SELECT c.firm_id, c.id, h.hidden AS restricted, CASE WHEN h.hidden THEN NULL ELSE c.name END AS name
  FROM core.clients c CROSS JOIN LATERAL (SELECT core.walled(c.firm_id, core.me(), c.id, NULL) AS hidden) h
  WHERE c.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin());
GRANT SELECT ON core.admin_clients TO app_core;

GRANT EXECUTE ON FUNCTION core.against_me(uuid, uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.fill_hold() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE p core.matters; c core.clients;
BEGIN
  -- The same locks as deciding a deletion takes, so the two never cross.
  IF NEW.matter_id IS NOT NULL THEN
    p := core.lock_matter(NEW.firm_id, NEW.matter_id);
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = p.client_id;
  ELSE
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = NEW.client_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  END IF;
  -- Too late: part of it is gone already, and saying "held" would be untrue.
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = NEW.firm_id AND state = 'erasing' AND (matter_id = NEW.matter_id OR client_id = NEW.client_id)) THEN
    RAISE EXCEPTION 'being erased' USING ERRCODE = '23514';
  END IF;
  NEW.name := coalesce(p.name, c.name);
  NEW.client := c.name;
  RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.fill_hold() FROM PUBLIC;
CREATE TRIGGER fill BEFORE INSERT ON core.legal_holds FOR EACH ROW EXECUTE FUNCTION core.fill_hold();

-- +goose StatementBegin
CREATE FUNCTION core.keep_control_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
BEGIN
  IF current_user <> 'app_core' THEN RETURN NEW; END IF; -- functions with an owner's rights, migrations and tests
  IF NOT core.am_admin() THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
  IF TG_TABLE_NAME = 'ethical_walls' THEN
    IF TG_OP = 'INSERT' THEN
      IF NEW.group_id IS NOT NULL THEN PERFORM 1 FROM core.groups WHERE firm_id = NEW.firm_id AND id = NEW.group_id FOR UPDATE; END IF;
      IF NEW.created_by <> core.me() OR NEW.old_group IS NOT NULL OR NEW.lifted_at IS NOT NULL THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
      IF core.against_me(NEW.person_id, NEW.group_id) THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
      IF core.hidden_from_me(NEW.client_id, NEW.matter_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
      RETURN NEW;
    END IF;
    IF OLD.lifted_at IS NULL AND NEW.lifted_at IS NOT NULL AND NEW.lifted_by = core.me()
       AND NOT core.against_me(OLD.person_id, OLD.group_id) AND NOT core.hidden_from_me(OLD.client_id, OLD.matter_id) THEN
      NEW.lifted_at := now();
      RETURN NEW;
    END IF;
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
  -- core.legal_holds
  IF TG_OP = 'INSERT' THEN
    IF NEW.placed_by <> core.me() OR NEW.lift_asked_by IS NOT NULL OR NEW.lifted_by IS NOT NULL THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
    IF core.hidden_from_me(NEW.client_id, NEW.matter_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
    RETURN NEW;
  END IF;
  IF OLD.lifted_at IS NOT NULL OR core.hidden_from_me(OLD.client_id, OLD.matter_id) THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
  IF OLD.lift_asked_by IS NULL AND NEW.lift_asked_by = core.me() AND NEW.lifted_by IS NULL AND NEW.lifted_at IS NULL THEN
    NEW.lift_asked_at := now();
    RETURN NEW;
  END IF;
  IF OLD.lift_asked_by IS NOT NULL AND NEW.lift_asked_by IS NOT DISTINCT FROM OLD.lift_asked_by AND NEW.lift_asked_at IS NOT DISTINCT FROM OLD.lift_asked_at
     AND NEW.lifted_by = core.me() AND OLD.lift_asked_by <> core.me() THEN
    NEW.lifted_at := now();
    RETURN NEW;
  END IF;
  IF OLD.lift_asked_by = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
  RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.ethical_walls FOR EACH ROW EXECUTE FUNCTION core.keep_control_rules();
CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.legal_holds FOR EACH ROW EXECUTE FUNCTION core.keep_control_rules();

GRANT SELECT, INSERT (id, firm_id, person_id, group_id, client_id, matter_id, reason, created_by), UPDATE (lifted_at, lifted_by) ON core.ethical_walls TO app_core;
CREATE POLICY admins_read ON core.ethical_walls FOR SELECT TO app_core
  USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND NOT core.against_me(person_id, group_id) AND NOT core.hidden_from_me(client_id, matter_id));
CREATE POLICY admins_add ON core.ethical_walls FOR INSERT TO app_core
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND created_by = (SELECT core.me()));
CREATE POLICY admins_lift ON core.ethical_walls FOR UPDATE TO app_core
  USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND lifted_at IS NULL)
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND lifted_by = (SELECT core.me()));

GRANT SELECT, INSERT (id, firm_id, client_id, matter_id, reason, placed_by), UPDATE (lift_asked_by, lift_asked_at, lifted_by, lifted_at) ON core.legal_holds TO app_core;
CREATE POLICY admins_read ON core.legal_holds FOR SELECT TO app_core
  USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND NOT core.hidden_from_me(client_id, matter_id));
CREATE POLICY admins_place ON core.legal_holds FOR INSERT TO app_core
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND placed_by = (SELECT core.me()));
CREATE POLICY admins_lift ON core.legal_holds FOR UPDATE TO app_core
  USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND lifted_at IS NULL)
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));

DROP FUNCTION core.add_wall(uuid, uuid, uuid, uuid, uuid, text);
DROP FUNCTION core.lift_wall(uuid);
DROP FUNCTION core.list_walls();
DROP FUNCTION core.wall_targets(text);
DROP FUNCTION core.place_hold(uuid, uuid, uuid, text);
DROP FUNCTION core.lift_hold(uuid);
DROP FUNCTION core.list_holds();

-- +goose Down
DROP POLICY admins_lift ON core.legal_holds;
DROP POLICY admins_place ON core.legal_holds;
DROP POLICY admins_read ON core.legal_holds;
REVOKE ALL ON core.legal_holds FROM app_core;
DROP POLICY admins_lift ON core.ethical_walls;
DROP POLICY admins_add ON core.ethical_walls;
DROP POLICY admins_read ON core.ethical_walls;
REVOKE ALL ON core.ethical_walls FROM app_core;
DROP TRIGGER keep_rules ON core.legal_holds;
DROP TRIGGER keep_rules ON core.ethical_walls;
DROP FUNCTION core.keep_control_rules();
DROP TRIGGER fill ON core.legal_holds;
DROP FUNCTION core.fill_hold();
REVOKE EXECUTE ON FUNCTION core.against_me(uuid, uuid) FROM app_core;
DROP VIEW core.admin_clients;

-- +goose StatementBegin
CREATE FUNCTION core.add_wall(p_id uuid, p_person uuid, p_group uuid, p_client uuid, p_matter uuid, p_reason text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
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
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.add_wall(uuid, uuid, uuid, uuid, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.add_wall(uuid, uuid, uuid, uuid, uuid, text) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.lift_hold(p_id uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE h core.legal_holds;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO h FROM core.legal_holds WHERE firm_id = core.my_firm() AND id = p_id AND lifted_at IS NULL FOR UPDATE;
  IF NOT FOUND OR core.hidden_from_me(h.client_id, h.matter_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF h.lift_asked_by IS NULL THEN
    UPDATE core.legal_holds SET lift_asked_by = core.me(), lift_asked_at = now() WHERE id = p_id;
    PERFORM core.note_change(h.matter_id, 'hold.lift_asked', jsonb_build_object('hold', p_id, 'client', h.client_id));
  ELSIF h.lift_asked_by = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514';
  ELSE
    UPDATE core.legal_holds SET lifted_by = core.me(), lifted_at = now() WHERE id = p_id;
    PERFORM core.note_change(h.matter_id, 'hold.lifted', jsonb_build_object('hold', p_id, 'client', h.client_id));
  END IF;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.lift_hold(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.lift_hold(uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.lift_wall(p_id uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE w core.ethical_walls;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO w FROM core.ethical_walls WHERE firm_id = core.my_firm() AND id = p_id AND lifted_at IS NULL FOR UPDATE;
  IF NOT FOUND OR core.against_me(w.person_id, w.group_id) OR core.hidden_from_me(w.client_id, w.matter_id) THEN RAISE EXCEPTION 'no such wall' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = p_id;
  PERFORM core.note_change(w.matter_id, 'wall.lifted', jsonb_build_object('wall', p_id, 'person', w.person_id, 'group', w.group_id, 'client', w.client_id));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.lift_wall(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.lift_wall(uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.list_holds()
 RETURNS TABLE(id uuid, client_id uuid, matter_id uuid, name text, client text, reason text, placed_by text, placed_at timestamp with time zone, lift_asked_by text, mine boolean)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT h.id, h.client_id, h.matter_id, h.name, h.client, h.reason, coalesce(nullif(a.name, ''), a.email), h.placed_at, coalesce(nullif(b.name, ''), b.email), coalesce(h.lift_asked_by = core.me(), false)
    FROM core.legal_holds h LEFT JOIN core.people a ON a.firm_id = h.firm_id AND a.id = h.placed_by LEFT JOIN core.people b ON b.firm_id = h.firm_id AND b.id = h.lift_asked_by
    WHERE h.firm_id = core.my_firm() AND h.lifted_at IS NULL AND NOT core.hidden_from_me(h.client_id, h.matter_id) ORDER BY h.placed_at DESC, h.id;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.list_holds() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.list_holds() TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.list_walls()
 RETURNS TABLE(id uuid, person uuid, team uuid, who text, client uuid, matter uuid, target text, client_name text, reason text, created_at timestamp with time zone, created_by text)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT w.id, w.person_id, w.group_id, coalesce(nullif(u.name, ''), u.email, g.name), w.client_id, w.matter_id, coalesce(p.name, c.name), c.name, w.reason, w.created_at, coalesce(nullif(b.name, ''), b.email)
    FROM core.ethical_walls w LEFT JOIN core.people u ON u.firm_id = w.firm_id AND u.id = w.person_id LEFT JOIN core.groups g ON g.firm_id = w.firm_id AND g.id = w.group_id
    LEFT JOIN core.matters p ON p.firm_id = w.firm_id AND p.id = w.matter_id JOIN core.clients c ON c.firm_id = w.firm_id AND c.id = coalesce(w.client_id, p.client_id)
    LEFT JOIN core.people b ON b.firm_id = w.firm_id AND b.id = w.created_by
    WHERE w.firm_id = core.my_firm() AND w.lifted_at IS NULL AND NOT core.against_me(w.person_id, w.group_id) AND NOT core.hidden_from_me(w.client_id, w.matter_id)
    ORDER BY w.created_at DESC, w.id;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.list_walls() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.list_walls() TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.place_hold(p_id uuid, p_client uuid, p_matter uuid, p_reason text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE p core.matters;
BEGIN
  PERFORM core.must_be_admin();
  IF core.hidden_from_me(p_client, p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF p_matter IS NOT NULL THEN p := core.lock_matter(core.my_firm(), p_matter);
  ELSE PERFORM 1 FROM core.clients WHERE firm_id = core.my_firm() AND id = p_client FOR UPDATE; IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF; END IF;
  -- Too late: part of it is gone already, and saying "held" would be untrue.
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = core.my_firm() AND state = 'erasing' AND (matter_id = p_matter OR client_id = p_client)) THEN RAISE EXCEPTION 'being erased' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.legal_holds (id, firm_id, client_id, matter_id, name, client, reason, placed_by)
    SELECT p_id, c.firm_id, p_client, p_matter, coalesce(p.name, c.name), c.name, p_reason, core.me() FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = coalesce(p_client, p.client_id);
  PERFORM core.note_change(p_matter, 'hold.placed', jsonb_build_object('hold', p_id, 'client', p_client));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.place_hold(uuid, uuid, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.place_hold(uuid, uuid, uuid, text) TO app_core;


-- +goose StatementBegin
CREATE FUNCTION core.wall_targets(p_text text)
 RETURNS TABLE(client uuid, matter uuid, name text, client_name text)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT x.client, x.matter, x.name, x.client_name FROM (
      SELECT c.id AS client, NULL::uuid AS matter, c.name, c.name AS client_name FROM core.clients c WHERE c.firm_id = core.my_firm()
      UNION ALL SELECT NULL, p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id WHERE p.firm_id = core.my_firm()) x
    WHERE position(lower(p_text) IN lower(x.name)) > 0 AND NOT core.hidden_from_me(x.client, x.matter)
    ORDER BY x.matter IS NOT NULL, lower(x.name), lower(x.client_name), x.client, x.matter LIMIT 20;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.wall_targets(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.wall_targets(text) TO app_core;
