-- +goose Up
-- The core schema. Functions come first, then each table with its keys,
-- indexes, row rules, triggers and grants, in the order they need each other.
-- The schema itself and the roles are made in infra/local/postgres/01-roles.sql.
-- A change to the schema is a new file after this one.

-- +goose StatementBegin
SET LOCAL check_function_bodies = off;

-- The schema
GRANT USAGE ON SCHEMA core TO app_core;
GRANT USAGE ON SCHEMA core TO app_research;
GRANT USAGE ON SCHEMA core TO app_search;
GRANT USAGE ON SCHEMA core TO app_agents;
GRANT USAGE ON SCHEMA core TO app_modelgw;
GRANT USAGE ON SCHEMA core TO core_usage;
GRANT USAGE ON SCHEMA core TO core_sync;
GRANT USAGE ON SCHEMA core TO core_erase;
GRANT USAGE ON SCHEMA core TO agents_erase;
GRANT USAGE ON SCHEMA core TO research_erase;
GRANT USAGE ON SCHEMA core TO search_erase;
GRANT USAGE ON SCHEMA core TO modelgw_erase;

-- core.addin_identity()
CREATE FUNCTION core.addin_identity(p_key bytea) RETURNS TABLE(firm uuid, person uuid)
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT s.firm, s.person FROM core.addin_keys k CROSS JOIN LATERAL core.session_identity(k.token_hash) s WHERE k.key_hash = p_key AND NOT s.reviewer $$;

