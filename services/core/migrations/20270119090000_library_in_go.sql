-- +goose Up
-- Moving business steps into Go, third area: the firm library's steps are now Go,
-- in services/core/internal/library. Core may now add items and versions and
-- change their state itself. The database keeps the rules that make the library
-- safe to trust, whatever the Go code does:
--  * core.may_suggest says who may add a version to an item: its owner while it
--    has none, anyone once one is approved, an approver, or someone who already
--    suggested one. It has an owner's rights because an item no approved version
--    describes is hidden from everyone but those people.
--  * core.keep_library_rules refuses a change that breaks a rule: only the author
--    withdraws, only an approver who is not the author decides, approves, retires
--    or brings back, and only the owner or an approver hands an item on, to an
--    active colleague. core.keep_version still keeps a version's words as they are.
--  * Only an admin marks someone as an approver, and never one of our reviewers.
-- +goose StatementBegin
CREATE FUNCTION core.may_suggest(p_item uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT core.is_member() AND EXISTS (SELECT 1 FROM core.library_items i WHERE i.firm_id = core.my_firm() AND i.id = p_item AND (
    i.live_version IS NOT NULL OR core.is_library_approver()
    OR EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = i.id AND v.made_by = core.me())
    OR (i.owner_id = core.me() AND NOT EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = i.id)))) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.may_suggest(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.may_suggest(uuid) TO app_core;

-- +goose StatementBegin
CREATE FUNCTION core.keep_library_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, core AS $$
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
-- +goose StatementEnd
CREATE TRIGGER keep_rules BEFORE UPDATE ON core.library_items FOR EACH ROW EXECUTE FUNCTION core.keep_library_rules();
CREATE TRIGGER keep_rules BEFORE UPDATE ON core.library_versions FOR EACH ROW EXECUTE FUNCTION core.keep_library_rules();

GRANT INSERT (id, firm_id, kind, owner_id), UPDATE (live_version, retired_at, owner_id) ON core.library_items TO app_core;
GRANT INSERT (id, firm_id, item_id, number, title, about, body, from_matter, made_by), UPDATE (state, decided_by, decided_at, note, review_by) ON core.library_versions TO app_core;
CREATE POLICY add_own ON core.library_items FOR INSERT TO app_core
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.is_member()) AND owner_id = (SELECT core.me()));
CREATE POLICY change ON core.library_items FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.is_member()));
CREATE POLICY suggest ON core.library_versions FOR INSERT TO app_core
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND made_by = (SELECT core.me()) AND core.may_suggest(item_id));
CREATE POLICY change ON core.library_versions FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.is_member()));

GRANT UPDATE (is_library_approver) ON core.people TO app_core;
CREATE POLICY admins_change ON core.people FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()) AND NOT is_reviewer);

