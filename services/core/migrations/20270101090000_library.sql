-- +goose Up
-- The firm library: templates, clauses and playbooks. An item has versions, and a
-- version never changes once it is written. Only an approved version is offered to
-- lawyers and the AI. It belongs to the firm, not to a matter, and outlives both.
ALTER TABLE core.people ADD COLUMN is_library_approver boolean NOT NULL DEFAULT false;
CREATE TABLE core.library_items (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL REFERENCES core.firms, kind text NOT NULL CHECK (kind IN ('template','clause','playbook')),
  owner_id uuid NOT NULL, live_version uuid, retired_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (firm_id, id), FOREIGN KEY (firm_id, owner_id) REFERENCES core.people (firm_id, id));
CREATE TABLE core.library_versions (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, item_id uuid NOT NULL, number int NOT NULL, title text NOT NULL CHECK (title <> ''), about text NOT NULL DEFAULT '',
  body jsonb NOT NULL, from_matter boolean NOT NULL DEFAULT false, -- which matter is never kept
  state text NOT NULL DEFAULT 'suggested' CHECK (state IN ('suggested','approved','refused','withdrawn')),
  made_by uuid NOT NULL, made_at timestamptz NOT NULL DEFAULT now(), decided_by uuid, decided_at timestamptz, note text NOT NULL DEFAULT '', review_by date,
  UNIQUE (item_id, number), UNIQUE (item_id, id), FOREIGN KEY (firm_id, item_id) REFERENCES core.library_items (firm_id, id), FOREIGN KEY (firm_id, made_by) REFERENCES core.people (firm_id, id),
  CHECK (decided_by IS DISTINCT FROM made_by), CHECK ((state IN ('approved','refused')) = (decided_by IS NOT NULL)), CHECK (state <> 'approved' OR review_by IS NOT NULL));
ALTER TABLE core.library_items ADD FOREIGN KEY (id, live_version) REFERENCES core.library_versions (item_id, id);
CREATE INDEX ON core.library_items (firm_id, kind);
CREATE INDEX ON core.library_versions (firm_id) WHERE state = 'suggested';
ALTER TABLE core.library_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.library_versions ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
CREATE FUNCTION core.is_library_approver() RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active AND is_library_approver) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.is_member() RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active AND NOT is_reviewer) $$;
-- +goose StatementEnd
-- Everyone in the firm sees what was approved. A suggestion is seen by whoever
-- made it and by the approvers.
CREATE POLICY visible ON core.library_versions FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.is_member()) AND (state = 'approved' OR made_by = (SELECT core.me()) OR (SELECT core.is_library_approver())));
CREATE POLICY visible ON core.library_items FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.is_member()) AND EXISTS (SELECT 1 FROM core.library_versions v WHERE v.item_id = library_items.id));
GRANT SELECT ON core.library_items, core.library_versions TO app_core;
-- A version's words never change. Only the decision about it is added.
-- +goose StatementBegin
CREATE FUNCTION core.keep_version() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
  IF OLD.state <> 'suggested' OR (OLD.id, OLD.firm_id, OLD.item_id, OLD.number, OLD.title, OLD.about, OLD.body, OLD.from_matter, OLD.made_by, OLD.made_at)
      IS DISTINCT FROM (NEW.id, NEW.firm_id, NEW.item_id, NEW.number, NEW.title, NEW.about, NEW.body, NEW.from_matter, NEW.made_by, NEW.made_at) THEN
    RAISE EXCEPTION 'a version cannot be changed' USING ERRCODE = '23514'; END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER never_changed BEFORE UPDATE ON core.library_versions FOR EACH ROW EXECUTE FUNCTION core.keep_version();
-- +goose StatementBegin
CREATE FUNCTION core.set_library_approver(p_person uuid, p_on boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.people SET is_library_approver = p_on WHERE firm_id = core.my_firm() AND id = p_person AND NOT is_reviewer;
  IF NOT FOUND THEN RAISE EXCEPTION 'no such person' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'person.approver', jsonb_build_object('person', p_person, 'in', p_on));
END $$;
-- +goose StatementEnd
-- A new item, or a new version of one. The same version ID again changes nothing.
-- +goose StatementBegin
CREATE FUNCTION core.library_suggest(p_item uuid, p_version uuid, p_kind text, p_title text, p_about text, p_body jsonb, p_from_matter boolean, p_new boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.library_withdraw(p_version uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE item uuid;
BEGIN
  UPDATE core.library_versions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND id = p_version AND made_by = core.me() AND state = 'suggested' RETURNING item_id INTO item;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, 'library.withdrawn', jsonb_build_object('item', item, 'version', p_version));
END $$;
-- +goose StatementEnd
-- An approver decides about someone else's version. An older version can never
-- replace a newer one that was approved in the meantime.
-- +goose StatementBegin
CREATE FUNCTION core.library_decide(p_version uuid, p_approve boolean, p_note text, p_review_by date) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
END $$;
-- +goose StatementEnd
-- A retired item is offered to nobody. Old drafts keep the version they used.
-- +goose StatementBegin
CREATE FUNCTION core.library_retire(p_item uuid, p_on boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT core.is_library_approver() THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.library_items SET retired_at = CASE WHEN p_on THEN coalesce(retired_at, now()) END WHERE firm_id = core.my_firm() AND id = p_item AND live_version IS NOT NULL;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(NULL, CASE WHEN p_on THEN 'library.retired' ELSE 'library.returned' END, jsonb_build_object('item', p_item));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.library_owner(p_item uuid, p_person uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM core.library_items WHERE firm_id = core.my_firm() AND id = p_item AND (owner_id = core.me() OR core.is_library_approver())) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF NOT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = p_person AND active AND NOT is_reviewer) THEN RAISE EXCEPTION 'no such person' USING ERRCODE = '23503'; END IF;
  UPDATE core.library_items SET owner_id = p_person WHERE id = p_item;
  PERFORM core.note_change(NULL, 'library.owner', jsonb_build_object('item', p_item, 'person', p_person));
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.is_library_approver(), core.is_member(), core.keep_version(), core.set_library_approver(uuid,boolean), core.library_suggest(uuid,uuid,text,text,text,jsonb,boolean,boolean), core.library_withdraw(uuid), core.library_decide(uuid,boolean,text,date), core.library_retire(uuid,boolean), core.library_owner(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.is_library_approver(), core.is_member(), core.set_library_approver(uuid,boolean), core.library_suggest(uuid,uuid,text,text,text,jsonb,boolean,boolean), core.library_withdraw(uuid), core.library_decide(uuid,boolean,text,date), core.library_retire(uuid,boolean), core.library_owner(uuid,uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.library_owner(uuid,uuid), core.library_retire(uuid,boolean), core.library_decide(uuid,boolean,text,date), core.library_withdraw(uuid), core.library_suggest(uuid,uuid,text,text,text,jsonb,boolean,boolean), core.set_library_approver(uuid,boolean);
ALTER TABLE core.library_items DROP CONSTRAINT library_items_id_live_version_fkey;
DROP POLICY visible ON core.library_items;
DROP TABLE core.library_versions, core.library_items;
DROP FUNCTION core.keep_version(), core.is_member(), core.is_library_approver();
ALTER TABLE core.people DROP COLUMN is_library_approver;