REVOKE ALL ON FUNCTION core.addin_identity(p_key bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.addin_identity(p_key bytea) TO app_core;

-- core.against_me()
CREATE FUNCTION core.against_me(p_person uuid, p_group uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT coalesce(p_person = core.me(), false) OR EXISTS (SELECT 1 FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = p_group AND person_id = core.me()) $$;

REVOKE ALL ON FUNCTION core.against_me(p_person uuid, p_group uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.against_me(p_person uuid, p_group uuid) TO app_core;

-- core.am_admin()
CREATE FUNCTION core.am_admin() RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) $$;

REVOKE ALL ON FUNCTION core.am_admin() FROM PUBLIC;
GRANT ALL ON FUNCTION core.am_admin() TO app_core;

-- core.can_edit()
CREATE FUNCTION core.can_edit(p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.matter_access a JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id
    WHERE a.firm_id = core.my_firm() AND a.person_id = core.me() AND a.matter_id = p_matter
      AND a.role IN ('owner','editor') AND p.status = 'active') $$;

REVOKE ALL ON FUNCTION core.can_edit(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.can_edit(p_matter uuid) TO app_research;
GRANT ALL ON FUNCTION core.can_edit(p_matter uuid) TO app_core;
GRANT ALL ON FUNCTION core.can_edit(p_matter uuid) TO app_search;
GRANT ALL ON FUNCTION core.can_edit(p_matter uuid) TO app_agents;

-- core.can_see_client()
CREATE FUNCTION core.can_see_client(p_client uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT NOT core.walled(core.my_firm(), core.me(), p_client, NULL)
    AND EXISTS (SELECT 1 FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = core.me() AND u.active)
    AND (EXISTS (SELECT 1 FROM core.matter_access a JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id
          WHERE a.firm_id = core.my_firm() AND a.person_id = core.me() AND p.client_id = p_client)
      OR EXISTS (SELECT 1 FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = p_client AND c.created_by = core.me()
          AND NOT EXISTS (SELECT 1 FROM core.matters p WHERE p.firm_id = c.firm_id AND p.client_id = c.id)))
$$;

REVOKE ALL ON FUNCTION core.can_see_client(p_client uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.can_see_client(p_client uuid) TO app_core;

-- core.claim_password_try()
CREATE FUNCTION core.claim_password_try(p_matter uuid, p_file uuid) RETURNS TABLE(tries_left integer, wait_minutes integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  RETURN QUERY UPDATE core.files d SET
    password_tries = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN LEAST(d.password_tries + 1, 6) ELSE 1 END,
    password_tries_from = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN d.password_tries_from ELSE now() END
  WHERE d.firm_id = core.my_firm() AND d.matter_id = p_matter AND d.id = p_file AND d.status = 'needs_password' AND core.can_edit(d.matter_id)
  RETURNING 5 - d.password_tries, GREATEST(1, ceil(extract(epoch FROM d.password_tries_from + interval '15 minutes' - now()) / 60))::int;
  IF NOT FOUND THEN RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002'; END IF;
END $$;

REVOKE ALL ON FUNCTION core.claim_password_try(p_matter uuid, p_file uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.claim_password_try(p_matter uuid, p_file uuid) TO app_core;

-- core.end_addin()
CREATE FUNCTION core.end_addin(p_key bytea) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$ DELETE FROM core.addin_keys WHERE key_hash = p_key $$;

REVOKE ALL ON FUNCTION core.end_addin(p_key bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.end_addin(p_key bytea) TO app_core;

-- core.end_session()
CREATE FUNCTION core.end_session(p_hash bytea) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  WITH s AS (DELETE FROM core.sessions WHERE token_hash = p_hash RETURNING firm_id, person_id)
  INSERT INTO core.activity (firm_id, person_id, action) SELECT firm_id, person_id, 'session.ended' FROM s $$;

REVOKE ALL ON FUNCTION core.end_session(p_hash bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.end_session(p_hash bytea) TO app_core;

-- core.erasing()
CREATE FUNCTION core.erasing(p_id uuid) RETURNS TABLE(firm uuid, matter uuid, file uuid)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT firm_id, matter_id, file_id FROM core.deletions WHERE id = p_id AND state = 'erasing' $$;

REVOKE ALL ON FUNCTION core.erasing(p_id uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.erasing(p_id uuid) TO core_erase;
GRANT ALL ON FUNCTION core.erasing(p_id uuid) TO agents_erase;
GRANT ALL ON FUNCTION core.erasing(p_id uuid) TO research_erase;
GRANT ALL ON FUNCTION core.erasing(p_id uuid) TO search_erase;
GRANT ALL ON FUNCTION core.erasing(p_id uuid) TO modelgw_erase;

-- core.erasing_in()
CREATE FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p_firm AND matter_id = p_matter AND state = 'erasing') $$;

REVOKE ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) TO core_erase;
GRANT ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) TO agents_erase;
GRANT ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) TO research_erase;
GRANT ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) TO search_erase;
GRANT ALL ON FUNCTION core.erasing_in(p_firm uuid, p_matter uuid) TO modelgw_erase;

-- core.file_fingerprint()
CREATE FUNCTION core.file_fingerprint(p_file uuid, p_fingerprint bytea) RETURNS TABLE(same_as uuid)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE
  f core.files;
  original uuid;
BEGIN
  SELECT * INTO f FROM core.files d WHERE d.firm_id = core.my_firm() AND d.id = p_file AND core.can_edit(d.matter_id) FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
  IF f.status = 'duplicate' THEN
    RETURN QUERY SELECT f.same_as;
    RETURN;
  END IF;
  IF f.fingerprint IS NOT NULL THEN
    RETURN;
  END IF;
  -- Two copies checked at the same moment: the second waits here and finds the first.
  PERFORM pg_advisory_xact_lock(hashtextextended(f.firm_id::text || f.matter_id::text || encode(p_fingerprint, 'hex'), 0));
  SELECT d.id INTO original FROM core.files d
  WHERE d.firm_id = f.firm_id AND d.matter_id = f.matter_id AND d.fingerprint = p_fingerprint AND d.id <> f.id
    AND d.status NOT IN ('failed','duplicate') AND d.id <> ALL (core.trashed_files())
  ORDER BY d.created_at, d.id LIMIT 1;
  UPDATE core.files d SET fingerprint = p_fingerprint,
    status = CASE WHEN original IS NULL THEN d.status ELSE 'duplicate' END, same_as = original
  WHERE d.firm_id = f.firm_id AND d.id = f.id;
  IF original IS NOT NULL THEN
    RETURN QUERY SELECT original;
  END IF;
END $$;

REVOKE ALL ON FUNCTION core.file_fingerprint(p_file uuid, p_fingerprint bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.file_fingerprint(p_file uuid, p_fingerprint bytea) TO app_core;

-- core.file_job()
CREATE FUNCTION core.file_job(p_file uuid) RETURNS TABLE(firm uuid, person uuid, matter uuid, file_name text, size bigint)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT firm_id, COALESCE(unlocked_by, uploaded_by), matter_id, name, bytes FROM core.files
  WHERE id = p_file AND status NOT IN ('ready','failed','needs_password') $$;

REVOKE ALL ON FUNCTION core.file_job(p_file uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.file_job(p_file uuid) TO app_core;

-- core.file_progress()
CREATE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed','duplicate') AND core.can_edit(d.matter_id);
  IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status IN (p_status, 'duplicate')) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;

REVOKE ALL ON FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) FROM PUBLIC;
GRANT ALL ON FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) TO app_core;

-- core.file_trash()
CREATE FUNCTION core.file_trash(p_matter uuid) RETURNS TABLE(file uuid, name text, who text, trashed_at timestamp with time zone, erase_after timestamp with time zone)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT d.file_id, f.name, coalesce(nullif(u.name, ''), u.email), d.asked_at, d.erase_after FROM core.deletions d
    JOIN core.files f ON f.firm_id = d.firm_id AND f.id = d.file_id JOIN core.people u ON u.firm_id = d.firm_id AND u.id = d.asked_by
    WHERE d.firm_id = core.my_firm() AND d.matter_id = p_matter AND d.state = 'trash' AND EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = p_matter)
    ORDER BY d.asked_at DESC $$;

REVOKE ALL ON FUNCTION core.file_trash(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.file_trash(p_matter uuid) TO app_core;

-- core.fill_deletion()
CREATE FUNCTION core.fill_deletion() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE m record;
BEGIN
  SELECT p.client_id, p.name, c.name AS client INTO m
  FROM core.matters p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id WHERE p.firm_id = NEW.firm_id AND p.id = NEW.matter_id;
  IF FOUND THEN NEW.client_id := m.client_id; NEW.matter := m.name; NEW.client := m.client; END IF;
  IF NEW.state = 'trash' AND NEW.file_id IS NOT NULL THEN
    NEW.erase_after := now() + (SELECT make_interval(days => trash_days) FROM core.firms WHERE id = NEW.firm_id);
  END IF;
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION core.fill_deletion() FROM PUBLIC;

-- core.fill_hold()
CREATE FUNCTION core.fill_hold() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

REVOKE ALL ON FUNCTION core.fill_hold() FROM PUBLIC;

-- core.give_owner()
CREATE FUNCTION core.give_owner(p_matter uuid, p_person uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

REVOKE ALL ON FUNCTION core.give_owner(p_matter uuid, p_person uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.give_owner(p_matter uuid, p_person uuid) TO app_core;

-- core.held()
CREATE FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.legal_holds WHERE firm_id = p_firm AND lifted_at IS NULL AND (client_id = p_client OR matter_id = p_matter)) $$;

REVOKE ALL ON FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) TO app_core;
GRANT ALL ON FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) TO core_erase;

-- core.hidden_from_me()
CREATE FUNCTION core.hidden_from_me(p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT core.walled(core.my_firm(), core.me(), coalesce(p_client, (SELECT client_id FROM core.matters WHERE firm_id = core.my_firm() AND id = p_matter)), p_matter) $$;

REVOKE ALL ON FUNCTION core.hidden_from_me(p_client uuid, p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.hidden_from_me(p_client uuid, p_matter uuid) TO app_core;

-- core.in_trash()
CREATE FUNCTION core.in_trash(p_firm uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p_firm AND matter_id = p_matter AND file_id IS NULL AND state IN ('trash','erasing')) $$;

REVOKE ALL ON FUNCTION core.in_trash(p_firm uuid, p_matter uuid) FROM PUBLIC;

-- core.is_library_approver()
CREATE FUNCTION core.is_library_approver() RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active AND is_library_approver) $$;

REVOKE ALL ON FUNCTION core.is_library_approver() FROM PUBLIC;
GRANT ALL ON FUNCTION core.is_library_approver() TO app_core;

-- core.is_member()
CREATE FUNCTION core.is_member() RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active AND NOT is_reviewer) $$;

REVOKE ALL ON FUNCTION core.is_member() FROM PUBLIC;
GRANT ALL ON FUNCTION core.is_member() TO app_core;

-- core.is_owner()
CREATE FUNCTION core.is_owner(p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me()
    AND matter_id = p_matter AND role = 'owner') $$;

REVOKE ALL ON FUNCTION core.is_owner(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.is_owner(p_matter uuid) TO app_core;

-- core.keep_an_admin()
CREATE FUNCTION core.keep_an_admin() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF current_user = 'app_core' AND NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = NEW.firm_id AND is_admin AND active) THEN
    RAISE EXCEPTION 'a firm needs an admin' USING ERRCODE = '23514'; END IF;
  RETURN NULL;
END $$;

-- core.keep_control_rules()
CREATE FUNCTION core.keep_control_rules() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

-- core.keep_deletion_rules()
CREATE FUNCTION core.keep_deletion_rules() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF current_user <> 'app_core' THEN RETURN NEW; END IF; -- erasing, migrations and tests
  IF TG_OP = 'INSERT' THEN
    IF NEW.asked_by <> core.me() THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
    IF core.held(NEW.firm_id, NEW.client_id, NEW.matter_id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
    IF NEW.file_id IS NOT NULL AND NEW.state = 'trash' AND core.can_edit(NEW.matter_id)
       AND EXISTS (SELECT 1 FROM core.files f WHERE f.firm_id = NEW.firm_id AND f.matter_id = NEW.matter_id AND f.id = NEW.file_id) THEN RETURN NEW; END IF;
    IF NEW.file_id IS NULL AND NEW.state = 'asked' AND core.is_owner(NEW.matter_id) THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
  IF NEW.file_id IS NOT NULL THEN
    IF OLD.state = 'trash' AND NEW.state = 'restored' AND core.can_edit(NEW.matter_id) THEN RETURN NEW; END IF;
  ELSIF OLD.state = 'asked' AND NEW.state = 'withdrawn' AND core.is_owner(NEW.matter_id) THEN RETURN NEW;
  ELSIF OLD.state = 'asked' AND NEW.state IN ('trash', 'refused') AND core.am_admin() AND NEW.decided_by = core.me()
      AND NOT core.hidden_from_me(NEW.client_id, NEW.matter_id) THEN
    IF NEW.state = 'trash' AND core.held(NEW.firm_id, NEW.client_id, NEW.matter_id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
    RETURN NEW;
  ELSIF OLD.state = 'trash' AND NEW.state = 'restored' AND core.owns_in_trash(NEW.matter_id) THEN RETURN NEW;
  END IF;
  RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
END $$;

-- core.keep_erasing_rules()
CREATE FUNCTION core.keep_erasing_rules() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF current_user <> 'core_erase' THEN RETURN NEW; END IF;
  IF OLD.state = 'trash' AND NEW.state = 'erasing' AND NEW.counts = OLD.counts AND OLD.erase_after <= now() AND NOT core.held(OLD.firm_id, OLD.client_id, OLD.matter_id) THEN RETURN NEW; END IF;
  IF OLD.state = 'erasing' AND NEW.state = 'erasing' AND OLD.counts = '{}' THEN RETURN NEW; END IF;
  IF OLD.state = 'erasing' AND NEW.state = 'erased' THEN NEW.erased_at := now(); RETURN NEW; END IF;
  -- A file in the trash goes with its matter.
  IF OLD.state = 'trash' AND NEW.state = 'restored' AND OLD.file_id IS NOT NULL
     AND EXISTS (SELECT 1 FROM core.deletions d WHERE d.firm_id = OLD.firm_id AND d.matter_id = OLD.matter_id AND d.file_id IS NULL AND d.state = 'erasing') THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
END $$;

-- core.keep_library_rules()
CREATE FUNCTION core.keep_library_rules() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF current_user <> 'app_core' THEN RETURN NEW; END IF; -- migrations, seeds and erasing
  IF TG_TABLE_NAME = 'library_versions' THEN
    IF NEW.state = 'withdrawn' AND OLD.made_by = core.me() THEN RETURN NEW; END IF;
    IF NEW.state IN ('approved', 'refused') AND NEW.decided_by = core.me() AND core.is_library_approver() THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
  IF (NEW.live_version, NEW.retired_at) IS DISTINCT FROM (OLD.live_version, OLD.retired_at) AND NOT core.is_library_approver() THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
  IF NEW.live_version IS DISTINCT FROM OLD.live_version AND NOT EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = NEW.id AND v.id = NEW.live_version AND v.state = 'approved'
      AND v.number >= coalesce((SELECT o.number FROM core.library_versions o WHERE o.id = OLD.live_version), 0)) THEN
    RAISE EXCEPTION 'only the newest approved version' USING ERRCODE = '23514'; END IF;
  IF NEW.retired_at IS NOT NULL AND NEW.live_version IS NULL THEN RAISE EXCEPTION 'nothing to retire' USING ERRCODE = '23514'; END IF;
  IF NEW.owner_id IS DISTINCT FROM OLD.owner_id THEN
    IF NOT (OLD.owner_id = core.me() OR core.is_library_approver()) THEN RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501'; END IF;
    IF NOT EXISTS (SELECT 1 FROM core.people p WHERE p.firm_id = NEW.firm_id AND p.id = NEW.owner_id AND p.active AND NOT p.is_reviewer) THEN
      RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
  END IF;
  RETURN NEW;
END $$;

-- core.keep_lifted_walls()
CREATE FUNCTION core.keep_lifted_walls() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  UPDATE core.ethical_walls SET group_id = NULL, old_group = OLD.id WHERE firm_id = OLD.firm_id AND group_id = OLD.id AND lifted_at IS NOT NULL;
  RETURN OLD;
END $$;

REVOKE ALL ON FUNCTION core.keep_lifted_walls() FROM PUBLIC;

-- core.keep_log()
CREATE FUNCTION core.keep_log() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog'
    AS $$
BEGIN RAISE EXCEPTION 'the activity log cannot be changed' USING ERRCODE = '42501'; END $$;

REVOKE ALL ON FUNCTION core.keep_log() FROM PUBLIC;

-- core.keep_reviewers_apart()
CREATE FUNCTION core.keep_reviewers_apart() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF TG_TABLE_NAME = 'matter_members' THEN
    IF EXISTS (SELECT 1 FROM core.people WHERE firm_id = NEW.firm_id AND id = NEW.person_id AND is_reviewer) THEN
      RAISE EXCEPTION 'a reviewer cannot join a matter' USING ERRCODE = '23514';
    END IF;
  ELSIF NEW.is_reviewer AND EXISTS (SELECT 1 FROM core.matter_members WHERE firm_id = NEW.firm_id AND person_id = NEW.id) THEN
    RAISE EXCEPTION 'a member of a matter cannot be a reviewer' USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION core.keep_reviewers_apart() FROM PUBLIC;

-- core.keep_sync_rules()
CREATE FUNCTION core.keep_sync_rules() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF current_user = 'core_sync' AND NEW.is_admin AND NOT OLD.is_admin THEN RAISE EXCEPTION 'user sync does not make admins' USING ERRCODE = '42501'; END IF;
  RETURN NEW;
END $$;

-- core.keep_synced()
CREATE FUNCTION core.keep_synced() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE g uuid;
BEGIN
  IF TG_TABLE_NAME = 'groups' THEN g := coalesce(OLD.id, NEW.id); ELSE g := coalesce(OLD.group_id, NEW.group_id); END IF;
  IF EXISTS (SELECT 1 FROM core.groups WHERE firm_id = coalesce(OLD.firm_id, NEW.firm_id) AND id = g AND synced)
     AND NOT (current_user = 'core_sync' AND core.sync_key_ok()) THEN
    RAISE EXCEPTION 'the directory keeps this group' USING ERRCODE = '23514'; END IF;
  RETURN coalesce(NEW, OLD);
END $$;

REVOKE ALL ON FUNCTION core.keep_synced() FROM PUBLIC;

-- core.keep_version()
CREATE FUNCTION core.keep_version() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog'
    AS $$
BEGIN
  IF OLD.state <> 'suggested' OR (OLD.id, OLD.firm_id, OLD.item_id, OLD.number, OLD.title, OLD.about, OLD.body, OLD.from_matter, OLD.made_by, OLD.made_at)
      IS DISTINCT FROM (NEW.id, NEW.firm_id, NEW.item_id, NEW.number, NEW.title, NEW.about, NEW.body, NEW.from_matter, NEW.made_by, NEW.made_at) THEN
    RAISE EXCEPTION 'a version cannot be changed' USING ERRCODE = '23514'; END IF;
  RETURN NEW;
END $$;

REVOKE ALL ON FUNCTION core.keep_version() FROM PUBLIC;

-- core.kept_out()
CREATE FUNCTION core.kept_out(p_matter uuid) RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT u.id FROM core.people u WHERE core.is_owner(p_matter) AND u.firm_id = core.my_firm() AND u.active
    AND (EXISTS (SELECT 1 FROM core.matter_members m WHERE m.firm_id = u.firm_id AND m.person_id = u.id AND m.matter_id = p_matter)
      OR EXISTS (SELECT 1 FROM core.matter_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = u.firm_id AND g.matter_id = p_matter AND m.person_id = u.id))
    AND NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = u.firm_id AND a.person_id = u.id AND a.matter_id = p_matter) $$;

REVOKE ALL ON FUNCTION core.kept_out(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.kept_out(p_matter uuid) TO app_core;

-- core.lock_for_change()
CREATE FUNCTION core.lock_for_change(p_matter uuid) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT NULL::void FROM core.lock_matter(core.my_firm(), p_matter) $$;


SET default_tablespace = '';

SET default_table_access_method = heap;

REVOKE ALL ON FUNCTION core.lock_for_change(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.lock_for_change(p_matter uuid) TO app_core;
GRANT ALL ON FUNCTION core.lock_for_change(p_matter uuid) TO core_erase;

-- core.login_fits()
CREATE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$ SELECT core.login_fits(p_firm, p_email, p_provider, '') $$;

CREATE FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text, p_proof text) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT CASE
    WHEN d.own IS NULL AND EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = p_firm) THEN false
    WHEN d.own <> 'main' THEN p_provider = d.own
    WHEN p_provider IN ('microsoft','google') THEN EXISTS (SELECT 1 FROM core.firm_ways WHERE firm_id = p_firm AND way = p_provider AND proof = lower(p_proof))
    ELSE EXISTS (SELECT 1 FROM core.firms WHERE id = p_firm AND password_login AND p_provider = CASE WHEN password_code THEN 'code' ELSE 'main' END) END
  FROM (SELECT (SELECT provider FROM core.firm_logins WHERE firm_id = p_firm AND domain = split_part(lower(p_email), '@', 2)) AS own) d $$;

REVOKE ALL ON FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text) FROM PUBLIC;

REVOKE ALL ON FUNCTION core.login_fits(p_firm uuid, p_email text, p_provider text, p_proof text) FROM PUBLIC;

-- core.login_for_address()
CREATE FUNCTION core.login_for_address(p_email text) RETURNS text
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT coalesce((SELECT nullif(provider, 'main') FROM core.firm_logins WHERE domain = split_part(lower(p_email), '@', 2)),
    (SELECT 'code' FROM core.people u JOIN core.firms f ON f.id = u.firm_id WHERE lower(u.email) = lower(p_email) AND f.password_login AND f.password_code), 'main') $$;

REVOKE ALL ON FUNCTION core.login_for_address(p_email text) FROM PUBLIC;
GRANT ALL ON FUNCTION core.login_for_address(p_email text) TO app_core;

-- core.may_suggest()
CREATE FUNCTION core.may_suggest(p_item uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT core.is_member() AND EXISTS (SELECT 1 FROM core.library_items i WHERE i.firm_id = core.my_firm() AND i.id = p_item AND (
    i.live_version IS NOT NULL OR core.is_library_approver()
    OR EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = i.id AND v.made_by = core.me())
    OR (i.owner_id = core.me() AND NOT EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = i.id)))) $$;

REVOKE ALL ON FUNCTION core.may_suggest(p_item uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.may_suggest(p_item uuid) TO app_core;

-- core.me()
CREATE FUNCTION core.me() RETURNS uuid
    LANGUAGE sql STABLE
    AS $$ SELECT current_setting('app.person_id')::uuid $$;

REVOKE ALL ON FUNCTION core.me() FROM PUBLIC;
GRANT ALL ON FUNCTION core.me() TO app_core;
GRANT ALL ON FUNCTION core.me() TO app_research;
GRANT ALL ON FUNCTION core.me() TO app_search;
GRANT ALL ON FUNCTION core.me() TO app_agents;
GRANT ALL ON FUNCTION core.me() TO app_modelgw;
GRANT ALL ON FUNCTION core.me() TO core_sync;

-- core.must_be_admin()
CREATE FUNCTION core.must_be_admin() RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND is_admin AND active) THEN
    RAISE EXCEPTION 'not allowed' USING ERRCODE = '42501';
  END IF;
END $$;

REVOKE ALL ON FUNCTION core.must_be_admin() FROM PUBLIC;
GRANT ALL ON FUNCTION core.must_be_admin() TO app_core;

-- core.my_firm()
CREATE FUNCTION core.my_firm() RETURNS uuid
    LANGUAGE sql STABLE
    AS $$ SELECT current_setting('app.firm_id')::uuid $$;

REVOKE ALL ON FUNCTION core.my_firm() FROM PUBLIC;
GRANT ALL ON FUNCTION core.my_firm() TO app_core;
GRANT ALL ON FUNCTION core.my_firm() TO app_research;
GRANT ALL ON FUNCTION core.my_firm() TO app_search;
GRANT ALL ON FUNCTION core.my_firm() TO app_agents;
GRANT ALL ON FUNCTION core.my_firm() TO app_modelgw;
GRANT ALL ON FUNCTION core.my_firm() TO core_sync;
GRANT ALL ON FUNCTION core.my_firm() TO core_erase;

-- core.needs_owner()
CREATE FUNCTION core.needs_owner(p_matter uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND matter_id = p_matter AND role = 'owner') THEN
    RAISE EXCEPTION 'a matter needs an owner' USING ERRCODE = '23514';
  END IF;
END $$;

REVOKE ALL ON FUNCTION core.needs_owner(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.needs_owner(p_matter uuid) TO app_core;

-- core.note_change()
CREATE FUNCTION core.note_change(p_matter uuid, p_action text, p_detail jsonb) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail) VALUES (core.my_firm(), core.me(), p_matter, p_action, p_detail) $$;

REVOKE ALL ON FUNCTION core.note_change(p_matter uuid, p_action text, p_detail jsonb) FROM PUBLIC;

-- core.only_ids()
CREATE FUNCTION core.only_ids(p jsonb) RETURNS boolean
    LANGUAGE sql IMMUTABLE
    SET search_path TO 'pg_catalog'
    AS $_$
  SELECT NOT EXISTS (SELECT 1 FROM jsonb_path_query(p, 'strict $.**') v WHERE jsonb_typeof(v) = 'string' AND (v #>> '{}') !~ '^[a-z0-9_-]{0,40}$') $_$;

REVOKE ALL ON FUNCTION core.only_ids(p jsonb) FROM PUBLIC;
GRANT ALL ON FUNCTION core.only_ids(p jsonb) TO app_core;
GRANT ALL ON FUNCTION core.only_ids(p jsonb) TO core_sync;
GRANT ALL ON FUNCTION core.only_ids(p jsonb) TO core_erase;

-- core.open_work()
CREATE FUNCTION core.open_work(p_work uuid) RETURNS TABLE(firm uuid, person uuid, matter uuid)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT firm_id, started_by, matter_id FROM core.work WHERE id = p_work AND NOT ended AND expires_at > now() $$;

REVOKE ALL ON FUNCTION core.open_work(p_work uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.open_work(p_work uuid) TO app_core;

-- core.own_new_matter()
CREATE FUNCTION core.own_new_matter() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  -- Only for a person; migrations, seeds and tests add matters with no one signed in.
  IF nullif(current_setting('app.person_id', true), '') IS NOT NULL THEN
    INSERT INTO core.matter_members VALUES (NEW.firm_id, NEW.id, core.me(), 'owner') ON CONFLICT DO NOTHING;
  END IF;
  RETURN NULL;
END $$;

REVOKE ALL ON FUNCTION core.own_new_matter() FROM PUBLIC;

-- core.owns_in_trash()
CREATE FUNCTION core.owns_in_trash(p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT core.in_trash(core.my_firm(), p_matter) AND EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active) AND NOT core.hidden_from_me(NULL, p_matter)
    AND (EXISTS (SELECT 1 FROM core.matter_members WHERE firm_id = core.my_firm() AND matter_id = p_matter AND person_id = core.me() AND role = 'owner')
      OR EXISTS (SELECT 1 FROM core.matter_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = core.my_firm() AND g.matter_id = p_matter AND g.role = 'owner' AND m.person_id = core.me())) $$;

REVOKE ALL ON FUNCTION core.owns_in_trash(p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.owns_in_trash(p_matter uuid) TO app_core;

-- core.party_key()
CREATE FUNCTION core.party_key(p text) RETURNS text
    LANGUAGE sql IMMUTABLE
    SET search_path TO 'pg_catalog'
    AS $$
  SELECT btrim(regexp_replace(regexp_replace(regexp_replace(lower(p), '[^[:alnum:]]+', ' ', 'g'),
    '\m(m s|private|pvt|limited|ltd|llp|the)\M', ' ', 'g'), ' +', ' ', 'g')) $$;

REVOKE ALL ON FUNCTION core.party_key(p text) FROM PUBLIC;

-- core.possible_conflict()
CREATE FUNCTION core.possible_conflict(p_client uuid, p_opposing text) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT core.party_key(p_opposing) <> '' AND EXISTS (SELECT 1 FROM core.clients
    WHERE firm_id = core.my_firm() AND id <> p_client AND core.party_key(name) = core.party_key(p_opposing)) $$;

REVOKE ALL ON FUNCTION core.possible_conflict(p_client uuid, p_opposing text) FROM PUBLIC;
GRANT ALL ON FUNCTION core.possible_conflict(p_client uuid, p_opposing text) TO app_core;

-- core.read_log()
CREATE FUNCTION core.read_log(p_owner boolean, p_matter uuid, p_person uuid, p_kinds text[], p_from timestamp with time zone, p_to timestamp with time zone, p_before bigint, p_limit integer) RETURNS TABLE(id bigint, at timestamp with time zone, who text, action text, matter text, client text, restricted boolean, about text, detail jsonb)
    LANGUAGE plpgsql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
#variable_conflict use_column
BEGIN
  IF NOT p_owner THEN PERFORM core.must_be_admin();
  ELSIF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  RETURN QUERY
  SELECT e.id, e.at, coalesce(nullif(w.name, ''), w.email), e.action,
    CASE WHEN h.hidden THEN NULL ELSE p.name END, CASE WHEN h.hidden THEN NULL ELSE c.name END, h.hidden,
    CASE WHEN h.hidden THEN NULL ELSE coalesce(nullif(u.name, ''), u.email, g.name) END,
    CASE WHEN h.hidden THEN '{}' ELSE e.detail || jsonb_build_object('gone', e.matter_id IS NOT NULL AND p.id IS NULL) END
  FROM core.activity e
  LEFT JOIN core.people w ON w.firm_id = e.firm_id AND w.id = e.person_id
  LEFT JOIN core.matters p ON p.firm_id = e.firm_id AND p.id = e.matter_id
  LEFT JOIN core.clients c ON c.firm_id = e.firm_id AND c.id = coalesce(p.client_id, (e.detail->>'client')::uuid)
  LEFT JOIN core.people u ON u.firm_id = e.firm_id AND u.id = (e.detail->>'person')::uuid
  LEFT JOIN core.groups g ON g.firm_id = e.firm_id AND g.id = (e.detail->>'group')::uuid
  CROSS JOIN LATERAL (SELECT NOT p_owner AND core.walled(e.firm_id, core.me(), c.id, e.matter_id) AS hidden) h
  WHERE e.firm_id = core.my_firm() AND (p_before IS NULL OR e.id < p_before)
    AND (p_person IS NULL OR e.person_id = p_person) AND (p_kinds IS NULL OR split_part(e.action, '.', 1) = ANY (p_kinds) OR e.action = ANY (p_kinds))
    AND (p_from IS NULL OR e.at >= p_from) AND (p_to IS NULL OR e.at < p_to)
    AND (p_matter IS NULL OR e.matter_id = p_matter AND NOT h.hidden)
    AND NOT (e.action LIKE 'wall.%' AND (p_owner OR core.against_me((e.detail->>'person')::uuid, (e.detail->>'group')::uuid)))
  ORDER BY e.id DESC LIMIT least(p_limit, 20001);
END $$;

REVOKE ALL ON FUNCTION core.read_log(p_owner boolean, p_matter uuid, p_person uuid, p_kinds text[], p_from timestamp with time zone, p_to timestamp with time zone, p_before bigint, p_limit integer) FROM PUBLIC;
GRANT ALL ON FUNCTION core.read_log(p_owner boolean, p_matter uuid, p_person uuid, p_kinds text[], p_from timestamp with time zone, p_to timestamp with time zone, p_before bigint, p_limit integer) TO app_core;

-- core.refresh_access()
CREATE FUNCTION core.refresh_access(p_firm uuid, p_person uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

REVOKE ALL ON FUNCTION core.refresh_access(p_firm uuid, p_person uuid) FROM PUBLIC;

-- core.refresh_access_for()
CREATE FUNCTION core.refresh_access_for(p_firm uuid, p_people uuid[], p_matters uuid[]) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

REVOKE ALL ON FUNCTION core.refresh_access_for(p_firm uuid, p_people uuid[], p_matters uuid[]) FROM PUBLIC;

-- core.refresh_access_trigger()
CREATE FUNCTION core.refresh_access_trigger() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  IF TG_OP <> 'INSERT' THEN PERFORM core.refresh_access(OLD.firm_id, OLD.person_id); END IF;
  IF TG_OP <> 'DELETE' THEN PERFORM core.refresh_access(NEW.firm_id, NEW.person_id); END IF;
  RETURN NULL;
END $$;

REVOKE ALL ON FUNCTION core.refresh_access_trigger() FROM PUBLIC;

-- core.refresh_group_trigger()
CREATE FUNCTION core.refresh_group_trigger() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE u uuid;
BEGIN
  -- In a fixed order, so two changes at the same time cannot wait for each other.
  FOR u IN SELECT person_id FROM core.group_members WHERE firm_id = coalesce(NEW.firm_id, OLD.firm_id) AND group_id = coalesce(NEW.group_id, OLD.group_id) ORDER BY person_id LOOP
    PERFORM core.refresh_access(coalesce(NEW.firm_id, OLD.firm_id), u);
  END LOOP;
  RETURN NULL;
END $$;

REVOKE ALL ON FUNCTION core.refresh_group_trigger() FROM PUBLIC;

-- core.refresh_matter()
CREATE FUNCTION core.refresh_matter(p_firm uuid, p_matter uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE u uuid;
BEGIN
  FOR u IN SELECT person_id FROM core.matter_members WHERE firm_id = p_firm AND matter_id = p_matter
    UNION SELECT m.person_id FROM core.matter_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = p_firm AND g.matter_id = p_matter ORDER BY 1 LOOP
    PERFORM core.refresh_access(p_firm, u);
  END LOOP;
END $$;

REVOKE ALL ON FUNCTION core.refresh_matter(p_firm uuid, p_matter uuid) FROM PUBLIC;

-- core.refresh_on_deletion()
CREATE FUNCTION core.refresh_on_deletion() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  PERFORM core.refresh_matter(NEW.firm_id, NEW.matter_id);
  RETURN NULL;
END $$;

REVOKE ALL ON FUNCTION core.refresh_on_deletion() FROM PUBLIC;

-- core.refresh_person_trigger()
CREATE FUNCTION core.refresh_person_trigger() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN PERFORM core.refresh_access(NEW.firm_id, NEW.id); RETURN NULL; END $$;

REVOKE ALL ON FUNCTION core.refresh_person_trigger() FROM PUBLIC;

-- core.refresh_wall_trigger()
CREATE FUNCTION core.refresh_wall_trigger() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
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

REVOKE ALL ON FUNCTION core.refresh_wall_trigger() FROM PUBLIC;

-- core.session_identity()
CREATE FUNCTION core.session_identity(p_hash bytea) RETURNS TABLE(firm uuid, person uuid, reviewer boolean)
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT s.firm, s.person, u.is_reviewer FROM core.use_session(p_hash) s JOIN core.people u ON u.firm_id = s.firm AND u.id = s.person $$;

REVOKE ALL ON FUNCTION core.session_identity(p_hash bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.session_identity(p_hash bytea) TO app_core;

-- core.sign_out_inactive()
CREATE FUNCTION core.sign_out_inactive() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  DELETE FROM core.sessions WHERE firm_id = NEW.firm_id AND person_id = NEW.id;
  RETURN NULL;
END $$;

REVOKE ALL ON FUNCTION core.sign_out_inactive() FROM PUBLIC;

-- core.start_addin()
CREATE FUNCTION core.start_addin(p_session bytea, p_key bytea) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE f uuid; p uuid;
BEGIN
  SELECT firm, person INTO f, p FROM core.session_identity(p_session) WHERE NOT reviewer;
  IF NOT FOUND THEN RETURN false; END IF;
  INSERT INTO core.addin_keys (key_hash, token_hash) VALUES (p_key, p_session);
  -- One for each open document is plenty; the oldest go.
  DELETE FROM core.addin_keys WHERE token_hash = p_session AND key_hash NOT IN
    (SELECT key_hash FROM core.addin_keys WHERE token_hash = p_session ORDER BY created_at DESC LIMIT 20);
  INSERT INTO core.activity (firm_id, person_id, action) VALUES (f, p, 'session.addin');
  RETURN true;
END $$;

REVOKE ALL ON FUNCTION core.start_addin(p_session bytea, p_key bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.start_addin(p_session bytea, p_key bytea) TO app_core;

-- core.start_session()
CREATE FUNCTION core.start_session(p_email text, p_hash bytea) RETURNS boolean
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$ SELECT core.start_session(p_email, p_hash, 'main') $$;

CREATE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) RETURNS boolean
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$ SELECT core.start_session(p_email, p_hash, p_provider, '') $$;

CREATE FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text, p_proof text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE u core.people; fits boolean;
BEGIN
  SELECT * INTO u FROM core.people WHERE lower(email) = lower(p_email);
  IF NOT FOUND THEN RETURN false; END IF;
  fits := core.login_fits(u.firm_id, u.email, p_provider, p_proof);
  INSERT INTO core.activity (firm_id, person_id, action) VALUES (u.firm_id, u.id, CASE WHEN NOT fits THEN 'session.wrong_login' WHEN u.active THEN 'session.started' ELSE 'session.refused' END);
  IF NOT fits OR NOT u.active THEN RETURN false; END IF;
  INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES (p_hash, u.firm_id, u.id);
  RETURN true;
END $$;

REVOKE ALL ON FUNCTION core.start_session(p_email text, p_hash bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.start_session(p_email text, p_hash bytea) TO app_core;

REVOKE ALL ON FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) FROM PUBLIC;
GRANT ALL ON FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text) TO app_core;

REVOKE ALL ON FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text, p_proof text) FROM PUBLIC;
GRANT ALL ON FUNCTION core.start_session(p_email text, p_hash bytea, p_provider text, p_proof text) TO app_core;

-- core.sync_firm()
CREATE FUNCTION core.sync_firm(p_key bytea) RETURNS uuid
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE k core.sync_keys;
BEGIN
  SELECT * INTO k FROM core.sync_keys WHERE hash = p_key AND revoked_at IS NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'unknown key' USING ERRCODE = '28000'; END IF;
  IF k.last_used IS NULL OR k.last_used < now() - interval '1 minute' THEN UPDATE core.sync_keys SET last_used = now() WHERE id = k.id; END IF;
  PERFORM set_config('app.firm_id', k.firm_id::text, true), set_config('app.person_id', k.created_by::text, true), set_config('app.sync_key', encode(p_key, 'hex'), true);
  RETURN k.firm_id;
END $$;

REVOKE ALL ON FUNCTION core.sync_firm(p_key bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.sync_firm(p_key bytea) TO app_core;

-- core.sync_key_ok()
CREATE FUNCTION core.sync_key_ok() RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.sync_keys WHERE hash = decode(coalesce(current_setting('app.sync_key', true), ''), 'hex')
    AND firm_id = core.my_firm() AND revoked_at IS NULL) $$;

REVOKE ALL ON FUNCTION core.sync_key_ok() FROM PUBLIC;
GRANT ALL ON FUNCTION core.sync_key_ok() TO app_core;
GRANT ALL ON FUNCTION core.sync_key_ok() TO core_sync;

-- core.trashed_files()
CREATE FUNCTION core.trashed_files() RETURNS uuid[]
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT coalesce(array_agg(d.file_id), '{}') FROM core.deletions d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
  WHERE d.firm_id = core.my_firm() AND d.file_id IS NOT NULL AND d.state IN ('trash','erasing') $$;

REVOKE ALL ON FUNCTION core.trashed_files() FROM PUBLIC;
GRANT ALL ON FUNCTION core.trashed_files() TO app_core;
GRANT ALL ON FUNCTION core.trashed_files() TO app_search;

-- core.use_session()
CREATE FUNCTION core.use_session(p_hash bytea) RETURNS TABLE(firm uuid, person uuid)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  SELECT s.firm_id, s.person_id INTO firm, person FROM core.sessions s
    JOIN core.people u ON u.firm_id = s.firm_id AND u.id = s.person_id AND u.active
    WHERE s.token_hash = p_hash AND s.last_seen > now() - interval '1 hour' AND s.created_at > now() - interval '12 hours';
  IF FOUND THEN
    UPDATE core.sessions SET last_seen = now() WHERE token_hash = p_hash AND last_seen < now() - interval '1 minute';
    RETURN NEXT;
  END IF;
END $$;

REVOKE ALL ON FUNCTION core.use_session(p_hash bytea) FROM PUBLIC;
GRANT ALL ON FUNCTION core.use_session(p_hash bytea) TO app_core;

-- core.walled()
CREATE FUNCTION core.walled(p_firm uuid, p_person uuid, p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = p_firm AND w.lifted_at IS NULL AND (w.client_id = p_client OR w.matter_id = p_matter)
    AND (w.person_id = p_person OR w.group_id IN (SELECT m.group_id FROM core.group_members m WHERE m.firm_id = p_firm AND m.person_id = p_person))) $$;

REVOKE ALL ON FUNCTION core.walled(p_firm uuid, p_person uuid, p_client uuid, p_matter uuid) FROM PUBLIC;
GRANT ALL ON FUNCTION core.walled(p_firm uuid, p_person uuid, p_client uuid, p_matter uuid) TO app_core;

-- core.activity_default
CREATE TABLE core.activity_default (
    id bigint NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    matter_id uuid,
    action text NOT NULL,
    detail jsonb DEFAULT '{}'::jsonb NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT only_ids CHECK (core.only_ids(detail))
);

ALTER TABLE ONLY core.activity_default
    ADD CONSTRAINT activity_default_pkey PRIMARY KEY (id, at);

CREATE INDEX activity_default_firm_id_id_idx ON core.activity_default USING btree (firm_id, id DESC);

CREATE INDEX activity_default_firm_id_matter_id_id_idx ON core.activity_default USING btree (firm_id, matter_id, id DESC);

CREATE INDEX activity_default_firm_id_person_id_action_at_idx ON core.activity_default USING btree (firm_id, person_id, action, at DESC);

-- core.activity
CREATE TABLE core.activity (
    id bigint NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    matter_id uuid,
    action text NOT NULL,
    detail jsonb DEFAULT '{}'::jsonb NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT only_ids CHECK (core.only_ids(detail))
)
PARTITION BY RANGE (at);

ALTER TABLE ONLY core.activity ATTACH PARTITION core.activity_default DEFAULT;

ALTER TABLE core.activity ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME core.activity_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

ALTER TABLE ONLY core.activity
    ADD CONSTRAINT activity_pkey PRIMARY KEY (id, at);

CREATE INDEX activity_firm_id_id_idx ON ONLY core.activity USING btree (firm_id, id DESC);

CREATE INDEX activity_firm_id_matter_id_id_idx ON ONLY core.activity USING btree (firm_id, matter_id, id DESC);

CREATE INDEX activity_firm_id_person_id_action_at_idx ON ONLY core.activity USING btree (firm_id, person_id, action, at DESC);

ALTER TABLE core.activity ENABLE ROW LEVEL SECURITY;

CREATE POLICY add_own ON core.activity FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (person_id = ( SELECT core.me() AS me))));

CREATE POLICY erase_log ON core.activity FOR INSERT TO core_erase WITH CHECK (((action = ANY (ARRAY['file.erased'::text, 'deletion.erased'::text])) AND core.erasing_in(firm_id, matter_id)));

CREATE POLICY own_recent ON core.activity FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (person_id = ( SELECT core.me() AS me)) AND (at > (now() - '01:00:00'::interval))));

CREATE POLICY sync_key ON core.activity AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_log ON core.activity FOR INSERT TO core_sync WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (person_id = ( SELECT core.me() AS me))));

