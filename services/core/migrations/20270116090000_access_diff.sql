-- +goose Up
-- Rebuilding a person's access deleted all of it and wrote it again, and asked
-- core.walled and core.in_trash once for every matter, two functions with their
-- owner's rights that are never folded into the query. A wall on a group of 500
-- did that 440 times: 4 to 7 seconds in the load test (infra/load/README.md).
-- Now walls and the trash are each one set, and only rows that differ change:
-- one that is no longer wanted goes, a new one comes, a changed role is updated.
-- A wall changes access only for its people and its matters, so a wall's trigger
-- now updates exactly those pairs in one statement, instead of rebuilding each
-- person in full.
-- The answer is the same as before; access_test and access_rebuild_test check it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_person::text, 0));
  WITH given AS (
    SELECT matter_id, role FROM core.matter_members WHERE firm_id = p_firm AND person_id = p_person
    UNION ALL SELECT pg.matter_id, pg.role FROM core.matter_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
      WHERE pg.firm_id = p_firm AND gm.person_id = p_person),
  -- The walls in this person's way, through them or a group of theirs, found once.
  walls AS (
    SELECT w.matter_id, w.client_id FROM core.ethical_walls w
    WHERE w.firm_id = p_firm AND w.lifted_at IS NULL
      AND (w.person_id = p_person OR w.group_id IN (SELECT m.group_id FROM core.group_members m WHERE m.firm_id = p_firm AND m.person_id = p_person))),
  wanted AS (
    SELECT p.id AS matter_id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))] AS role
    FROM given g JOIN core.matters p ON p.firm_id = p_firm AND p.id = g.matter_id
    WHERE EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = p_firm AND u.id = p_person AND u.active)
      AND p.id NOT IN (SELECT walls.matter_id FROM walls WHERE walls.matter_id IS NOT NULL)
      AND p.client_id NOT IN (SELECT walls.client_id FROM walls WHERE walls.client_id IS NOT NULL)
      AND p.id NOT IN (SELECT d.matter_id FROM core.deletions d WHERE d.firm_id = p_firm AND d.file_id IS NULL AND d.state IN ('trash','erasing'))
    GROUP BY p.id),
  gone AS (
    DELETE FROM core.matter_access a WHERE a.firm_id = p_firm AND a.person_id = p_person
      AND NOT EXISTS (SELECT 1 FROM wanted w WHERE w.matter_id = a.matter_id))
  INSERT INTO core.matter_access (firm_id, person_id, matter_id, role)
  SELECT p_firm, p_person, w.matter_id, w.role FROM wanted w
  ON CONFLICT (firm_id, person_id, matter_id) DO UPDATE SET role = EXCLUDED.role WHERE matter_access.role IS DISTINCT FROM EXCLUDED.role;
END $$;
-- +goose StatementEnd

-- The same as core.refresh_access, for some people and some matters at once:
-- only those pairs are compared and changed.
-- +goose StatementBegin
CREATE FUNCTION core.refresh_access_for(p_firm uuid, p_people uuid[], p_matters uuid[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  -- The same locks as a single rebuild takes, in a fixed order.
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || x::text, 0)) FROM (SELECT DISTINCT unnest(p_people) AS x ORDER BY 1) o;
  WITH given AS (
    SELECT person_id, matter_id, role FROM core.matter_members
    WHERE firm_id = p_firm AND person_id = ANY (p_people) AND matter_id = ANY (p_matters)
    UNION ALL SELECT gm.person_id, pg.matter_id, pg.role FROM core.matter_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
      WHERE pg.firm_id = p_firm AND gm.person_id = ANY (p_people) AND pg.matter_id = ANY (p_matters)),
  -- Every wall in the way of these people, through them or a group of theirs.
  walls AS (
    SELECT w.person_id AS who, w.matter_id, w.client_id FROM core.ethical_walls w
    WHERE w.firm_id = p_firm AND w.lifted_at IS NULL AND w.person_id = ANY (p_people)
    UNION ALL SELECT m.person_id, w.matter_id, w.client_id FROM core.ethical_walls w JOIN core.group_members m ON m.firm_id = w.firm_id AND m.group_id = w.group_id
    WHERE w.firm_id = p_firm AND w.lifted_at IS NULL AND m.person_id = ANY (p_people)),
  wanted AS (
    SELECT g.person_id, p.id AS matter_id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))] AS role
    FROM given g JOIN core.matters p ON p.firm_id = p_firm AND p.id = g.matter_id
    JOIN core.people u ON u.firm_id = p_firm AND u.id = g.person_id AND u.active
    WHERE NOT EXISTS (SELECT 1 FROM walls w WHERE w.who = g.person_id AND (w.matter_id = p.id OR w.client_id = p.client_id))
      AND p.id NOT IN (SELECT d.matter_id FROM core.deletions d WHERE d.firm_id = p_firm AND d.file_id IS NULL AND d.state IN ('trash','erasing'))
    GROUP BY g.person_id, p.id),
  gone AS (
    DELETE FROM core.matter_access a WHERE a.firm_id = p_firm AND a.person_id = ANY (p_people) AND a.matter_id = ANY (p_matters)
      AND NOT EXISTS (SELECT 1 FROM wanted w WHERE w.person_id = a.person_id AND w.matter_id = a.matter_id))
  INSERT INTO core.matter_access (firm_id, person_id, matter_id, role)
  SELECT p_firm, w.person_id, w.matter_id, w.role FROM wanted w
  ON CONFLICT (firm_id, person_id, matter_id) DO UPDATE SET role = EXCLUDED.role WHERE matter_access.role IS DISTINCT FROM EXCLUDED.role;
END $$;
-- +goose StatementEnd
-- A wall, added, lifted or changed: its people and its matters, before and after.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_wall_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE
  people uuid[];
  matters uuid[];
BEGIN
  SELECT coalesce(array_agg(DISTINCT x), '{}') INTO people FROM (
    SELECT v.person_id AS x FROM (VALUES (NEW.person_id), (OLD.person_id)) v(person_id) WHERE v.person_id IS NOT NULL
    UNION SELECT m.person_id FROM core.group_members m WHERE m.firm_id = coalesce(NEW.firm_id, OLD.firm_id) AND m.group_id IN (NEW.group_id, OLD.group_id)) o;
  SELECT coalesce(array_agg(DISTINCT p.id), '{}') INTO matters FROM core.matters p
  WHERE p.firm_id = coalesce(NEW.firm_id, OLD.firm_id) AND (p.id IN (NEW.matter_id, OLD.matter_id) OR p.client_id IN (NEW.client_id, OLD.client_id));
  IF people <> '{}' AND matters <> '{}' THEN
    PERFORM core.refresh_access_for(coalesce(NEW.firm_id, OLD.firm_id), people, matters);
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.refresh_access_for(uuid,uuid[],uuid[]) FROM PUBLIC;

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_wall_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE w core.ethical_walls := coalesce(NEW, OLD); u uuid;
BEGIN
  FOR u IN SELECT w.person_id WHERE w.person_id IS NOT NULL UNION SELECT person_id FROM core.group_members WHERE firm_id = w.firm_id AND group_id = w.group_id ORDER BY 1 LOOP
    PERFORM core.refresh_access(w.firm_id, u);
  END LOOP;
  RETURN NULL;
END $$;
-- +goose StatementEnd
DROP FUNCTION core.refresh_access_for(uuid,uuid[],uuid[]);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_person uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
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
    AND NOT core.walled(p_firm, p_person, p.client_id, p.id) AND NOT core.in_trash(p_firm, p.id)
  GROUP BY p.id;
END $function$

;
-- +goose StatementEnd
