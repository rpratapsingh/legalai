-- +goose Up
-- Who may see what. Application roles do not own these tables, so row rules
-- always apply to them. Access changes only through the functions below.

-- +goose StatementBegin
CREATE FUNCTION core.my_firm() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT current_setting('app.firm_id')::uuid $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.me() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT current_setting('app.user_id')::uuid $$;
-- +goose StatementEnd

CREATE TABLE core.firms (id uuid PRIMARY KEY, name text NOT NULL);
CREATE TABLE core.users (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, email text NOT NULL,
  is_admin boolean NOT NULL DEFAULT false, active boolean NOT NULL DEFAULT true,
  PRIMARY KEY (firm_id, id), UNIQUE (email));
CREATE TABLE core.clients (
  id uuid NOT NULL, firm_id uuid NOT NULL REFERENCES core.firms, name text NOT NULL CHECK (name <> ''),
  created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), FOREIGN KEY (firm_id, created_by) REFERENCES core.users (firm_id, id));
CREATE TABLE core.projects (
  id uuid NOT NULL, firm_id uuid NOT NULL, client_id uuid NOT NULL, name text NOT NULL CHECK (name <> ''),
  kind text NOT NULL CHECK (kind IN ('litigation','due_diligence','contract','advisory')),
  opposing_party text NOT NULL DEFAULT '', court text NOT NULL DEFAULT '', case_number text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','closed','archived')),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), FOREIGN KEY (firm_id, client_id) REFERENCES core.clients (firm_id, id));
CREATE INDEX ON core.projects (firm_id, client_id);
CREATE TABLE core.project_members (
  firm_id uuid NOT NULL, project_id uuid NOT NULL, user_id uuid NOT NULL,
  role text NOT NULL CHECK (role IN ('owner','editor','viewer')),
  PRIMARY KEY (firm_id, project_id, user_id),
  FOREIGN KEY (firm_id, project_id) REFERENCES core.projects (firm_id, id) ON DELETE CASCADE,
  FOREIGN KEY (firm_id, user_id) REFERENCES core.users (firm_id, id));
CREATE TABLE core.ethical_walls (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(), firm_id uuid NOT NULL, user_id uuid NOT NULL,
  client_id uuid, project_id uuid, reason text NOT NULL, created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(client_id, project_id) = 1),
  FOREIGN KEY (firm_id, user_id) REFERENCES core.users (firm_id, id),
  FOREIGN KEY (firm_id, client_id) REFERENCES core.clients (firm_id, id),
  FOREIGN KEY (firm_id, project_id) REFERENCES core.projects (firm_id, id) ON DELETE CASCADE);
CREATE INDEX ON core.ethical_walls (firm_id, user_id);

-- The final answer: membership minus walls. Everything else reads this.
CREATE TABLE core.project_access (
  firm_id uuid NOT NULL, user_id uuid NOT NULL, project_id uuid NOT NULL, role text NOT NULL,
  PRIMARY KEY (firm_id, user_id, project_id),
  FOREIGN KEY (firm_id, project_id) REFERENCES core.projects (firm_id, id) ON DELETE CASCADE);

CREATE TABLE core.audit_events (
  id bigint GENERATED ALWAYS AS IDENTITY, firm_id uuid NOT NULL, user_id uuid NOT NULL,
  project_id uuid, action text NOT NULL, detail jsonb NOT NULL DEFAULT '{}', at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id, at)) PARTITION BY RANGE (at);
CREATE TABLE core.audit_events_default PARTITION OF core.audit_events DEFAULT;

-- +goose StatementBegin
CREATE FUNCTION core.refresh_access(p_firm uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  -- Serialise changes per person, so two edits cannot leave a stale answer.
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_user::text, 0));
  DELETE FROM core.project_access WHERE firm_id = p_firm AND user_id = p_user;
  INSERT INTO core.project_access (firm_id, user_id, project_id, role)
  SELECT m.firm_id, m.user_id, m.project_id, m.role
  FROM core.project_members m
  JOIN core.projects p ON p.firm_id = m.firm_id AND p.id = m.project_id
  JOIN core.users u ON u.firm_id = m.firm_id AND u.id = m.user_id AND u.active
  WHERE m.firm_id = p_firm AND m.user_id = p_user
    AND NOT EXISTS (SELECT 1 FROM core.ethical_walls w
      WHERE w.firm_id = m.firm_id AND w.user_id = m.user_id
        AND (w.project_id = p.id OR w.client_id = p.client_id));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_access_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF TG_OP <> 'INSERT' THEN PERFORM core.refresh_access(OLD.firm_id, OLD.user_id); END IF;
  IF TG_OP <> 'DELETE' THEN PERFORM core.refresh_access(NEW.firm_id, NEW.user_id); END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.refresh_user_trigger() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN PERFORM core.refresh_access(NEW.firm_id, NEW.id); RETURN NULL; END $$;
-- +goose StatementEnd
CREATE TRIGGER members_changed AFTER INSERT OR UPDATE OR DELETE ON core.project_members
  FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER walls_changed AFTER INSERT OR UPDATE OR DELETE ON core.ethical_walls
  FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();
CREATE TRIGGER user_active_changed AFTER UPDATE OF active ON core.users
  FOR EACH ROW EXECUTE FUNCTION core.refresh_user_trigger();