CREATE TRIGGER never_changed BEFORE DELETE OR UPDATE ON core.activity FOR EACH ROW EXECUTE FUNCTION core.keep_log();

GRANT INSERT(action) ON TABLE core.activity TO app_core;
GRANT INSERT(action) ON TABLE core.activity TO core_sync;
GRANT INSERT(action) ON TABLE core.activity TO core_erase;

GRANT INSERT(detail) ON TABLE core.activity TO app_core;
GRANT INSERT(detail) ON TABLE core.activity TO core_sync;

GRANT INSERT(firm_id) ON TABLE core.activity TO app_core;
GRANT INSERT(firm_id) ON TABLE core.activity TO core_sync;
GRANT INSERT(firm_id) ON TABLE core.activity TO core_erase;

GRANT INSERT(matter_id) ON TABLE core.activity TO app_core;
GRANT INSERT(matter_id) ON TABLE core.activity TO core_sync;
GRANT INSERT(matter_id) ON TABLE core.activity TO core_erase;

GRANT INSERT(person_id) ON TABLE core.activity TO app_core;
GRANT INSERT(person_id) ON TABLE core.activity TO core_sync;
GRANT INSERT(person_id) ON TABLE core.activity TO core_erase;

GRANT SELECT ON TABLE core.activity TO app_core;

