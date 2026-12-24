-- +goose Up
-- Moving business steps into Go, sixth area: the trash and deletion requests are
-- now Go, in services/core/internal/deletion. Core may read and write deletion
-- records itself. The database keeps, whatever Go sends:
--  * core.keep_deletion_rules allows only these steps: an editor trashes or
--    restores a file; an owner asks for or withdraws a matter's deletion; an
--    admin who did not ask, and is not walled from the matter, approves or
--    refuses; whoever owned a matter brings it back from the trash. Nothing
--    goes to the trash while a legal hold applies.
--  * a deletion record takes the matter's and client's names, and the day it is
--    erased, from the database itself (core.fill_deletion);
--  * whenever a matter's deletion changes state its access is rebuilt
--    (core.refresh_on_deletion), so a matter in the trash is closed at once on
--    every path, erasing included.
-- core.file_trash stays a function: it reads files the row rules hide, which
-- is what the trash is.

-- +goose StatementBegin
CREATE FUNCTION core.fill_deletion() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.fill_deletion() FROM PUBLIC;
CREATE TRIGGER fill BEFORE INSERT ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.fill_deletion();

-- +goose StatementBegin
CREATE FUNCTION core.keep_deletion_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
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
-- +goose StatementEnd
CREATE TRIGGER keep_rules BEFORE INSERT OR UPDATE ON core.deletions FOR EACH ROW EXECUTE FUNCTION core.keep_deletion_rules();

-- +goose StatementBegin
CREATE FUNCTION core.refresh_on_deletion() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.refresh_matter(NEW.firm_id, NEW.matter_id);
  RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.refresh_on_deletion() FROM PUBLIC;
CREATE TRIGGER refresh_access AFTER UPDATE OF state ON core.deletions FOR EACH ROW
  WHEN (NEW.file_id IS NULL AND OLD.state IS DISTINCT FROM NEW.state) EXECUTE FUNCTION core.refresh_on_deletion();

GRANT EXECUTE ON FUNCTION core.held(uuid, uuid, uuid), core.hidden_from_me(uuid, uuid), core.owns_in_trash(uuid), core.walled(uuid, uuid, uuid, uuid) TO app_core; -- each only answers yes or no
GRANT SELECT, INSERT (firm_id, matter_id, file_id, state, asked_by), UPDATE (state, decided_by, decided_at, erase_after) ON core.deletions TO app_core;
CREATE POLICY visible ON core.deletions FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (
  EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = deletions.firm_id AND a.matter_id = deletions.matter_id AND a.person_id = (SELECT core.me()))
  OR core.owns_in_trash(matter_id)
  OR ((SELECT core.am_admin()) AND NOT core.walled(firm_id, (SELECT core.me()), client_id, matter_id))));
CREATE POLICY ask ON core.deletions FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND asked_by = (SELECT core.me()));
CREATE POLICY change ON core.deletions FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()));
GRANT UPDATE (trash_days) ON core.firms TO app_core;

