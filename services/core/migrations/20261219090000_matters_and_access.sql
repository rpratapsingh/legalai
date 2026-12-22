-- +goose Up
-- Who may see what. Application roles do not own these tables, so row rules
-- always apply to them. Access changes only through the functions below.

-- +goose StatementBegin
CREATE FUNCTION core.my_firm() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT current_setting('app.firm_id')::uuid $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.me() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT current_setting('app.person_id')::uuid $$;
-- +goose StatementEnd

CREATE TABLE core.firms (id uuid PRIMARY KEY, name text NOT NULL);
CREATE TABLE core.people (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, email text NOT NULL,
  is_admin boolean NOT NULL DEFAULT false, active boolean NOT NULL DEFAULT true,
  PRIMARY KEY (firm_id, id), UNIQUE (email));
CREATE TABLE core.clients (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, name text NOT NULL CHECK (name <> ''),
  created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), FOREIGN KEY (firm_id, created_by) REFERENCES core.people (firm_id, id));
CREATE TABLE core.matters (
  id uuid NOT NULL, firm_id uuid NOT NULL, client_id uuid NOT NULL, name text NOT NULL CHECK (name <> ''),
  kind text NOT NULL CHECK (kind IN ('litigation','due_diligence','contract','advisory')),
  opposing_party text NOT NULL DEFAULT '', court text NOT NULL DEFAULT '', case_number text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','closed','archived')),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), FOREIGN KEY (firm_id, client_id) REFERENCES core.clients (firm_id, id));
CREATE INDEX ON core.matters (firm_id, client_id);
CREATE TABLE core.matter_members (
  firm_id uuid NOT NULL, matter_id uuid NOT NULL, person_id uuid NOT NULL,
  role text NOT NULL CHECK (role IN ('owner','editor','viewer')),
  PRIMARY KEY (firm_id, matter_id, person_id),
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE,
  FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id));
CREATE TABLE core.ethical_walls (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(), firm_id uuid NOT NULL, person_id uuid NOT NULL,
  client_id uuid, matter_id uuid, reason text NOT NULL, created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(client_id, matter_id) = 1),
  FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id),
  FOREIGN KEY (firm_id, client_id) REFERENCES core.clients (firm_id, id),
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE);
CREATE INDEX ON core.ethical_walls (firm_id, person_id);

-- The final answer: membership minus walls. Everything else reads this.
CREATE TABLE core.matter_access (
  firm_id uuid NOT NULL, person_id uuid NOT NULL, matter_id uuid NOT NULL, role text NOT NULL,
  PRIMARY KEY (firm_id, person_id, matter_id),
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE);

CREATE TABLE core.audit_events (
  id bigint GENERATED ALWAYS AS IDENTITY, firm_id uuid NOT NULL, person_id uuid NOT NULL,
  matter_id uuid, action text NOT NULL, detail jsonb NOT NULL DEFAULT '{}', at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id, at)) PARTITION BY RANGE (at);
CREATE TABLE core.audit_events_default PARTITION OF core.audit_events DEFAULT;