-- core.activity_default_firm_id_id_idx
ALTER INDEX core.activity_firm_id_id_idx ATTACH PARTITION core.activity_default_firm_id_id_idx;

-- core.activity_default_firm_id_matter_id_id_idx
ALTER INDEX core.activity_firm_id_matter_id_id_idx ATTACH PARTITION core.activity_default_firm_id_matter_id_id_idx;

-- core.activity_default_firm_id_person_id_action_at_idx
ALTER INDEX core.activity_firm_id_person_id_action_at_idx ATTACH PARTITION core.activity_default_firm_id_person_id_action_at_idx;

-- core.activity_default_pkey
ALTER INDEX core.activity_pkey ATTACH PARTITION core.activity_default_pkey;

-- core.firms
CREATE TABLE core.firms (
    id uuid NOT NULL,
    name text NOT NULL,
    trash_days integer DEFAULT 30 NOT NULL,
    monthly_tokens bigint,
    password_login boolean DEFAULT true NOT NULL,
    password_code boolean DEFAULT false NOT NULL,
    CONSTRAINT firms_monthly_tokens_check CHECK ((monthly_tokens > 0)),
    CONSTRAINT firms_trash_days_check CHECK (((trash_days >= 1) AND (trash_days <= 365)))
);

ALTER TABLE ONLY core.firms
    ADD CONSTRAINT firms_pkey PRIMARY KEY (id);

ALTER TABLE core.firms ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_change ON core.firms FOR UPDATE TO app_core USING (((id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin))) WITH CHECK ((id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY own_firm ON core.firms FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((id = ( SELECT core.my_firm() AS my_firm)));

GRANT UPDATE(monthly_tokens) ON TABLE core.firms TO app_core;

GRANT UPDATE(password_code) ON TABLE core.firms TO app_core;

GRANT UPDATE(trash_days) ON TABLE core.firms TO app_core;

GRANT SELECT ON TABLE core.firms TO app_core;

-- core.firm_logins
CREATE TABLE core.firm_logins (
    domain text NOT NULL,
    firm_id uuid NOT NULL,
    provider text NOT NULL,
    CONSTRAINT firm_logins_domain_check CHECK (((domain = lower(domain)) AND (domain ~ '^[a-z0-9.-]+\.[a-z]+$'::text))),
    CONSTRAINT firm_logins_provider_check CHECK ((provider <> ''::text))
);

ALTER TABLE ONLY core.firm_logins
    ADD CONSTRAINT firm_logins_pkey PRIMARY KEY (domain);

ALTER TABLE ONLY core.firm_logins
    ADD CONSTRAINT firm_logins_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

CREATE INDEX firm_logins_firm ON core.firm_logins USING btree (firm_id);

ALTER TABLE core.firm_logins ENABLE ROW LEVEL SECURITY;

CREATE POLICY own_firm ON core.firm_logins FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY sync_key ON core.firm_logins AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_logins ON core.firm_logins FOR SELECT TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok()));

GRANT SELECT ON TABLE core.firm_logins TO app_core;
GRANT SELECT ON TABLE core.firm_logins TO core_sync;

