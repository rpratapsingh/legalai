-- +goose Up
-- Moving business steps into Go, fourth area: creating a matter, changing its
-- members and the admin's list of matters without an owner are now Go, in
-- services/core/internal/matters. The database keeps:
--  * the rule that whoever creates a matter owns it, as a trigger, so no code
--    path can leave a new matter without an owner;
--  * core.possible_conflict, which looks at every client of the firm and only
--    ever answers yes or no, so it names no client the person may not see;
--  * that only a matter's owner may change its members, and only for a client
--    the person may see may they create one;
--  * core.needs_owner, which steps not moved yet call too, and core.lock_for_change,
--    which takes the same locks as they do and returns nothing;
--  * core.give_owner: an admin names an owner for a matter they may not read,
--    which only a function with an owner's rights can do safely.
-- core.admin_matters now also says whether a matter has an owner and is in the trash.
CREATE OR REPLACE VIEW core.admin_matters WITH (security_barrier) AS
  WITH mine AS (
    SELECT w.matter_id, w.client_id FROM core.ethical_walls w
    WHERE w.firm_id = core.my_firm() AND w.lifted_at IS NULL
      AND (w.person_id = core.me() OR w.group_id IN (SELECT g.group_id FROM core.group_members g WHERE g.firm_id = core.my_firm() AND g.person_id = core.me())))
  SELECT m.firm_id, m.id, m.client_id, h.hidden AS restricted,
    CASE WHEN h.hidden THEN NULL ELSE m.name END AS name, CASE WHEN h.hidden THEN NULL ELSE c.name END AS client,
    EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = m.firm_id AND a.matter_id = m.id AND a.role = 'owner') AS has_owner,
    EXISTS (SELECT 1 FROM core.deletions d WHERE d.firm_id = m.firm_id AND d.matter_id = m.id AND d.file_id IS NULL AND d.state IN ('trash', 'erasing')) AS in_trash
  FROM core.matters m JOIN core.clients c ON c.firm_id = m.firm_id AND c.id = m.client_id
  CROSS JOIN LATERAL (SELECT m.id IN (SELECT mine.matter_id FROM mine WHERE mine.matter_id IS NOT NULL)
    OR m.client_id IN (SELECT mine.client_id FROM mine WHERE mine.client_id IS NOT NULL)) h(hidden)
  WHERE m.firm_id = core.my_firm() AND core.am_admin();

-- +goose StatementBegin
CREATE FUNCTION core.possible_conflict(p_client uuid, p_opposing text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT core.party_key(p_opposing) <> '' AND EXISTS (SELECT 1 FROM core.clients
    WHERE firm_id = core.my_firm() AND id <> p_client AND core.party_key(name) = core.party_key(p_opposing)) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.possible_conflict(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.possible_conflict(uuid, text) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.own_new_matter() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  -- Only for a person; migrations, seeds and tests add matters with no one signed in.
  IF nullif(current_setting('app.person_id', true), '') IS NOT NULL THEN
    INSERT INTO core.matter_members VALUES (NEW.firm_id, NEW.id, core.me(), 'owner') ON CONFLICT DO NOTHING;
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.own_new_matter() FROM PUBLIC;
CREATE TRIGGER owner_first AFTER INSERT ON core.matters FOR EACH ROW EXECUTE FUNCTION core.own_new_matter();

-- Takes the same locks as core.lock_matter, which other functions use, and shows
-- nothing: that one returns the whole matter row, for any matter of the firm.
-- +goose StatementBegin
CREATE FUNCTION core.lock_for_change(p_matter uuid) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT NULL::void FROM core.lock_matter(core.my_firm(), p_matter) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.lock_for_change(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.lock_for_change(uuid) TO app_core;
GRANT EXECUTE ON FUNCTION core.needs_owner(uuid) TO app_core; -- it refuses, and returns nothing

GRANT INSERT (id, firm_id, client_id, name, kind, opposing_party, court, case_number) ON core.matters TO app_core;
CREATE POLICY add_own ON core.matters FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_see_client(client_id));
GRANT INSERT (firm_id, matter_id, person_id, role), UPDATE (role), DELETE ON core.matter_members TO app_core;
CREATE POLICY owner_adds ON core.matter_members FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));
CREATE POLICY owner_changes ON core.matter_members FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));
CREATE POLICY owner_removes ON core.matter_members FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND core.is_owner(matter_id));

DROP FUNCTION core.create_matter(uuid, uuid, text, text, text, text, text);
DROP FUNCTION core.set_member(uuid, uuid, text);
-- give_owner calls matters_without_owner; it now asks the view instead.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.give_owner(p_matter uuid, p_person uuid) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  PERFORM 1 FROM core.admin_matters WHERE id = p_matter AND NOT has_owner AND NOT restricted AND NOT in_trash;
  IF NOT FOUND THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active AND id <> core.me();
  IF NOT FOUND THEN RAISE EXCEPTION 'choose another person' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.matter_members VALUES (core.my_firm(), p_matter, p_person, 'owner') ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = 'owner';
  PERFORM core.needs_owner(p_matter); -- false for someone behind a wall
  PERFORM core.note_change(p_matter, 'owner.given', jsonb_build_object('person', p_person));