DROP FUNCTION core.trash_file(uuid, uuid);
DROP FUNCTION core.restore_file(uuid, uuid);
DROP FUNCTION core.restore_matter(uuid);
DROP FUNCTION core.my_trash();
DROP FUNCTION core.set_trash_days(integer);
DROP FUNCTION core.ask_deletion(uuid);
DROP FUNCTION core.decide_deletion(uuid, boolean);
DROP FUNCTION core.withdraw_deletion(uuid);
DROP FUNCTION core.deletion_of(uuid);
DROP FUNCTION core.list_deletions();

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.trash_file(p_matter uuid, p_file uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE p core.matters;
BEGIN
  IF NOT core.can_edit(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  p := core.lock_matter(core.my_firm(), p_matter);
  PERFORM 1 FROM core.files WHERE firm_id = p.firm_id AND matter_id = p.id AND id = p_file;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF core.held(p.firm_id, p.client_id, p.id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  INSERT INTO core.deletions (firm_id, matter_id, client_id, file_id, matter, client, state, asked_by, erase_after)
    SELECT p.firm_id, p.id, p.client_id, p_file, p.name, c.name, 'trash', core.me(), now() + make_interval(days => f.trash_days)
    FROM core.clients c JOIN core.firms f ON f.id = c.firm_id WHERE c.firm_id = p.firm_id AND c.id = p.client_id ON CONFLICT DO NOTHING;
  IF NOT FOUND THEN RETURN; END IF;
  UPDATE core.files SET folder_id = NULL WHERE firm_id = p.firm_id AND id = p_file; -- so that its folder can be deleted
  PERFORM core.note_change(p.id, 'file.trashed', jsonb_build_object('file', p_file));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.trash_file(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.trash_file(uuid, uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.restore_file(p_matter uuid, p_file uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT core.can_edit(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND matter_id = p_matter AND file_id = p_file AND state = 'trash';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(p_matter, 'file.restored', jsonb_build_object('file', p_file));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.restore_file(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.restore_file(uuid, uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.restore_matter(p_matter uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT core.owns_in_trash(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND matter_id = p_matter AND file_id IS NULL AND state = 'trash';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.refresh_matter(core.my_firm(), p_matter);
  PERFORM core.note_change(p_matter, 'deletion.restored', '{}');
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.restore_matter(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.restore_matter(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.my_trash()
 RETURNS TABLE(matter uuid, matter_name text, client text, erase_after timestamp with time zone)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  SELECT matter_id, matter, client, erase_after FROM core.deletions WHERE firm_id = core.my_firm() AND file_id IS NULL AND state = 'trash' AND core.owns_in_trash(matter_id) ORDER BY erase_after $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.my_trash() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.my_trash() TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_trash_days(p_days integer)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.firms SET trash_days = p_days WHERE id = core.my_firm();
  PERFORM core.note_change(NULL, 'deletion.days', jsonb_build_object('days', p_days));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_trash_days(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_trash_days(integer) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.ask_deletion(p_matter uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE p core.matters;
BEGIN
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  p := core.lock_matter(core.my_firm(), p_matter);
  IF core.held(p.firm_id, p.client_id, p.id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p.firm_id AND matter_id = p.id AND file_id IS NULL AND state = 'asked') THEN RETURN; END IF;
  INSERT INTO core.deletions (firm_id, matter_id, client_id, matter, client, state, asked_by)
    SELECT p.firm_id, p.id, p.client_id, p.name, c.name, 'asked', core.me() FROM core.clients c WHERE c.firm_id = p.firm_id AND c.id = p.client_id;
  PERFORM core.note_change(p.id, 'deletion.asked', '{}');
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.ask_deletion(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.ask_deletion(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.decide_deletion(p_id uuid, p_approve boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE d core.deletions;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO d FROM core.deletions WHERE firm_id = core.my_firm() AND id = p_id AND file_id IS NULL AND state = 'asked';
  IF NOT FOUND OR core.hidden_from_me(d.client_id, d.matter_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF d.asked_by = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
  PERFORM core.lock_matter(d.firm_id, d.matter_id);
  IF p_approve AND core.held(d.firm_id, d.client_id, d.matter_id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  UPDATE core.deletions SET state = CASE WHEN p_approve THEN 'trash' ELSE 'refused' END, decided_by = core.me(), decided_at = now(),
    erase_after = CASE WHEN p_approve THEN now() + (SELECT make_interval(days => trash_days) FROM core.firms WHERE id = d.firm_id) END WHERE id = d.id AND state = 'asked';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.refresh_matter(d.firm_id, d.matter_id);
  PERFORM core.note_change(d.matter_id, CASE WHEN p_approve THEN 'deletion.approved' ELSE 'deletion.refused' END, '{}');
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.decide_deletion(uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.decide_deletion(uuid, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.withdraw_deletion(p_matter uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT core.is_owner(p_matter) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND matter_id = p_matter AND file_id IS NULL AND state = 'asked';
  IF FOUND THEN PERFORM core.note_change(p_matter, 'deletion.withdrawn', '{}'); END IF;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.withdraw_deletion(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.withdraw_deletion(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.deletion_of(p_matter uuid)
 RETURNS TABLE(held boolean, asked_by text, asked_at timestamp with time zone, trash_days integer)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  SELECT core.held(p.firm_id, p.client_id, p.id), coalesce(nullif(u.name, ''), u.email), d.asked_at, f.trash_days FROM core.matters p JOIN core.firms f ON f.id = p.firm_id
    LEFT JOIN core.deletions d ON d.firm_id = p.firm_id AND d.matter_id = p.id AND d.file_id IS NULL AND d.state = 'asked' LEFT JOIN core.people u ON u.firm_id = d.firm_id AND u.id = d.asked_by
    WHERE p.firm_id = core.my_firm() AND p.id = p_matter AND core.is_owner(p_matter) $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.deletion_of(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.deletion_of(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.list_deletions()
 RETURNS TABLE(id uuid, state text, is_file boolean, matter text, client text, asked_by text, asked_at timestamp with time zone, mine boolean, decided_by text, decided_at timestamp with time zone, erase_after timestamp with time zone, erased_at timestamp with time zone, held boolean, counts jsonb)
 LANGUAGE plpgsql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT d.id, d.state, d.file_id IS NOT NULL, d.matter, d.client, coalesce(nullif(a.name, ''), a.email), d.asked_at, d.asked_by = core.me(), coalesce(nullif(b.name, ''), b.email), d.decided_at, d.erase_after, d.erased_at,
      core.held(d.firm_id, d.client_id, d.matter_id), d.counts
    FROM core.deletions d LEFT JOIN core.people a ON a.firm_id = d.firm_id AND a.id = d.asked_by LEFT JOIN core.people b ON b.firm_id = d.firm_id AND b.id = d.decided_by
    WHERE d.firm_id = core.my_firm() AND (d.file_id IS NULL AND d.state IN ('asked','trash','erasing','erased') OR d.state = 'erased') AND NOT core.walled(d.firm_id, core.me(), d.client_id, d.matter_id)
    ORDER BY d.erased_at DESC NULLS FIRST, d.asked_at DESC LIMIT 500;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.list_deletions() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.list_deletions() TO app_core;
REVOKE UPDATE (trash_days) ON core.firms FROM app_core;
DROP POLICY change ON core.deletions;
DROP POLICY ask ON core.deletions;
DROP POLICY visible ON core.deletions;
REVOKE SELECT, INSERT (firm_id, matter_id, file_id, state, asked_by), UPDATE (state, decided_by, decided_at, erase_after) ON core.deletions FROM app_core;
REVOKE EXECUTE ON FUNCTION core.held(uuid, uuid, uuid), core.hidden_from_me(uuid, uuid), core.owns_in_trash(uuid), core.walled(uuid, uuid, uuid, uuid) FROM app_core;
DROP TRIGGER refresh_access ON core.deletions;
DROP FUNCTION core.refresh_on_deletion();
DROP TRIGGER keep_rules ON core.deletions;
DROP FUNCTION core.keep_deletion_rules();
DROP TRIGGER fill ON core.deletions;
DROP FUNCTION core.fill_deletion();