-- core.firm_ways
CREATE TABLE core.firm_ways (
    firm_id uuid NOT NULL,
    way text NOT NULL,
    proof text NOT NULL,
    CONSTRAINT firm_ways_check CHECK (((way <> 'microsoft'::text) OR ((proof ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'::text) AND (proof <> '9188040d-6c67-4c5b-b112-36a304b66dad'::text)))),
    CONSTRAINT firm_ways_check1 CHECK (((way <> 'google'::text) OR ((proof = lower(proof)) AND (proof ~ '^[a-z0-9.-]+\.[a-z]+$'::text)))),
    CONSTRAINT firm_ways_way_check CHECK ((way = ANY (ARRAY['microsoft'::text, 'google'::text])))
);

ALTER TABLE ONLY core.firm_ways
    ADD CONSTRAINT firm_ways_pkey PRIMARY KEY (firm_id, way, proof);

ALTER TABLE ONLY core.firm_ways
    ADD CONSTRAINT firm_ways_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE core.firm_ways ENABLE ROW LEVEL SECURITY;

CREATE POLICY own_firm ON core.firm_ways FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

GRANT SELECT ON TABLE core.firm_ways TO app_core;

-- core.groups
CREATE TABLE core.groups (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    external_id text,
    synced boolean DEFAULT false NOT NULL,
    CONSTRAINT groups_name_check CHECK ((name <> ''::text))
);

ALTER TABLE ONLY core.groups
    ADD CONSTRAINT groups_pkey PRIMARY KEY (firm_id, id);

ALTER TABLE ONLY core.groups
    ADD CONSTRAINT groups_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

CREATE UNIQUE INDEX groups_firm_id_lower_idx ON core.groups USING btree (firm_id, lower(name));

ALTER TABLE core.groups ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_add ON core.groups FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY admins_change ON core.groups FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY admins_remove ON core.groups FOR DELETE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY colleagues ON core.groups FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY sync_groups ON core.groups TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok() AND synced)) WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND synced));

CREATE POLICY sync_key ON core.groups AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE TRIGGER keep_lifted_walls BEFORE DELETE ON core.groups FOR EACH ROW EXECUTE FUNCTION core.keep_lifted_walls();

CREATE TRIGGER synced_only BEFORE DELETE OR UPDATE ON core.groups FOR EACH ROW EXECUTE FUNCTION core.keep_synced();

GRANT SELECT(external_id),INSERT(external_id),UPDATE(external_id) ON TABLE core.groups TO core_sync;

GRANT INSERT(firm_id) ON TABLE core.groups TO app_core;
GRANT SELECT(firm_id),INSERT(firm_id) ON TABLE core.groups TO core_sync;

GRANT INSERT(id) ON TABLE core.groups TO app_core;
GRANT SELECT(id),INSERT(id) ON TABLE core.groups TO core_sync;

GRANT INSERT(name),UPDATE(name) ON TABLE core.groups TO app_core;
GRANT SELECT(name),INSERT(name),UPDATE(name) ON TABLE core.groups TO core_sync;

GRANT SELECT(synced),INSERT(synced) ON TABLE core.groups TO core_sync;

GRANT SELECT,DELETE ON TABLE core.groups TO app_core;
GRANT DELETE ON TABLE core.groups TO core_sync;

-- core.legal_holds
CREATE TABLE core.legal_holds (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    client_id uuid,
    matter_id uuid,
    name text NOT NULL,
    client text NOT NULL,
    reason text NOT NULL,
    placed_by uuid NOT NULL,
    placed_at timestamp with time zone DEFAULT now() NOT NULL,
    lift_asked_by uuid,
    lift_asked_at timestamp with time zone,
    lifted_by uuid,
    lifted_at timestamp with time zone,
    CONSTRAINT legal_holds_check CHECK ((num_nonnulls(client_id, matter_id) = 1)),
    CONSTRAINT legal_holds_check1 CHECK (((lifted_by IS NULL) OR (lifted_by <> lift_asked_by))),
    CONSTRAINT legal_holds_check2 CHECK (((lifted_at IS NULL) = (lifted_by IS NULL))),
    CONSTRAINT legal_holds_reason_check CHECK ((reason <> ''::text))
);

ALTER TABLE ONLY core.legal_holds
    ADD CONSTRAINT legal_holds_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.legal_holds
    ADD CONSTRAINT legal_holds_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

CREATE UNIQUE INDEX one_open_hold ON core.legal_holds USING btree (firm_id, client_id, matter_id) NULLS NOT DISTINCT WHERE (lifted_at IS NULL);

ALTER TABLE core.legal_holds ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_lift ON core.legal_holds FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (lifted_at IS NULL))) WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY admins_place ON core.legal_holds FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (placed_by = ( SELECT core.me() AS me))));

CREATE POLICY admins_read ON core.legal_holds FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (NOT core.hidden_from_me(client_id, matter_id))));

CREATE TRIGGER fill BEFORE INSERT ON core.legal_holds FOR EACH ROW EXECUTE FUNCTION core.fill_hold();

CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.legal_holds FOR EACH ROW EXECUTE FUNCTION core.keep_control_rules();

GRANT INSERT(client_id) ON TABLE core.legal_holds TO app_core;

GRANT INSERT(firm_id) ON TABLE core.legal_holds TO app_core;

GRANT INSERT(id) ON TABLE core.legal_holds TO app_core;

GRANT UPDATE(lift_asked_at) ON TABLE core.legal_holds TO app_core;

GRANT UPDATE(lift_asked_by) ON TABLE core.legal_holds TO app_core;

GRANT UPDATE(lifted_at) ON TABLE core.legal_holds TO app_core;

GRANT UPDATE(lifted_by) ON TABLE core.legal_holds TO app_core;

GRANT INSERT(matter_id) ON TABLE core.legal_holds TO app_core;

GRANT INSERT(placed_by) ON TABLE core.legal_holds TO app_core;

GRANT INSERT(reason) ON TABLE core.legal_holds TO app_core;

GRANT SELECT ON TABLE core.legal_holds TO app_core;

-- core.people
CREATE TABLE core.people (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    email text NOT NULL,
    is_admin boolean DEFAULT false NOT NULL,
    active boolean DEFAULT true NOT NULL,
    is_reviewer boolean DEFAULT false NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    external_id text,
    synced boolean DEFAULT false NOT NULL,
    is_library_approver boolean DEFAULT false NOT NULL,
    CONSTRAINT people_check CHECK ((NOT (is_reviewer AND is_admin)))
);

ALTER TABLE ONLY core.people
    ADD CONSTRAINT people_email_key UNIQUE (email);

ALTER TABLE ONLY core.people
    ADD CONSTRAINT people_pkey PRIMARY KEY (firm_id, id);

ALTER TABLE ONLY core.people
    ADD CONSTRAINT people_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE core.people ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_add ON core.people FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY admins_change ON core.people FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (NOT is_reviewer)));

CREATE POLICY colleagues ON core.people FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY sync_add ON core.people FOR INSERT TO core_sync WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok() AND synced));

CREATE POLICY sync_change ON core.people FOR UPDATE TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok() AND (NOT is_reviewer))) WITH CHECK (synced);

CREATE POLICY sync_key ON core.people AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_read ON core.people FOR SELECT TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok() AND (NOT is_reviewer)));

CREATE TRIGGER keep_an_admin AFTER UPDATE OF is_admin, active ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_an_admin();

CREATE TRIGGER keep_apart BEFORE INSERT OR UPDATE OF is_reviewer ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_reviewers_apart();

CREATE TRIGGER keep_sync_rules BEFORE UPDATE ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_sync_rules();

CREATE TRIGGER person_active_changed AFTER UPDATE OF active ON core.people FOR EACH ROW EXECUTE FUNCTION core.refresh_person_trigger();

CREATE TRIGGER sign_out AFTER UPDATE OF active ON core.people FOR EACH ROW WHEN ((old.active AND (NOT new.active))) EXECUTE FUNCTION core.sign_out_inactive();

GRANT UPDATE(active) ON TABLE core.people TO app_core;
GRANT SELECT(active),INSERT(active),UPDATE(active) ON TABLE core.people TO core_sync;

GRANT INSERT(email) ON TABLE core.people TO app_core;
GRANT SELECT(email),INSERT(email),UPDATE(email) ON TABLE core.people TO core_sync;

GRANT SELECT(external_id),INSERT(external_id),UPDATE(external_id) ON TABLE core.people TO core_sync;

GRANT INSERT(firm_id) ON TABLE core.people TO app_core;
GRANT SELECT(firm_id),INSERT(firm_id) ON TABLE core.people TO core_sync;

GRANT INSERT(id) ON TABLE core.people TO app_core;
GRANT SELECT(id),INSERT(id) ON TABLE core.people TO core_sync;

GRANT INSERT(is_admin),UPDATE(is_admin) ON TABLE core.people TO app_core;
GRANT SELECT(is_admin),UPDATE(is_admin) ON TABLE core.people TO core_sync;

GRANT UPDATE(is_library_approver) ON TABLE core.people TO app_core;

GRANT SELECT(is_reviewer) ON TABLE core.people TO core_sync;

GRANT INSERT(name),UPDATE(name) ON TABLE core.people TO app_core;
GRANT SELECT(name),INSERT(name),UPDATE(name) ON TABLE core.people TO core_sync;

GRANT INSERT(synced),UPDATE(synced) ON TABLE core.people TO core_sync;

GRANT SELECT ON TABLE core.people TO app_core;

-- core.group_members
CREATE TABLE core.group_members (
    firm_id uuid NOT NULL,
    group_id uuid NOT NULL,
    person_id uuid NOT NULL
);

ALTER TABLE ONLY core.group_members
    ADD CONSTRAINT group_members_pkey PRIMARY KEY (firm_id, group_id, person_id);

ALTER TABLE ONLY core.group_members
    ADD CONSTRAINT group_members_firm_id_group_id_fkey FOREIGN KEY (firm_id, group_id) REFERENCES core.groups(firm_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY core.group_members
    ADD CONSTRAINT group_members_firm_id_person_id_fkey FOREIGN KEY (firm_id, person_id) REFERENCES core.people(firm_id, id);

CREATE INDEX group_members_firm_id_person_id_idx ON core.group_members USING btree (firm_id, person_id);

ALTER TABLE core.group_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_add ON core.group_members FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (person_id <> ( SELECT core.me() AS me)) AND (EXISTS ( SELECT 1
   FROM core.people p
  WHERE ((p.firm_id = group_members.firm_id) AND (p.id = group_members.person_id) AND (NOT p.is_reviewer))))));

CREATE POLICY admins_remove ON core.group_members FOR DELETE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (person_id <> ( SELECT core.me() AS me))));

CREATE POLICY colleagues ON core.group_members FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY sync_key ON core.group_members AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_members ON core.group_members TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok() AND (EXISTS ( SELECT 1
   FROM core.groups g
  WHERE ((g.firm_id = group_members.firm_id) AND (g.id = group_members.group_id) AND g.synced))))) WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.groups g
  WHERE ((g.firm_id = group_members.firm_id) AND (g.id = group_members.group_id) AND g.synced))) AND (EXISTS ( SELECT 1
   FROM core.people p
  WHERE ((p.firm_id = group_members.firm_id) AND (p.id = group_members.person_id) AND (NOT p.is_reviewer))))));

CREATE TRIGGER group_members_changed AFTER INSERT OR DELETE OR UPDATE ON core.group_members FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();

CREATE TRIGGER synced_only BEFORE INSERT OR DELETE OR UPDATE ON core.group_members FOR EACH ROW EXECUTE FUNCTION core.keep_synced();

GRANT INSERT(firm_id) ON TABLE core.group_members TO app_core;

GRANT INSERT(group_id) ON TABLE core.group_members TO app_core;

GRANT INSERT(person_id) ON TABLE core.group_members TO app_core;

GRANT SELECT,DELETE ON TABLE core.group_members TO app_core;
GRANT SELECT,INSERT,DELETE ON TABLE core.group_members TO core_sync;

-- core.person_firms
CREATE VIEW core.person_firms WITH (security_barrier='true') AS
 SELECT firm_id,
    id
   FROM core.people;

GRANT SELECT ON TABLE core.person_firms TO core_usage;

-- core.sessions
CREATE TABLE core.sessions (
    token_hash bytea NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY core.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY core.sessions
    ADD CONSTRAINT sessions_firm_id_person_id_fkey FOREIGN KEY (firm_id, person_id) REFERENCES core.people(firm_id, id) ON DELETE CASCADE;

ALTER TABLE core.sessions ENABLE ROW LEVEL SECURITY;

CREATE POLICY sync_key ON core.sessions AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_sign_out ON core.sessions TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok()));

GRANT SELECT(firm_id) ON TABLE core.sessions TO core_sync;

GRANT SELECT(person_id) ON TABLE core.sessions TO core_sync;

GRANT DELETE ON TABLE core.sessions TO core_sync;

-- core.addin_keys
CREATE TABLE core.addin_keys (
    key_hash bytea NOT NULL,
    token_hash bytea NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL
);

ALTER TABLE ONLY core.addin_keys
    ADD CONSTRAINT addin_keys_pkey PRIMARY KEY (key_hash);

ALTER TABLE ONLY core.addin_keys
    ADD CONSTRAINT addin_keys_token_hash_fkey FOREIGN KEY (token_hash) REFERENCES core.sessions(token_hash) ON DELETE CASCADE;

CREATE INDEX addin_keys_token_hash_created_at_idx ON core.addin_keys USING btree (token_hash, created_at);