-- A client is visible through a project you can open, or while it is still
-- empty to the person who added it. A wall on the client always hides it.
-- +goose StatementBegin
CREATE FUNCTION core.can_see_client(p_client uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT NOT EXISTS (SELECT 1 FROM core.ethical_walls w
      WHERE w.firm_id = core.my_firm() AND w.user_id = core.me() AND w.client_id = p_client)
    AND EXISTS (SELECT 1 FROM core.users u WHERE u.firm_id = core.my_firm() AND u.id = core.me() AND u.active)
    AND (EXISTS (SELECT 1 FROM core.project_access a JOIN core.projects p ON p.firm_id = a.firm_id AND p.id = a.project_id
          WHERE a.firm_id = core.my_firm() AND a.user_id = core.me() AND p.client_id = p_client)
      OR EXISTS (SELECT 1 FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = p_client AND c.created_by = core.me()
          AND NOT EXISTS (SELECT 1 FROM core.projects p WHERE p.firm_id = c.firm_id AND p.client_id = c.id)))
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.is_owner(p_project uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.project_access WHERE firm_id = core.my_firm() AND user_id = core.me()
    AND project_id = p_project AND role = 'owner') $$;
-- +goose StatementEnd
-- "Example Traders Pvt. Ltd." and "EXAMPLE TRADERS" are the same party.
-- +goose StatementBegin
CREATE FUNCTION core.party_key(p text) RETURNS text LANGUAGE sql IMMUTABLE SET search_path = pg_catalog AS $$
  SELECT btrim(regexp_replace(regexp_replace(regexp_replace(lower(p), '[^[:alnum:]]+', ' ', 'g'),
    '\m(m s|private|pvt|limited|ltd|llp|the)\M', ' ', 'g'), ' +', ' ', 'g')) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.create_project(p_id uuid, p_client uuid, p_name text, p_kind text,
  p_opposing text, p_court text, p_case text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE conflict boolean;
BEGIN
  IF NOT core.can_see_client(p_client) THEN RAISE EXCEPTION 'client not found' USING ERRCODE = 'P0002'; END IF;
  INSERT INTO core.projects (id, firm_id, client_id, name, kind, opposing_party, court, case_number)
  VALUES (p_id, core.my_firm(), p_client, p_name, p_kind, p_opposing, p_court, p_case);
  INSERT INTO core.project_members VALUES (core.my_firm(), p_id, core.me(), 'owner');
  -- Checked across the whole firm, so it can only say "possible", never which client.
  conflict := core.party_key(p_opposing) <> '' AND EXISTS (SELECT 1 FROM core.clients
    WHERE firm_id = core.my_firm() AND id <> p_client AND core.party_key(name) = core.party_key(p_opposing));
  INSERT INTO core.audit_events (firm_id, user_id, project_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_id, 'project.created', jsonb_build_object('possible_conflict', conflict));
  RETURN conflict;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_member(p_project uuid, p_user uuid, p_role text) RETURNS void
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
-- Firm admins add walls. They do not gain sight of the project by doing so.
-- +goose StatementBegin
CREATE FUNCTION core.add_wall(p_user uuid, p_client uuid, p_project uuid, p_reason text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.users WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
  INSERT INTO core.ethical_walls (firm_id, user_id, client_id, project_id, reason, created_by)
  VALUES (core.my_firm(), p_user, p_client, p_project, p_reason, core.me());
  INSERT INTO core.audit_events (firm_id, user_id, project_id, action, detail)
  VALUES (core.my_firm(), core.me(), p_project, 'wall.added', jsonb_build_object('user', p_user, 'client', p_client));
END $$;
-- +goose StatementEnd

ALTER TABLE core.firms ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.clients ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.project_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.ethical_walls ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.project_access ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.audit_events ENABLE ROW LEVEL SECURITY;

CREATE POLICY own_firm ON core.firms FOR SELECT USING (id = (SELECT core.my_firm()));
CREATE POLICY colleagues ON core.users FOR SELECT USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY own_access ON core.project_access FOR SELECT
  USING (firm_id = (SELECT core.my_firm()) AND user_id = (SELECT core.me()));
CREATE POLICY visible ON core.projects FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = projects.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = projects.id));
CREATE POLICY visible ON core.project_members FOR SELECT USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = project_members.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = project_members.project_id));
CREATE POLICY visible ON core.clients FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND core.can_see_client(id));
CREATE POLICY add_own ON core.clients FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()));
CREATE POLICY add_own ON core.audit_events FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND user_id = (SELECT core.me()));
-- ethical_walls has no policy on purpose: nobody can list walls through the app role.

REVOKE ALL ON ALL FUNCTIONS IN SCHEMA core FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.can_see_client(uuid), core.is_owner(uuid),
  core.create_project(uuid,uuid,text,text,text,text,text), core.set_member(uuid,uuid,text), core.add_wall(uuid,uuid,uuid,text) TO app_core;
GRANT SELECT ON core.firms, core.users, core.clients, core.projects, core.project_members, core.project_access TO app_core;
GRANT INSERT ON core.clients, core.audit_events TO app_core;

-- +goose Down
DROP TABLE core.audit_events, core.project_access, core.ethical_walls, core.project_members, core.projects, core.clients, core.users, core.firms CASCADE;
DROP FUNCTION core.add_wall, core.set_member, core.create_project, core.party_key, core.is_owner, core.can_see_client, core.refresh_user_trigger, core.refresh_access_trigger, core.refresh_access, core.me, core.my_firm;