END $$;
-- +goose StatementEnd
DROP FUNCTION core.matters_without_owner();

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.create_matter(p_id uuid, p_client uuid, p_name text, p_kind text, p_opposing text, p_court text, p_case text)
 RETURNS boolean
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE conflict boolean;
BEGIN
  IF NOT core.can_see_client(p_client) THEN RAISE EXCEPTION 'client not found' USING ERRCODE = 'P0002'; END IF;
  INSERT INTO core.matters (id, firm_id, client_id, name, kind, opposing_party, court, case_number)
  VALUES (p_id, core.my_firm(), p_client, p_name, p_kind, p_opposing, p_court, p_case);
  INSERT INTO core.matter_members VALUES (core.my_firm(), p_id, core.me(), 'owner');
  -- Checked across the whole firm, so it can only say "possible", never which client.
  conflict := core.party_key(p_opposing) <> '' AND EXISTS (SELECT 1 FROM core.clients
    WHERE firm_id = core.my_firm() AND id <> p_client AND core.party_key(name) = core.party_key(p_opposing));
  INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_id, 'matter.created', jsonb_build_object('possible_conflict', conflict));
  RETURN conflict;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.create_matter(uuid, uuid, text, text, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.create_matter(uuid, uuid, text, text, text, text, text) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_member(p_matter uuid, p_person uuid, p_role text)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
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
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_member(uuid, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_member(uuid, uuid, text) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.matters_without_owner()
 RETURNS TABLE(matter uuid, name text, client text)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = p.firm_id AND a.matter_id = p.id AND a.role = 'owner')
      AND NOT core.walled(p.firm_id, core.me(), p.client_id, p.id) AND NOT core.in_trash(p.firm_id, p.id)
    ORDER BY lower(c.name), lower(p.name);
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.matters_without_owner() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.matters_without_owner() TO app_core;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.give_owner(p_matter uuid, p_person uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM 1 FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter FOR UPDATE;
  PERFORM 1 FROM core.matters_without_owner() WHERE matter = p_matter;
  IF NOT FOUND THEN RAISE EXCEPTION 'matter not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active AND id <> core.me();
  IF NOT FOUND THEN RAISE EXCEPTION 'choose another person' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.matter_members VALUES (core.my_firm(), p_matter, p_person, 'owner') ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = 'owner';
  PERFORM core.needs_owner(p_matter); -- false for someone behind a wall
  PERFORM core.note_change(p_matter, 'owner.given', jsonb_build_object('person', p_person));
END $function$;
-- +goose StatementEnd
DROP POLICY owner_removes ON core.matter_members;
DROP POLICY owner_changes ON core.matter_members;
DROP POLICY owner_adds ON core.matter_members;
REVOKE INSERT (firm_id, matter_id, person_id, role), UPDATE (role), DELETE ON core.matter_members FROM app_core;
DROP POLICY add_own ON core.matters;
REVOKE INSERT (id, firm_id, client_id, name, kind, opposing_party, court, case_number) ON core.matters FROM app_core;
DROP TRIGGER owner_first ON core.matters;
DROP FUNCTION core.own_new_matter();
DROP FUNCTION core.lock_for_change(uuid);
REVOKE EXECUTE ON FUNCTION core.needs_owner(uuid) FROM app_core;
DROP FUNCTION core.possible_conflict(uuid, text);
DROP VIEW core.admin_matters;
CREATE VIEW core.admin_matters WITH (security_barrier) AS
WITH mine AS (
         SELECT w.matter_id,
            w.client_id
           FROM core.ethical_walls w
          WHERE ((w.firm_id = core.my_firm()) AND (w.lifted_at IS NULL) AND ((w.person_id = core.me()) OR (w.group_id IN ( SELECT g.group_id
                   FROM core.group_members g
                  WHERE ((g.firm_id = core.my_firm()) AND (g.person_id = core.me()))))))
        )
 SELECT m.firm_id,
    m.id,
    m.client_id,
    h.hidden AS restricted,
        CASE
            WHEN h.hidden THEN NULL::text
            ELSE m.name
        END AS name,
        CASE
            WHEN h.hidden THEN NULL::text
            ELSE c.name
        END AS client
   FROM ((core.matters m
     JOIN core.clients c ON (((c.firm_id = m.firm_id) AND (c.id = m.client_id))))
     CROSS JOIN LATERAL ( SELECT ((m.id IN ( SELECT mine.matter_id
                   FROM mine
                  WHERE (mine.matter_id IS NOT NULL))) OR (m.client_id IN ( SELECT mine.client_id
                   FROM mine
                  WHERE (mine.client_id IS NOT NULL)))) AS "?column?") h(hidden))
  WHERE ((m.firm_id = core.my_firm()) AND core.am_admin());
GRANT SELECT ON core.admin_matters TO app_core;