ALTER TABLE core.addin_keys ENABLE ROW LEVEL SECURITY;

-- core.sync_keys
CREATE TABLE core.sync_keys (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    hash bytea NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used timestamp with time zone,
    revoked_at timestamp with time zone
);

ALTER TABLE ONLY core.sync_keys
    ADD CONSTRAINT sync_keys_hash_key UNIQUE (hash);

ALTER TABLE ONLY core.sync_keys
    ADD CONSTRAINT sync_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.sync_keys
    ADD CONSTRAINT sync_keys_firm_id_created_by_fkey FOREIGN KEY (firm_id, created_by) REFERENCES core.people(firm_id, id);

ALTER TABLE ONLY core.sync_keys
    ADD CONSTRAINT sync_keys_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE core.sync_keys ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_add ON core.sync_keys FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (created_by = ( SELECT core.me() AS me))));

CREATE POLICY admins_read ON core.sync_keys FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY admins_revoke ON core.sync_keys FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

GRANT SELECT(created_at) ON TABLE core.sync_keys TO app_core;

GRANT SELECT(created_by),INSERT(created_by) ON TABLE core.sync_keys TO app_core;

GRANT SELECT(firm_id),INSERT(firm_id) ON TABLE core.sync_keys TO app_core;

GRANT INSERT(hash) ON TABLE core.sync_keys TO app_core;

GRANT SELECT(id),INSERT(id) ON TABLE core.sync_keys TO app_core;

GRANT SELECT(last_used) ON TABLE core.sync_keys TO app_core;

GRANT SELECT(revoked_at),UPDATE(revoked_at) ON TABLE core.sync_keys TO app_core;

-- core.usage
CREATE TABLE core.usage (
    day date NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    person_id uuid NOT NULL,
    job text NOT NULL,
    model text NOT NULL,
    calls bigint NOT NULL,
    input_tokens bigint NOT NULL,
    output_tokens bigint NOT NULL,
    cached_tokens bigint NOT NULL
);

ALTER TABLE ONLY core.usage
    ADD CONSTRAINT usage_pkey PRIMARY KEY (firm_id, day, matter_id, person_id, job, model);

ALTER TABLE ONLY core.usage
    ADD CONSTRAINT usage_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE core.usage ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_read ON core.usage FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin)));

CREATE POLICY counts ON core.usage TO core_usage USING (true) WITH CHECK (true);

GRANT SELECT(cached_tokens),INSERT(cached_tokens),UPDATE(cached_tokens) ON TABLE core.usage TO core_usage;

GRANT SELECT(calls),INSERT(calls),UPDATE(calls) ON TABLE core.usage TO core_usage;

GRANT SELECT(day),INSERT(day) ON TABLE core.usage TO core_usage;

GRANT SELECT(firm_id),INSERT(firm_id) ON TABLE core.usage TO core_usage;

GRANT SELECT(input_tokens),INSERT(input_tokens),UPDATE(input_tokens) ON TABLE core.usage TO core_usage;

GRANT SELECT(job),INSERT(job) ON TABLE core.usage TO core_usage;

GRANT SELECT(matter_id),INSERT(matter_id) ON TABLE core.usage TO core_usage;

GRANT SELECT(model),INSERT(model) ON TABLE core.usage TO core_usage;

GRANT SELECT(output_tokens),INSERT(output_tokens),UPDATE(output_tokens) ON TABLE core.usage TO core_usage;

GRANT SELECT(person_id),INSERT(person_id) ON TABLE core.usage TO core_usage;

GRANT SELECT ON TABLE core.usage TO app_core;

-- core.month_use
CREATE VIEW core.month_use WITH (security_barrier='true') AS
 SELECT id AS firm_id,
    monthly_tokens,
    ( SELECT (COALESCE(sum((u.input_tokens + u.output_tokens)), (0)::numeric))::bigint AS "coalesce"
           FROM core.usage u
          WHERE ((u.firm_id = f.id) AND (u.day >= (date_trunc('month'::text, (now() AT TIME ZONE 'Asia/Kolkata'::text)))::date))) AS used
   FROM core.firms f
  WHERE (id = ( SELECT core.my_firm() AS my_firm));

GRANT SELECT ON TABLE core.month_use TO app_core;

-- core.usage_reports
CREATE TABLE core.usage_reports (
    id uuid NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY core.usage_reports
    ADD CONSTRAINT usage_reports_pkey PRIMARY KEY (id);

ALTER TABLE core.usage_reports ENABLE ROW LEVEL SECURITY;

CREATE POLICY reports ON core.usage_reports TO core_usage USING (true) WITH CHECK (true);

GRANT SELECT(at) ON TABLE core.usage_reports TO core_usage;

GRANT SELECT(id),INSERT(id) ON TABLE core.usage_reports TO core_usage;

GRANT DELETE ON TABLE core.usage_reports TO core_usage;

-- core.clients
CREATE TABLE core.clients (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    name text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT clients_name_check CHECK ((name <> ''::text))
);

ALTER TABLE ONLY core.clients
    ADD CONSTRAINT clients_pkey PRIMARY KEY (firm_id, id);

ALTER TABLE ONLY core.clients
    ADD CONSTRAINT clients_firm_id_created_by_fkey FOREIGN KEY (firm_id, created_by) REFERENCES core.people(firm_id, id);

ALTER TABLE ONLY core.clients
    ADD CONSTRAINT clients_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE core.clients ENABLE ROW LEVEL SECURITY;

CREATE POLICY add_own ON core.clients FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (created_by = ( SELECT core.me() AS me))));

GRANT SELECT,INSERT ON TABLE core.clients TO app_core;

-- core.admin_clients
CREATE VIEW core.admin_clients WITH (security_barrier='true') AS
 SELECT c.firm_id,
    c.id,
    h.hidden AS restricted,
        CASE
            WHEN h.hidden THEN NULL::text
            ELSE c.name
        END AS name
   FROM (core.clients c
     CROSS JOIN LATERAL ( SELECT core.walled(c.firm_id, core.me(), c.id, NULL::uuid) AS hidden) h)
  WHERE ((c.firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin));

GRANT SELECT ON TABLE core.admin_clients TO app_core;

-- core.deletions
CREATE TABLE core.deletions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    client_id uuid NOT NULL,
    file_id uuid,
    matter text NOT NULL,
    client text NOT NULL,
    state text NOT NULL,
    asked_by uuid NOT NULL,
    asked_at timestamp with time zone DEFAULT now() NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    erase_after timestamp with time zone,
    erased_at timestamp with time zone,
    counts jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT deletions_check CHECK (((file_id IS NOT NULL) OR (decided_by IS DISTINCT FROM asked_by))),
    CONSTRAINT deletions_check1 CHECK (((state <> ALL (ARRAY['trash'::text, 'erasing'::text, 'erased'::text])) OR ((erase_after IS NOT NULL) AND ((file_id IS NOT NULL) OR (decided_by IS NOT NULL))))),
    CONSTRAINT deletions_state_check CHECK ((state = ANY (ARRAY['asked'::text, 'withdrawn'::text, 'refused'::text, 'trash'::text, 'restored'::text, 'erasing'::text, 'erased'::text])))
);

ALTER TABLE ONLY core.deletions
    ADD CONSTRAINT deletions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.deletions
    ADD CONSTRAINT deletions_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

CREATE INDEX deletions_erase_after_idx ON core.deletions USING btree (erase_after) WHERE (state = ANY (ARRAY['trash'::text, 'erasing'::text]));

CREATE INDEX deletions_firm_id_matter_id_idx ON core.deletions USING btree (firm_id, matter_id);

CREATE UNIQUE INDEX one_for_file ON core.deletions USING btree (firm_id, file_id) WHERE (state = ANY (ARRAY['trash'::text, 'erasing'::text]));

CREATE UNIQUE INDEX one_for_matter ON core.deletions USING btree (firm_id, matter_id) WHERE ((file_id IS NULL) AND (state = ANY (ARRAY['asked'::text, 'trash'::text, 'erasing'::text])));

ALTER TABLE core.deletions ENABLE ROW LEVEL SECURITY;

CREATE POLICY ask ON core.deletions FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (asked_by = ( SELECT core.me() AS me))));

CREATE POLICY change ON core.deletions FOR UPDATE TO app_core USING ((firm_id = ( SELECT core.my_firm() AS my_firm)));

CREATE POLICY erase_change ON core.deletions FOR UPDATE TO core_erase USING (true) WITH CHECK (true);

CREATE POLICY erase_read ON core.deletions FOR SELECT TO core_erase USING (true);

CREATE TRIGGER fill BEFORE INSERT ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.fill_deletion();

CREATE TRIGGER keep_erasing_rules BEFORE UPDATE ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.keep_erasing_rules();

CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.keep_deletion_rules();

CREATE TRIGGER refresh_access AFTER UPDATE OF state ON core.deletions FOR EACH ROW WHEN (((new.file_id IS NULL) AND (old.state IS DISTINCT FROM new.state))) EXECUTE FUNCTION core.refresh_on_deletion();

GRANT INSERT(asked_by) ON TABLE core.deletions TO app_core;

GRANT UPDATE(counts) ON TABLE core.deletions TO core_erase;

GRANT UPDATE(decided_at) ON TABLE core.deletions TO app_core;

GRANT UPDATE(decided_by) ON TABLE core.deletions TO app_core;

GRANT UPDATE(erase_after) ON TABLE core.deletions TO app_core;

GRANT UPDATE(erased_at) ON TABLE core.deletions TO core_erase;

GRANT INSERT(file_id) ON TABLE core.deletions TO app_core;

GRANT INSERT(firm_id) ON TABLE core.deletions TO app_core;

GRANT INSERT(matter_id) ON TABLE core.deletions TO app_core;

GRANT INSERT(state),UPDATE(state) ON TABLE core.deletions TO app_core;
GRANT UPDATE(state) ON TABLE core.deletions TO core_erase;

GRANT SELECT ON TABLE core.deletions TO app_core;
GRANT SELECT ON TABLE core.deletions TO core_erase;

-- core.ethical_walls
CREATE TABLE core.ethical_walls (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    firm_id uuid NOT NULL,
    person_id uuid,
    client_id uuid,
    matter_id uuid,
    reason text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    group_id uuid,
    old_group uuid,
    lifted_at timestamp with time zone,
    lifted_by uuid,
    CONSTRAINT ethical_walls_check CHECK ((num_nonnulls(client_id, matter_id) = 1)),
    CONSTRAINT old_is_lifted CHECK (((old_group IS NULL) OR (lifted_at IS NOT NULL))),
    CONSTRAINT one_side CHECK ((num_nonnulls(person_id, group_id, old_group) = 1))
);

ALTER TABLE ONLY core.ethical_walls
    ADD CONSTRAINT ethical_walls_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.ethical_walls
    ADD CONSTRAINT ethical_walls_firm_id_client_id_fkey FOREIGN KEY (firm_id, client_id) REFERENCES core.clients(firm_id, id);

ALTER TABLE ONLY core.ethical_walls
    ADD CONSTRAINT ethical_walls_firm_id_group_id_fkey FOREIGN KEY (firm_id, group_id) REFERENCES core.groups(firm_id, id);

ALTER TABLE ONLY core.ethical_walls
    ADD CONSTRAINT ethical_walls_firm_id_person_id_fkey FOREIGN KEY (firm_id, person_id) REFERENCES core.people(firm_id, id);

CREATE INDEX ethical_walls_firm_id_group_id_idx ON core.ethical_walls USING btree (firm_id, group_id) WHERE (lifted_at IS NULL);

CREATE INDEX ethical_walls_firm_id_person_id_idx ON core.ethical_walls USING btree (firm_id, person_id);

CREATE UNIQUE INDEX one_open_wall ON core.ethical_walls USING btree (firm_id, person_id, group_id, client_id, matter_id) NULLS NOT DISTINCT WHERE (lifted_at IS NULL);

ALTER TABLE core.ethical_walls ENABLE ROW LEVEL SECURITY;

CREATE POLICY admins_add ON core.ethical_walls FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (created_by = ( SELECT core.me() AS me))));

CREATE POLICY admins_lift ON core.ethical_walls FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (lifted_at IS NULL))) WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (lifted_by = ( SELECT core.me() AS me))));

CREATE POLICY admins_read ON core.ethical_walls FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.am_admin() AS am_admin) AND (NOT core.against_me(person_id, group_id)) AND (NOT core.hidden_from_me(client_id, matter_id))));

CREATE POLICY sync_key ON core.ethical_walls AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());

CREATE POLICY sync_walls ON core.ethical_walls FOR SELECT TO core_sync USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.sync_key_ok()));

CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.ethical_walls FOR EACH ROW EXECUTE FUNCTION core.keep_control_rules();