-- +goose StatementBegin
CREATE FUNCTION core.refresh_access(p_firm uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  -- Serialise changes per person, so two edits cannot leave a stale answer.
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_person::text, 0));
  DELETE FROM core.matter_access WHERE firm_id = p_firm AND person_id = p_person;
  INSERT INTO core.matter_access (firm_id, person_id, matter_id, role)
  SELECT m.firm_id, m.person_id, m.matter_id, m.role
  FROM core.matter_members m
  JOIN core.matters p ON p.firm_id = m.firm_id AND p.id = m.matter_id
  JOIN core.people u ON u.firm_id = m.firm_id AND u.id = m.person_id AND u.active
  WHERE m.firm_id = p_firm AND m.person_id = p_person
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w
      WHERE w.firm_id = m.firm_id AND w.person_id = m.person_id
        AND (w.matter_id = p.id OR w.client_id = p.client_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_access_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF TG_OP <> 'INSERT' THEN PERFORM core.refresh_access(OLD.firm_id, OLD.person_id); END IF;
  IF TG_OP <> 'DELETE' THEN PERFORM core.refresh_access(NEW.firm_id, NEW.person_id); END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_person_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN PERFORM core.refresh_access(NEW.firm_id, NEW.id); RETURN NULL; END $$;
-- +goose StatementEnd
CREATE TRIGGER members_changed AFTER INSERT OR UPDATE OR DELETE ON core.matter_members
  FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER walls_changed AFTER INSERT OR UPDATE OR DELETE ON core.ethical_walls
  FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER person_active_changed AFTER UPDATE OF active ON core.people
  FOR EACH ROW EXECUTE FUNCTION core.refresh_person_trigger();

-- A client is visible through a matter you can open, or while it is still
-- empty to the person who added it. A wall on the client always hides it.
-- +goose StatementBegin
CREATE FUNCTION core.can_see_client(p_client uuid) RETURNS boolean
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
CREATE FUNCTION core.is_owner(p_matter uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me()
    AND matter_id = p_matter AND role = 'owner') $$;
-- +goose StatementEnd
-- "Example Traders Pvt. Ltd." and "EXAMPLE TRADERS" are the same party.
-- +goose StatementBegin
CREATE FUNCTION core.party_key(p text) RETURNS text LANGUAGE sql IMMUTABLE SET search_path = pg_catalog AS $$
  SELECT btrim(regexp_replace(regexp_replace(regexp_replace(lower(p), '[^[:alnum:]]+', ' ', 'g'),
    '\m(m s|private|pvt|limited|ltd|llp|the)\M', ' ', 'g'), ' +', ' ', 'g')) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.create_matter(p_id uuid, p_client uuid, p_name text, p_kind text,
  p_opposing text, p_court text, p_case text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE conflict boolean;
BEGIN
  IF NOT core.can_see_client(p_client) THEN RAISE EXCEPTION 'client not found' USING ERRCODE = 'P0002'; END IF;
  INSERT INTO core.matters (id, firm_id, client_id, name, kind, opposing_party, court, case_number)
  VALUES (p_id, core.my_firm(), p_client, p_name, p_kind, p_opposing, p_court, p_case);
  INSERT INTO core.matter_members VALUES (core.my_firm(), p_id, core.me(), 'owner');
  -- Checked across the whole firm, so it can only say "possible", never which client.
  conflict := core.party_key(p_opposing) <> '' AND EXISTS (SELECT 1 FROM core.clients
    WHERE firm_id = core.my_firm() AND id <> p_client AND core.party_key(name) = core.party_key(p_opposing));
  INSERT INTO core.audit_events (firm_id, person_id, matter_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_id, 'matter.created', jsonb_build_object('possible_conflict', conflict));
  RETURN conflict;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_member(p_matter uuid, p_person uuid, p_role text) RETURNS void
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
-- Firm admins add walls. They do not gain sight of the matter by doing so.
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

ALTER TABLE core.firms ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.people ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.clients ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.matters ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.matter_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.ethical_walls ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.matter_access ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.audit_events ENABLE ROW LEVEL SECURITY;

CREATE POLICY own_firm ON core.firms FOR SELECT USING (id = (SELECT core.my_firm()));
CREATE POLICY colleagues ON core.people FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY own_access ON core.matter_access FOR SELECT
  USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
CREATE POLICY visible ON core.matters FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matters.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matters.id));
CREATE POLICY visible ON core.matter_members FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matter_members.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matter_members.matter_id));
CREATE POLICY visible ON core.clients FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND core.can_see_client(id));
CREATE POLICY add_own ON core.clients FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()));
CREATE POLICY add_own ON core.audit_events FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
-- ethical_walls has no policy on purpose: nobody can list walls through the app role.

REVOKE ALL ON ALL FUNCTIONS IN SCHEMA core FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.can_see_client(uuid), core.is_owner(uuid),
  core.create_matter(uuid,uuid,text,text,text,text,text), core.set_member(uuid,uuid,text), core.add_wall(uuid,uuid,uuid,text) TO app_core;
GRANT SELECT ON core.firms, core.people, core.clients, core.matters, core.matter_members, core.matter_access TO app_core;
GRANT INSERT ON core.clients, core.audit_events TO app_core;

-- +goose Down
DROP TABLE core.audit_events, core.matter_access, core.ethical_walls, core.matter_members, core.matters, core.clients, core.people, core.firms CASCADE;
DROP FUNCTION core.add_wall, core.set_member, core.create_matter, core.party_key, core.is_owner, core.can_see_client, core.refresh_person_trigger, core.refresh_access_trigger, core.refresh_access, core.me, core.my_firm;