DROP FUNCTION core.library_suggest(uuid, uuid, text, text, text, jsonb, boolean, boolean);
DROP FUNCTION core.library_decide(uuid, boolean, text, date);
DROP FUNCTION core.library_owner(uuid, uuid);
DROP FUNCTION core.library_retire(uuid, boolean);
DROP FUNCTION core.library_withdraw(uuid);
DROP FUNCTION core.set_library_approver(uuid, boolean);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.library_suggest(p_item uuid, p_version uuid, p_kind text, p_title text, p_about text, p_body jsonb, p_from_matter boolean, p_new boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE i core.library_items;
BEGIN
  IF NOT core.is_member() THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF EXISTS (SELECT 1 FROM core.library_versions WHERE id = p_version AND item_id = p_item AND firm_id = core.my_firm() AND made_by = core.me()) THEN RETURN; END IF;
  IF p_new THEN INSERT INTO core.library_items (id, firm_id, kind, owner_id) VALUES (p_item, core.my_firm(), p_kind, core.me()); END IF;
  SELECT * INTO i FROM core.library_items WHERE firm_id = core.my_firm() AND id = p_item FOR UPDATE;
  IF NOT FOUND OR NOT (p_new OR i.live_version IS NOT NULL OR core.is_library_approver() OR EXISTS (SELECT 1 FROM core.library_versions WHERE item_id = p_item AND made_by = core.me())) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF i.kind <> p_kind THEN RAISE EXCEPTION 'another kind' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.library_versions (id, firm_id, item_id, number, title, about, body, from_matter, made_by)
    SELECT p_version, i.firm_id, p_item, coalesce(max(number), 0) + 1, p_title, p_about, p_body, p_from_matter, core.me() FROM core.library_versions WHERE item_id = p_item;
  PERFORM core.note_change(NULL, 'library.suggested', jsonb_build_object('item', p_item, 'version', p_version, 'kind', p_kind));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.library_suggest(uuid, uuid, text, text, text, jsonb, boolean, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.library_suggest(uuid, uuid, text, text, text, jsonb, boolean, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.library_decide(p_version uuid, p_approve boolean, p_note text, p_review_by date)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE v core.library_versions; i core.library_items;
BEGIN
  IF NOT core.is_library_approver() THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  SELECT x.* INTO i FROM core.library_items x JOIN core.library_versions y ON y.item_id = x.id WHERE y.id = p_version AND x.firm_id = core.my_firm() FOR UPDATE OF x;
  SELECT * INTO v FROM core.library_versions WHERE firm_id = core.my_firm() AND id = p_version AND state = 'suggested' FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF v.made_by = core.me() THEN RAISE EXCEPTION 'someone else decides' USING ERRCODE = '23514'; END IF;
  IF p_approve AND v.number < (SELECT number FROM core.library_versions WHERE id = i.live_version) THEN RAISE EXCEPTION 'a newer version is approved' USING ERRCODE = '23505'; END IF;
  IF p_approve AND p_review_by <= (now() AT TIME ZONE 'Asia/Kolkata')::date THEN RAISE EXCEPTION 'that day is over' USING ERRCODE = '23514'; END IF;
  UPDATE core.library_versions SET state = CASE WHEN p_approve THEN 'approved' ELSE 'refused' END, decided_by = core.me(), decided_at = now(), note = p_note, review_by = CASE WHEN p_approve THEN p_review_by END WHERE id = p_version;
  IF p_approve THEN UPDATE core.library_items SET live_version = p_version WHERE id = i.id; END IF;
  PERFORM core.note_change(NULL, CASE WHEN p_approve THEN 'library.approved' ELSE 'library.refused' END, jsonb_build_object('item', i.id, 'version', p_version, 'kind', i.kind));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.library_decide(uuid, boolean, text, date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.library_decide(uuid, boolean, text, date) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.library_owner(p_item uuid, p_person uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.library_items WHERE firm_id = core.my_firm() AND id = p_item AND (owner_id = core.me() OR core.is_library_approver())) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active AND NOT is_reviewer) THEN RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
  UPDATE core.library_items SET owner_id = p_person WHERE id = p_item;
  PERFORM core.note_change(NULL, 'library.owner', jsonb_build_object('item', p_item, 'person', p_person));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.library_owner(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.library_owner(uuid, uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.library_retire(p_item uuid, p_on boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  IF NOT core.is_library_approver() THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.library_items SET retired_at = CASE WHEN p_on THEN coalesce(retired_at, now()) END WHERE firm_id = core.my_firm() AND id = p_item AND live_version IS NOT NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, CASE WHEN p_on THEN 'library.retired' ELSE 'library.returned' END, jsonb_build_object('item', p_item));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.library_retire(uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.library_retire(uuid, boolean) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.library_withdraw(p_version uuid)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE item uuid;
BEGIN
  UPDATE core.library_versions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND id = p_version AND made_by = core.me() AND state = 'suggested' RETURNING item_id INTO item;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'library.withdrawn', jsonb_build_object('item', item, 'version', p_version));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.library_withdraw(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.library_withdraw(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.set_library_approver(p_person uuid, p_on boolean)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.people SET is_library_approver = p_on WHERE firm_id = core.my_firm() AND id = p_person AND NOT is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'person.approver', jsonb_build_object('person', p_person, 'in', p_on));
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.set_library_approver(uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.set_library_approver(uuid, boolean) TO app_core;
DROP POLICY admins_change ON core.people;
REVOKE UPDATE (is_library_approver) ON core.people FROM app_core;
DROP POLICY change ON core.library_versions;
DROP POLICY suggest ON core.library_versions;
DROP POLICY change ON core.library_items;
DROP POLICY add_own ON core.library_items;
REVOKE INSERT (id, firm_id, item_id, number, title, about, body, from_matter, made_by), UPDATE (state, decided_by, decided_at, note, review_by) ON core.library_versions FROM app_core;
REVOKE INSERT (id, firm_id, kind, owner_id), UPDATE (live_version, retired_at, owner_id) ON core.library_items FROM app_core;
DROP TRIGGER keep_rules ON core.library_versions;
DROP TRIGGER keep_rules ON core.library_items;
DROP FUNCTION core.keep_library_rules();
DROP FUNCTION core.may_suggest(uuid);