CREATE TRIGGER walls_changed AFTER INSERT OR DELETE OR UPDATE ON core.ethical_walls FOR EACH ROW EXECUTE FUNCTION core.refresh_wall_trigger();

GRANT INSERT(client_id) ON TABLE core.ethical_walls TO app_core;

GRANT INSERT(created_by) ON TABLE core.ethical_walls TO app_core;

GRANT INSERT(firm_id) ON TABLE core.ethical_walls TO app_core;
GRANT SELECT(firm_id) ON TABLE core.ethical_walls TO core_sync;

GRANT INSERT(group_id) ON TABLE core.ethical_walls TO app_core;
GRANT SELECT(group_id) ON TABLE core.ethical_walls TO core_sync;

GRANT INSERT(id) ON TABLE core.ethical_walls TO app_core;

GRANT UPDATE(lifted_at) ON TABLE core.ethical_walls TO app_core;
GRANT SELECT(lifted_at) ON TABLE core.ethical_walls TO core_sync;

GRANT UPDATE(lifted_by) ON TABLE core.ethical_walls TO app_core;

GRANT INSERT(matter_id) ON TABLE core.ethical_walls TO app_core;

GRANT INSERT(person_id) ON TABLE core.ethical_walls TO app_core;

GRANT INSERT(reason) ON TABLE core.ethical_walls TO app_core;

GRANT SELECT ON TABLE core.ethical_walls TO app_core;

-- core.files
CREATE TABLE core.files (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    name text NOT NULL,
    bytes bigint NOT NULL,
    status text DEFAULT 'uploading'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    pages integer DEFAULT 0 NOT NULL,
    warnings jsonb DEFAULT '[]'::jsonb NOT NULL,
    uploaded_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    folder_id uuid,
    unlocked_by uuid,
    password_tries integer DEFAULT 0 NOT NULL,
    password_tries_from timestamp with time zone,
    fingerprint bytea,
    same_as uuid,
    CONSTRAINT files_bytes_check CHECK ((bytes > 0)),
    CONSTRAINT files_fingerprint_check CHECK ((octet_length(fingerprint) = 32)),
    CONSTRAINT files_name_check CHECK ((name <> ''::text)),
    CONSTRAINT files_same_as_duplicate CHECK (((same_as IS NULL) OR (status = 'duplicate'::text))),
    CONSTRAINT files_status_check CHECK ((status = ANY (ARRAY['uploading'::text, 'checking'::text, 'reading'::text, 'indexing'::text, 'ready'::text, 'failed'::text, 'needs_password'::text, 'duplicate'::text])))
);

ALTER TABLE ONLY core.files
    ADD CONSTRAINT files_pkey PRIMARY KEY (firm_id, id);

CREATE INDEX files_by_id ON core.files USING btree (id);

CREATE INDEX files_firm_id_matter_id_created_at_idx ON core.files USING btree (firm_id, matter_id, created_at DESC);

CREATE INDEX files_firm_id_matter_id_fingerprint_idx ON core.files USING btree (firm_id, matter_id, fingerprint) WHERE (fingerprint IS NOT NULL);

CREATE INDEX files_firm_id_matter_id_folder_id_idx ON core.files USING btree (firm_id, matter_id, folder_id);

ALTER TABLE core.files ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON core.files TO core_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON core.files AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY file_away ON core.files FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY upload ON core.files FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (uploaded_by = ( SELECT core.me() AS me)) AND (status = 'uploading'::text) AND core.can_edit(matter_id)));

GRANT UPDATE(bytes) ON TABLE core.files TO app_core;

GRANT SELECT(firm_id) ON TABLE core.files TO core_erase;

GRANT UPDATE(folder_id) ON TABLE core.files TO app_core;

GRANT SELECT(id) ON TABLE core.files TO core_erase;

GRANT SELECT(matter_id) ON TABLE core.files TO core_erase;

GRANT UPDATE(password_tries) ON TABLE core.files TO app_core;

GRANT UPDATE(password_tries_from) ON TABLE core.files TO app_core;

GRANT UPDATE(same_as) ON TABLE core.files TO app_core;

GRANT UPDATE(status) ON TABLE core.files TO app_core;

GRANT UPDATE(unlocked_by) ON TABLE core.files TO app_core;

GRANT SELECT,INSERT ON TABLE core.files TO app_core;
GRANT DELETE ON TABLE core.files TO core_erase;

-- core.folders
CREATE TABLE core.folders (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    name text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT folders_name_check CHECK ((name <> ''::text))
);

ALTER TABLE ONLY core.folders
    ADD CONSTRAINT folders_firm_id_matter_id_id_key UNIQUE (firm_id, matter_id, id);

ALTER TABLE ONLY core.folders
    ADD CONSTRAINT folders_pkey PRIMARY KEY (firm_id, id);

CREATE UNIQUE INDEX folder_name ON core.folders USING btree (firm_id, matter_id, lower(name));

ALTER TABLE core.folders ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON core.folders TO core_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON core.folders AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY make ON core.folders FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (created_by = ( SELECT core.me() AS me)) AND core.can_edit(matter_id)));

CREATE POLICY remove ON core.folders FOR DELETE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

CREATE POLICY rename ON core.folders FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_edit(matter_id)));

GRANT SELECT(firm_id) ON TABLE core.folders TO core_erase;

GRANT SELECT(matter_id) ON TABLE core.folders TO core_erase;

GRANT UPDATE(name) ON TABLE core.folders TO app_core;

GRANT SELECT,INSERT,DELETE ON TABLE core.folders TO app_core;
GRANT DELETE ON TABLE core.folders TO core_erase;

-- core.library_items
CREATE TABLE core.library_items (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    kind text NOT NULL,
    owner_id uuid NOT NULL,
    live_version uuid,
    retired_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT library_items_kind_check CHECK ((kind = ANY (ARRAY['template'::text, 'clause'::text, 'playbook'::text])))
);

ALTER TABLE ONLY core.library_items
    ADD CONSTRAINT library_items_firm_id_id_key UNIQUE (firm_id, id);

ALTER TABLE ONLY core.library_items
    ADD CONSTRAINT library_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.library_items
    ADD CONSTRAINT library_items_firm_id_fkey FOREIGN KEY (firm_id) REFERENCES core.firms(id);

ALTER TABLE ONLY core.library_items
    ADD CONSTRAINT library_items_firm_id_owner_id_fkey FOREIGN KEY (firm_id, owner_id) REFERENCES core.people(firm_id, id);

CREATE INDEX library_items_firm_id_kind_idx ON core.library_items USING btree (firm_id, kind);

ALTER TABLE core.library_items ENABLE ROW LEVEL SECURITY;

CREATE POLICY add_own ON core.library_items FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.is_member() AS is_member) AND (owner_id = ( SELECT core.me() AS me))));

CREATE POLICY change ON core.library_items FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.is_member() AS is_member)));

CREATE TRIGGER keep_rules BEFORE UPDATE ON core.library_items FOR EACH ROW EXECUTE FUNCTION core.keep_library_rules();

GRANT INSERT(firm_id) ON TABLE core.library_items TO app_core;

GRANT INSERT(id) ON TABLE core.library_items TO app_core;

GRANT INSERT(kind) ON TABLE core.library_items TO app_core;

GRANT UPDATE(live_version) ON TABLE core.library_items TO app_core;

GRANT INSERT(owner_id),UPDATE(owner_id) ON TABLE core.library_items TO app_core;

GRANT UPDATE(retired_at) ON TABLE core.library_items TO app_core;

GRANT SELECT ON TABLE core.library_items TO app_core;

-- core.library_versions
CREATE TABLE core.library_versions (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    item_id uuid NOT NULL,
    number integer NOT NULL,
    title text NOT NULL,
    about text DEFAULT ''::text NOT NULL,
    body jsonb NOT NULL,
    from_matter boolean DEFAULT false NOT NULL,
    state text DEFAULT 'suggested'::text NOT NULL,
    made_by uuid NOT NULL,
    made_at timestamp with time zone DEFAULT now() NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    note text DEFAULT ''::text NOT NULL,
    review_by date,
    CONSTRAINT library_versions_check CHECK ((decided_by IS DISTINCT FROM made_by)),
    CONSTRAINT library_versions_check1 CHECK (((state = ANY (ARRAY['approved'::text, 'refused'::text])) = (decided_by IS NOT NULL))),
    CONSTRAINT library_versions_check2 CHECK (((state <> 'approved'::text) OR (review_by IS NOT NULL))),
    CONSTRAINT library_versions_state_check CHECK ((state = ANY (ARRAY['suggested'::text, 'approved'::text, 'refused'::text, 'withdrawn'::text]))),
    CONSTRAINT library_versions_title_check CHECK ((title <> ''::text))
);

ALTER TABLE ONLY core.library_versions
    ADD CONSTRAINT library_versions_item_id_id_key UNIQUE (item_id, id);

ALTER TABLE ONLY core.library_versions
    ADD CONSTRAINT library_versions_item_id_number_key UNIQUE (item_id, number);

ALTER TABLE ONLY core.library_versions
    ADD CONSTRAINT library_versions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.library_versions
    ADD CONSTRAINT library_versions_firm_id_item_id_fkey FOREIGN KEY (firm_id, item_id) REFERENCES core.library_items(firm_id, id);

ALTER TABLE ONLY core.library_versions
    ADD CONSTRAINT library_versions_firm_id_made_by_fkey FOREIGN KEY (firm_id, made_by) REFERENCES core.people(firm_id, id);

CREATE INDEX library_versions_firm_id_idx ON core.library_versions USING btree (firm_id) WHERE (state = 'suggested'::text);

ALTER TABLE core.library_versions ENABLE ROW LEVEL SECURITY;

CREATE POLICY change ON core.library_versions FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.is_member() AS is_member)));

CREATE POLICY suggest ON core.library_versions FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (made_by = ( SELECT core.me() AS me)) AND core.may_suggest(item_id)));

CREATE POLICY visible ON core.library_versions FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.is_member() AS is_member) AND ((state = 'approved'::text) OR (made_by = ( SELECT core.me() AS me)) OR ( SELECT core.is_library_approver() AS is_library_approver))));

CREATE TRIGGER keep_rules BEFORE UPDATE ON core.library_versions FOR EACH ROW EXECUTE FUNCTION core.keep_library_rules();

CREATE TRIGGER never_changed BEFORE UPDATE ON core.library_versions FOR EACH ROW EXECUTE FUNCTION core.keep_version();

GRANT INSERT(about) ON TABLE core.library_versions TO app_core;

GRANT INSERT(body) ON TABLE core.library_versions TO app_core;

GRANT UPDATE(decided_at) ON TABLE core.library_versions TO app_core;

GRANT UPDATE(decided_by) ON TABLE core.library_versions TO app_core;

GRANT INSERT(firm_id) ON TABLE core.library_versions TO app_core;

GRANT INSERT(from_matter) ON TABLE core.library_versions TO app_core;

GRANT INSERT(id) ON TABLE core.library_versions TO app_core;

GRANT INSERT(item_id) ON TABLE core.library_versions TO app_core;

GRANT INSERT(made_by) ON TABLE core.library_versions TO app_core;

GRANT UPDATE(note) ON TABLE core.library_versions TO app_core;

GRANT INSERT(number) ON TABLE core.library_versions TO app_core;

GRANT UPDATE(review_by) ON TABLE core.library_versions TO app_core;

GRANT UPDATE(state) ON TABLE core.library_versions TO app_core;

GRANT INSERT(title) ON TABLE core.library_versions TO app_core;

GRANT SELECT ON TABLE core.library_versions TO app_core;

-- core.matter_access
CREATE TABLE core.matter_access (
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    role text NOT NULL
);

ALTER TABLE ONLY core.matter_access
    ADD CONSTRAINT matter_access_pkey PRIMARY KEY (firm_id, person_id, matter_id);

ALTER TABLE core.matter_access ENABLE ROW LEVEL SECURITY;

CREATE POLICY own_access ON core.matter_access FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (person_id = ( SELECT core.me() AS me))));

GRANT SELECT ON TABLE core.matter_access TO app_core;
GRANT SELECT ON TABLE core.matter_access TO app_research;
GRANT SELECT ON TABLE core.matter_access TO app_search;
GRANT SELECT ON TABLE core.matter_access TO app_agents;
GRANT SELECT ON TABLE core.matter_access TO app_modelgw;

-- core.matters
CREATE TABLE core.matters (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    client_id uuid NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    opposing_party text DEFAULT ''::text NOT NULL,
    court text DEFAULT ''::text NOT NULL,
    case_number text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT matters_kind_check CHECK ((kind = ANY (ARRAY['litigation'::text, 'due_diligence'::text, 'contract'::text, 'advisory'::text]))),
    CONSTRAINT matters_name_check CHECK ((name <> ''::text)),
    CONSTRAINT matters_status_check CHECK ((status = ANY (ARRAY['active'::text, 'closed'::text, 'archived'::text])))
);

ALTER TABLE ONLY core.matters
    ADD CONSTRAINT matters_pkey PRIMARY KEY (firm_id, id);

ALTER TABLE ONLY core.matters
    ADD CONSTRAINT matters_firm_id_client_id_fkey FOREIGN KEY (firm_id, client_id) REFERENCES core.clients(firm_id, id);

CREATE INDEX matters_firm_id_client_id_idx ON core.matters USING btree (firm_id, client_id);

ALTER TABLE core.matters ENABLE ROW LEVEL SECURITY;

CREATE POLICY add_own ON core.matters FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.can_see_client(client_id)));

CREATE POLICY erase ON core.matters TO core_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON core.matters AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, id)) WITH CHECK (core.erasing_in(firm_id, id));

CREATE POLICY visible ON core.matters FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = matters.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = matters.id))))));

CREATE TRIGGER owner_first AFTER INSERT ON core.matters FOR EACH ROW EXECUTE FUNCTION core.own_new_matter();

GRANT INSERT(case_number) ON TABLE core.matters TO app_core;

GRANT INSERT(client_id) ON TABLE core.matters TO app_core;

GRANT INSERT(court) ON TABLE core.matters TO app_core;

GRANT INSERT(firm_id) ON TABLE core.matters TO app_core;
GRANT SELECT(firm_id) ON TABLE core.matters TO core_erase;

GRANT INSERT(id) ON TABLE core.matters TO app_core;
GRANT SELECT(id) ON TABLE core.matters TO core_erase;

GRANT INSERT(kind) ON TABLE core.matters TO app_core;

GRANT INSERT(name) ON TABLE core.matters TO app_core;

GRANT INSERT(opposing_party) ON TABLE core.matters TO app_core;

GRANT SELECT ON TABLE core.matters TO app_core;
GRANT DELETE ON TABLE core.matters TO core_erase;

-- core.lock_matter()
CREATE FUNCTION core.lock_matter(p_firm uuid, p_matter uuid) RETURNS core.matters
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE p core.matters;
BEGIN
  SELECT * INTO p FROM core.matters WHERE firm_id = p_firm AND id = p_matter;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.clients WHERE firm_id = p_firm AND id = p.client_id FOR UPDATE;
  SELECT * INTO p FROM core.matters WHERE firm_id = p_firm AND id = p_matter FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  RETURN p;
END $$;

REVOKE ALL ON FUNCTION core.lock_matter(p_firm uuid, p_matter uuid) FROM PUBLIC;

-- core.admin_matters
CREATE VIEW core.admin_matters WITH (security_barrier='true') AS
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
        END AS client,
    (EXISTS ( SELECT 1
           FROM core.matter_access a
          WHERE ((a.firm_id = m.firm_id) AND (a.matter_id = m.id) AND (a.role = 'owner'::text)))) AS has_owner,
    (EXISTS ( SELECT 1
           FROM core.deletions d
          WHERE ((d.firm_id = m.firm_id) AND (d.matter_id = m.id) AND (d.file_id IS NULL) AND (d.state = ANY (ARRAY['trash'::text, 'erasing'::text]))))) AS in_trash
   FROM ((core.matters m
     JOIN core.clients c ON (((c.firm_id = m.firm_id) AND (c.id = m.client_id))))
     CROSS JOIN LATERAL ( SELECT ((m.id IN ( SELECT mine.matter_id
                   FROM mine
                  WHERE (mine.matter_id IS NOT NULL))) OR (m.client_id IN ( SELECT mine.client_id
                   FROM mine
                  WHERE (mine.client_id IS NOT NULL)))) AS "?column?") h(hidden))
  WHERE ((m.firm_id = core.my_firm()) AND core.am_admin());

GRANT SELECT ON TABLE core.admin_matters TO app_core;

-- core.matter_groups
CREATE TABLE core.matter_groups (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    group_id uuid NOT NULL,
    role text NOT NULL,
    CONSTRAINT matter_groups_role_check CHECK ((role = ANY (ARRAY['owner'::text, 'editor'::text, 'viewer'::text])))
);

ALTER TABLE ONLY core.matter_groups
    ADD CONSTRAINT matter_groups_pkey PRIMARY KEY (firm_id, matter_id, group_id);

ALTER TABLE ONLY core.matter_groups
    ADD CONSTRAINT matter_groups_firm_id_group_id_fkey FOREIGN KEY (firm_id, group_id) REFERENCES core.groups(firm_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY core.matter_groups
    ADD CONSTRAINT matter_groups_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id) ON DELETE CASCADE;

CREATE INDEX matter_groups_firm_id_group_id_idx ON core.matter_groups USING btree (firm_id, group_id);

ALTER TABLE core.matter_groups ENABLE ROW LEVEL SECURITY;

CREATE POLICY owner_adds ON core.matter_groups FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY owner_changes ON core.matter_groups FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY owner_removes ON core.matter_groups FOR DELETE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY visible ON core.matter_groups FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = matter_groups.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = matter_groups.matter_id))))));

CREATE TRIGGER matter_groups_changed AFTER INSERT OR DELETE OR UPDATE ON core.matter_groups FOR EACH ROW EXECUTE FUNCTION core.refresh_group_trigger();

GRANT INSERT(firm_id) ON TABLE core.matter_groups TO app_core;

GRANT INSERT(group_id) ON TABLE core.matter_groups TO app_core;

GRANT INSERT(matter_id) ON TABLE core.matter_groups TO app_core;

GRANT INSERT(role),UPDATE(role) ON TABLE core.matter_groups TO app_core;

GRANT SELECT,DELETE ON TABLE core.matter_groups TO app_core;

-- core.matter_members
CREATE TABLE core.matter_members (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    person_id uuid NOT NULL,
    role text NOT NULL,
    CONSTRAINT matter_members_role_check CHECK ((role = ANY (ARRAY['owner'::text, 'editor'::text, 'viewer'::text])))
);

ALTER TABLE ONLY core.matter_members
    ADD CONSTRAINT matter_members_pkey PRIMARY KEY (firm_id, matter_id, person_id);

ALTER TABLE ONLY core.matter_members
    ADD CONSTRAINT matter_members_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY core.matter_members
    ADD CONSTRAINT matter_members_firm_id_person_id_fkey FOREIGN KEY (firm_id, person_id) REFERENCES core.people(firm_id, id);

CREATE INDEX matter_members_by_person ON core.matter_members USING btree (firm_id, person_id);

ALTER TABLE core.matter_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY owner_adds ON core.matter_members FOR INSERT TO app_core WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY owner_changes ON core.matter_members FOR UPDATE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY owner_removes ON core.matter_members FOR DELETE TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND core.is_owner(matter_id)));

CREATE POLICY visible ON core.matter_members FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = matter_members.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = matter_members.matter_id))))));

CREATE TRIGGER keep_apart BEFORE INSERT OR UPDATE ON core.matter_members FOR EACH ROW EXECUTE FUNCTION core.keep_reviewers_apart();

CREATE TRIGGER members_changed AFTER INSERT OR DELETE OR UPDATE ON core.matter_members FOR EACH ROW EXECUTE FUNCTION core.refresh_access_trigger();

GRANT INSERT(firm_id) ON TABLE core.matter_members TO app_core;

GRANT INSERT(matter_id) ON TABLE core.matter_members TO app_core;

GRANT INSERT(person_id) ON TABLE core.matter_members TO app_core;

GRANT INSERT(role),UPDATE(role) ON TABLE core.matter_members TO app_core;

GRANT SELECT,DELETE ON TABLE core.matter_members TO app_core;

-- core.work
CREATE TABLE core.work (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    started_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone DEFAULT (now() + '14 days'::interval) NOT NULL,
    ended boolean DEFAULT false NOT NULL
);

ALTER TABLE ONLY core.work
    ADD CONSTRAINT work_pkey PRIMARY KEY (id);

ALTER TABLE ONLY core.work
    ADD CONSTRAINT work_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id);

ALTER TABLE core.work ENABLE ROW LEVEL SECURITY;

CREATE POLICY erase ON core.work TO core_erase USING (true) WITH CHECK (true);

CREATE POLICY erasing_only ON core.work AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));

CREATE POLICY finish ON core.work FOR UPDATE TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY own ON core.work FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (started_by = ( SELECT core.me() AS me))));

CREATE POLICY start ON core.work FOR INSERT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control WITH CHECK (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (started_by = ( SELECT core.me() AS me)) AND (NOT ended) AND core.can_edit(matter_id)));

GRANT UPDATE(ended) ON TABLE core.work TO app_core;

GRANT INSERT(firm_id) ON TABLE core.work TO app_core;
GRANT SELECT(firm_id) ON TABLE core.work TO core_erase;

GRANT INSERT(id) ON TABLE core.work TO app_core;

GRANT INSERT(matter_id) ON TABLE core.work TO app_core;
GRANT SELECT(matter_id) ON TABLE core.work TO core_erase;

GRANT INSERT(started_by) ON TABLE core.work TO app_core;

GRANT SELECT ON TABLE core.work TO app_core;
GRANT DELETE ON TABLE core.work TO core_erase;

-- Keys and row rules that need tables made after their own
ALTER TABLE ONLY core.ethical_walls
    ADD CONSTRAINT ethical_walls_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY core.files
    ADD CONSTRAINT files_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id);

ALTER TABLE ONLY core.files
    ADD CONSTRAINT files_firm_id_matter_id_folder_id_fkey FOREIGN KEY (firm_id, matter_id, folder_id) REFERENCES core.folders(firm_id, matter_id, id);

ALTER TABLE ONLY core.folders
    ADD CONSTRAINT folders_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id);

ALTER TABLE ONLY core.library_items
    ADD CONSTRAINT library_items_id_live_version_fkey FOREIGN KEY (id, live_version) REFERENCES core.library_versions(item_id, id);

ALTER TABLE ONLY core.matter_access
    ADD CONSTRAINT matter_access_firm_id_matter_id_fkey FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters(firm_id, id) ON DELETE CASCADE;

CREATE POLICY visible ON core.clients FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ((EXISTS ( SELECT 1
   FROM (core.matter_access a
     JOIN core.matters p ON (((p.firm_id = a.firm_id) AND (p.id = a.matter_id))))
  WHERE ((a.firm_id = clients.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (p.client_id = clients.id)))) OR ((created_by = ( SELECT core.me() AS me)) AND (NOT (EXISTS ( SELECT 1
   FROM core.matters p
  WHERE ((p.firm_id = clients.firm_id) AND (p.client_id = clients.id))))) AND core.can_see_client(id)))));

CREATE POLICY visible ON core.deletions FOR SELECT TO app_core USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ((EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = deletions.firm_id) AND (a.matter_id = deletions.matter_id) AND (a.person_id = ( SELECT core.me() AS me))))) OR core.owns_in_trash(matter_id) OR (( SELECT core.am_admin() AS am_admin) AND (NOT core.walled(firm_id, ( SELECT core.me() AS me), client_id, matter_id))))));

CREATE POLICY visible ON core.files FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = files.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = files.matter_id)))) AND (id <> ALL (( SELECT core.trashed_files() AS trashed_files)::uuid[]))));

CREATE POLICY visible ON core.folders FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND (EXISTS ( SELECT 1
   FROM core.matter_access a
  WHERE ((a.firm_id = folders.firm_id) AND (a.person_id = ( SELECT core.me() AS me)) AND (a.matter_id = folders.matter_id))))));

CREATE POLICY visible ON core.library_items FOR SELECT TO app_core, app_research, app_agents, app_ingest, app_search, app_modelgw, app_corpus, app_control USING (((firm_id = ( SELECT core.my_firm() AS my_firm)) AND ( SELECT core.is_member() AS is_member) AND (EXISTS ( SELECT 1
   FROM core.library_versions v
  WHERE (v.item_id = library_items.id)))));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
           WHERE n.nspname = 'core' AND c.relkind IN ('v', 'r', 'p') AND c.relname <> 'migrations' AND NOT c.relispartition
           ORDER BY c.relkind = 'v' DESC LOOP
    EXECUTE format(CASE r.relkind WHEN 'v' THEN 'DROP VIEW IF EXISTS core.%I CASCADE' ELSE 'DROP TABLE IF EXISTS core.%I CASCADE' END, r.relname);
  END LOOP;
  FOR r IN SELECT p.oid::regprocedure AS f FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'core' LOOP
    EXECUTE format('DROP FUNCTION IF EXISTS %s CASCADE', r.f);
  END LOOP;
END $$;
-- +goose StatementEnd
