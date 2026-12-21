-- +goose Up
-- Deleting, in four steps: ask, approve, trash, erase. One row is the request, the
-- time in the trash and, in the end, the record that it was erased. It has no link
-- to the matter, because it outlives it.
ALTER TABLE core.firms ADD COLUMN trash_days int NOT NULL DEFAULT 30 CHECK (trash_days BETWEEN 1 AND 365);
CREATE TABLE core.deletions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(), firm_id uuid NOT NULL REFERENCES core.firms, project_id uuid NOT NULL, client_id uuid NOT NULL, document_id uuid,
  matter text NOT NULL, client text NOT NULL,
  state text NOT NULL CHECK (state IN ('asked','withdrawn','refused','trash','restored','erasing','erased')),
  asked_by uuid NOT NULL, asked_at timestamptz NOT NULL DEFAULT now(), decided_by uuid, decided_at timestamptz,
  erase_after timestamptz, erased_at timestamptz, counts jsonb NOT NULL DEFAULT '{}',
  CHECK (document_id IS NOT NULL OR decided_by IS DISTINCT FROM asked_by),
  CHECK (state NOT IN ('trash','erasing','erased') OR erase_after IS NOT NULL AND (document_id IS NOT NULL OR decided_by IS NOT NULL)));
CREATE UNIQUE INDEX one_for_matter ON core.deletions (firm_id, project_id) WHERE document_id IS NULL AND state IN ('asked','trash','erasing');
CREATE UNIQUE INDEX one_for_file ON core.deletions (firm_id, document_id) WHERE state IN ('trash','erasing');
CREATE INDEX ON core.deletions (firm_id, project_id);
CREATE INDEX ON core.deletions (erase_after) WHERE state IN ('trash','erasing');
CREATE TABLE core.holds (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL REFERENCES core.firms, client_id uuid, project_id uuid, name text NOT NULL, client text NOT NULL, reason text NOT NULL CHECK (reason <> ''),
  placed_by uuid NOT NULL, placed_at timestamptz NOT NULL DEFAULT now(), lift_asked_by uuid, lift_asked_at timestamptz, lifted_by uuid, lifted_at timestamptz,
  CHECK (num_nonnulls(client_id, project_id) = 1), CHECK (lifted_by IS NULL OR lifted_by <> lift_asked_by), CHECK ((lifted_at IS NULL) = (lifted_by IS NULL)));
CREATE UNIQUE INDEX one_open_hold ON core.holds (firm_id, client_id, project_id) NULLS NOT DISTINCT WHERE lifted_at IS NULL;
-- Nobody reads these directly. The functions below decide who sees what.
ALTER TABLE core.deletions ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.holds ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
CREATE FUNCTION core.in_trash(p_firm uuid, p_project uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p_firm AND project_id = p_project AND document_id IS NULL AND state IN ('trash','erasing')) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.held(p_firm uuid, p_client uuid, p_project uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.holds WHERE firm_id = p_firm AND lifted_at IS NULL AND (client_id = p_client OR project_id = p_project)) $$;
-- +goose StatementEnd
-- Files in the trash, of matters this person can open. Every place that shows a
-- file or its words leaves these out, so a file is gone the moment it is trashed.
-- +goose StatementBegin
CREATE FUNCTION core.trashed_files() RETURNS uuid[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT coalesce(array_agg(d.document_id), '{}') FROM core.deletions d JOIN core.project_access a ON a.firm_id = d.firm_id AND a.project_id = d.project_id AND a.user_id = core.me()
  WHERE d.firm_id = core.my_firm() AND d.document_id IS NOT NULL AND d.state IN ('trash','erasing') $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_user::text, 0));
  DELETE FROM core.project_access WHERE firm_id = p_firm AND user_id = p_user;
  INSERT INTO core.project_access (firm_id, user_id, project_id, role)
  SELECT p_firm, p_user, p.id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))]
  FROM (SELECT project_id, role FROM core.project_members WHERE firm_id = p_firm AND user_id = p_user
        UNION ALL SELECT pg.project_id, pg.role FROM core.project_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
          WHERE pg.firm_id = p_firm AND gm.user_id = p_user) g
  JOIN core.projects p ON p.firm_id = p_firm AND p.id = g.project_id
  WHERE EXISTS (SELECT 1 FROM core.users u WHERE u.firm_id = p_firm AND u.id = p_user AND u.active)
    AND NOT core.walled(p_firm, p_user, p.client_id, p.id) AND NOT core.in_trash(p_firm, p.id)
  GROUP BY p.id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.matters_without_owner() RETURNS TABLE (project uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.projects p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = p.firm_id AND a.project_id = p.id AND a.role = 'owner')
      AND NOT core.walled(p.firm_id, core.me(), p.client_id, p.id) AND NOT core.in_trash(p.firm_id, p.id)
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- Opens or closes a matter for everyone who is on it.
-- +goose StatementBegin
CREATE FUNCTION core.refresh_matter(p_firm uuid, p_project uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE u uuid;
BEGIN
  FOR u IN SELECT user_id FROM core.project_members WHERE firm_id = p_firm AND project_id = p_project
    UNION SELECT m.user_id FROM core.project_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = p_firm AND g.project_id = p_project ORDER BY 1 LOOP
    PERFORM core.refresh_access(p_firm, u);
  END LOOP;
END $$;
-- +goose StatementEnd
-- Takes the client and the matter for this transaction, always in this order, so a
-- hold and a deletion can never pass each other.
-- +goose StatementBegin
CREATE FUNCTION core.lock_matter(p_firm uuid, p_project uuid) RETURNS core.projects
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE p core.projects;
BEGIN
  SELECT * INTO p FROM core.projects WHERE firm_id = p_firm AND id = p_project;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM 1 FROM core.clients WHERE firm_id = p_firm AND id = p.client_id FOR UPDATE;
  SELECT * INTO p FROM core.projects WHERE firm_id = p_firm AND id = p_project FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  RETURN p;
END $$;
-- +goose StatementEnd

-- The owner asks.
-- +goose StatementBegin
CREATE FUNCTION core.ask_deletion(p_project uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE p core.projects;
BEGIN
  IF NOT core.is_owner(p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  p := core.lock_matter(core.my_firm(), p_project);
  IF core.held(p.firm_id, p.client_id, p.id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = p.firm_id AND project_id = p.id AND document_id IS NULL AND state = 'asked') THEN RETURN; END IF;
  INSERT INTO core.deletions (firm_id, project_id, client_id, matter, client, state, asked_by)
    SELECT p.firm_id, p.id, p.client_id, p.name, c.name, 'asked', core.me() FROM core.clients c WHERE c.firm_id = p.firm_id AND c.id = p.client_id;
  PERFORM core.note_change(p.id, 'deletion.asked', '{}');
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.withdraw_deletion(p_project uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT core.is_owner(p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND project_id = p_project AND document_id IS NULL AND state = 'asked';
  IF FOUND THEN PERFORM core.note_change(p_project, 'deletion.withdrawn', '{}'); END IF;
END $$;
-- +goose StatementEnd
-- A firm admin decides, and never about their own request.
-- +goose StatementBegin
CREATE FUNCTION core.decide_deletion(p_id uuid, p_approve boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d core.deletions;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO d FROM core.deletions WHERE firm_id = core.my_firm() AND id = p_id AND document_id IS NULL AND state = 'asked';
  IF NOT FOUND OR core.hidden_from_me(d.client_id, d.project_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF d.asked_by = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514'; END IF;
  PERFORM core.lock_matter(d.firm_id, d.project_id);
  IF p_approve AND core.held(d.firm_id, d.client_id, d.project_id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  UPDATE core.deletions SET state = CASE WHEN p_approve THEN 'trash' ELSE 'refused' END, decided_by = core.me(), decided_at = now(),
    erase_after = CASE WHEN p_approve THEN now() + (SELECT make_interval(days => trash_days) FROM core.firms WHERE id = d.firm_id) END WHERE id = d.id AND state = 'asked';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.refresh_matter(d.firm_id, d.project_id);
  PERFORM core.note_change(d.project_id, CASE WHEN p_approve THEN 'deletion.approved' ELSE 'deletion.refused' END, '{}');
END $$;
-- +goose StatementEnd
-- Whoever would own the matter if it were not in the trash. A wall still counts.
-- +goose StatementBegin
CREATE FUNCTION core.owns_in_trash(p_project uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT core.in_trash(core.my_firm(), p_project) AND EXISTS (SELECT 1 FROM core.users WHERE firm_id = core.my_firm() AND id = core.me() AND active) AND NOT core.hidden_from_me(NULL, p_project)
    AND (EXISTS (SELECT 1 FROM core.project_members WHERE firm_id = core.my_firm() AND project_id = p_project AND user_id = core.me() AND role = 'owner')
      OR EXISTS (SELECT 1 FROM core.project_groups g JOIN core.group_members m ON m.firm_id = g.firm_id AND m.group_id = g.group_id WHERE g.firm_id = core.my_firm() AND g.project_id = p_project AND g.role = 'owner' AND m.user_id = core.me())) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.my_trash() RETURNS TABLE (project uuid, matter text, client text, erase_after timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT project_id, matter, client, erase_after FROM core.deletions WHERE firm_id = core.my_firm() AND document_id IS NULL AND state = 'trash' AND core.owns_in_trash(project_id) ORDER BY erase_after $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.restore_matter(p_project uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT core.owns_in_trash(p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND project_id = p_project AND document_id IS NULL AND state = 'trash';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.refresh_matter(core.my_firm(), p_project);
  PERFORM core.note_change(p_project, 'deletion.restored', '{}');
END $$;
-- +goose StatementEnd

-- A file needs no approval, only time: anyone who can edit the matter can trash it
-- and bring it back.
-- +goose StatementBegin
CREATE FUNCTION core.trash_file(p_project uuid, p_document uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE p core.projects;
BEGIN
  IF NOT core.can_edit(p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  p := core.lock_matter(core.my_firm(), p_project);
  PERFORM 1 FROM core.documents WHERE firm_id = p.firm_id AND project_id = p.id AND id = p_document;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF core.held(p.firm_id, p.client_id, p.id) THEN RAISE EXCEPTION 'a legal hold applies' USING ERRCODE = '55006'; END IF;
  INSERT INTO core.deletions (firm_id, project_id, client_id, document_id, matter, client, state, asked_by, erase_after)
    SELECT p.firm_id, p.id, p.client_id, p_document, p.name, c.name, 'trash', core.me(), now() + make_interval(days => f.trash_days)
    FROM core.clients c JOIN core.firms f ON f.id = c.firm_id WHERE c.firm_id = p.firm_id AND c.id = p.client_id ON CONFLICT DO NOTHING;
  IF NOT FOUND THEN RETURN; END IF;
  UPDATE core.documents SET folder_id = NULL WHERE firm_id = p.firm_id AND id = p_document; -- so that its folder can be deleted
  PERFORM core.note_change(p.id, 'document.trashed', jsonb_build_object('document', p_document));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.restore_file(p_project uuid, p_document uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF NOT core.can_edit(p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND project_id = p_project AND document_id = p_document AND state = 'trash';
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  PERFORM core.note_change(p_project, 'document.restored', jsonb_build_object('document', p_document));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.file_trash(p_project uuid) RETURNS TABLE (document uuid, name text, who text, trashed_at timestamptz, erase_after timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT d.document_id, f.name, coalesce(nullif(u.name, ''), u.email), d.asked_at, d.erase_after FROM core.deletions d
    JOIN core.documents f ON f.firm_id = d.firm_id AND f.id = d.document_id JOIN core.users u ON u.firm_id = d.firm_id AND u.id = d.asked_by
    WHERE d.firm_id = core.my_firm() AND d.project_id = p_project AND d.state = 'trash' AND EXISTS (SELECT 1 FROM core.project_access WHERE firm_id = core.my_firm() AND user_id = core.me() AND project_id = p_project)
    ORDER BY d.asked_at DESC $$;
-- +goose StatementEnd

-- What a matter's owner is told before and after asking.
-- +goose StatementBegin
CREATE FUNCTION core.deletion_of(p_project uuid) RETURNS TABLE (held boolean, asked_by text, asked_at timestamptz, trash_days int)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT core.held(p.firm_id, p.client_id, p.id), coalesce(nullif(u.name, ''), u.email), d.asked_at, f.trash_days FROM core.projects p JOIN core.firms f ON f.id = p.firm_id
    LEFT JOIN core.deletions d ON d.firm_id = p.firm_id AND d.project_id = p.id AND d.document_id IS NULL AND d.state = 'asked' LEFT JOIN core.users u ON u.firm_id = d.firm_id AND u.id = d.asked_by
    WHERE p.firm_id = core.my_firm() AND p.id = p_project AND core.is_owner(p_project) $$;
-- +goose StatementEnd
-- What an admin sees: requests, the trash and the records. Files are counted in the
-- records and never named.
-- +goose StatementBegin
CREATE FUNCTION core.list_deletions() RETURNS TABLE (id uuid, state text, is_file boolean, matter text, client text, asked_by text, asked_at timestamptz, mine boolean, decided_by text, decided_at timestamptz, erase_after timestamptz, erased_at timestamptz, held boolean, counts jsonb)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT d.id, d.state, d.document_id IS NOT NULL, d.matter, d.client, coalesce(nullif(a.name, ''), a.email), d.asked_at, d.asked_by = core.me(), coalesce(nullif(b.name, ''), b.email), d.decided_at, d.erase_after, d.erased_at,
      core.held(d.firm_id, d.client_id, d.project_id), d.counts
    FROM core.deletions d LEFT JOIN core.users a ON a.firm_id = d.firm_id AND a.id = d.asked_by LEFT JOIN core.users b ON b.firm_id = d.firm_id AND b.id = d.decided_by
    WHERE d.firm_id = core.my_firm() AND (d.document_id IS NULL AND d.state IN ('asked','trash','erasing','erased') OR d.state = 'erased') AND NOT core.walled(d.firm_id, core.me(), d.client_id, d.project_id)
    ORDER BY d.erased_at DESC NULLS FIRST, d.asked_at DESC LIMIT 500;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.set_trash_days(p_days int) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  UPDATE core.firms SET trash_days = p_days WHERE id = core.my_firm();
  PERFORM core.note_change(NULL, 'deletion.days', jsonb_build_object('days', p_days));
END $$;
-- +goose StatementEnd

-- A legal hold. Two admins lift it: one asks, another confirms.
-- +goose StatementBegin
CREATE FUNCTION core.place_hold(p_id uuid, p_client uuid, p_project uuid, p_reason text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE p core.projects;
BEGIN
  PERFORM core.must_be_admin();
  IF core.hidden_from_me(p_client, p_project) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF p_project IS NOT NULL THEN p := core.lock_matter(core.my_firm(), p_project);
  ELSE PERFORM 1 FROM core.clients WHERE firm_id = core.my_firm() AND id = p_client FOR UPDATE; IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF; END IF;
  -- Too late: part of it is gone already, and saying "held" would be untrue.
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = core.my_firm() AND state = 'erasing' AND (project_id = p_project OR client_id = p_client)) THEN RAISE EXCEPTION 'being erased' USING ERRCODE = '23514'; END IF;
  INSERT INTO core.holds (id, firm_id, client_id, project_id, name, client, reason, placed_by)
    SELECT p_id, c.firm_id, p_client, p_project, coalesce(p.name, c.name), c.name, p_reason, core.me() FROM core.clients c WHERE c.firm_id = core.my_firm() AND c.id = coalesce(p_client, p.client_id);
  PERFORM core.note_change(p_project, 'hold.placed', jsonb_build_object('hold', p_id, 'client', p_client));
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.lift_hold(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE h core.holds;
BEGIN
  PERFORM core.must_be_admin();
  SELECT * INTO h FROM core.holds WHERE firm_id = core.my_firm() AND id = p_id AND lifted_at IS NULL FOR UPDATE;
  IF NOT FOUND OR core.hidden_from_me(h.client_id, h.project_id) THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF h.lift_asked_by IS NULL THEN
    UPDATE core.holds SET lift_asked_by = core.me(), lift_asked_at = now() WHERE id = p_id;
    PERFORM core.note_change(h.project_id, 'hold.lift_asked', jsonb_build_object('hold', p_id, 'client', h.client_id));
  ELSIF h.lift_asked_by = core.me() THEN RAISE EXCEPTION 'another admin does this' USING ERRCODE = '23514';
  ELSE
    UPDATE core.holds SET lifted_by = core.me(), lifted_at = now() WHERE id = p_id;
    PERFORM core.note_change(h.project_id, 'hold.lifted', jsonb_build_object('hold', p_id, 'client', h.client_id));
  END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.list_holds() RETURNS TABLE (id uuid, client_id uuid, project_id uuid, name text, client text, reason text, placed_by text, placed_at timestamptz, lift_asked_by text, mine boolean)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT h.id, h.client_id, h.project_id, h.name, h.client, h.reason, coalesce(nullif(a.name, ''), a.email), h.placed_at, coalesce(nullif(b.name, ''), b.email), coalesce(h.lift_asked_by = core.me(), false)
    FROM core.holds h LEFT JOIN core.users a ON a.firm_id = h.firm_id AND a.id = h.placed_by LEFT JOIN core.users b ON b.firm_id = h.firm_id AND b.id = h.lift_asked_by
    WHERE h.firm_id = core.my_firm() AND h.lifted_at IS NULL AND NOT core.hidden_from_me(h.client_id, h.project_id) ORDER BY h.placed_at DESC, h.id;
END $$;
-- +goose StatementEnd

-- Erasing. A background job does this with no person's identity, so it gets no
-- freedom either: it can only name a deletion, and everything else follows from
-- what is written here. Each service's own erase function asks core.erasing, which
-- answers only while a deletion is approved, due and not held.
-- +goose StatementBegin
CREATE FUNCTION core.due_deletions() RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT d.id FROM core.deletions d WHERE d.state = 'erasing' OR d.state = 'trash' AND d.erase_after <= now() AND NOT core.held(d.firm_id, d.client_id, d.project_id) ORDER BY d.erase_after LIMIT 200 $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.start_erasing(p_id uuid) RETURNS TABLE (firm uuid, project uuid, document uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d core.deletions;
BEGIN
  SELECT * INTO d FROM core.deletions WHERE id = p_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  IF d.state = 'trash' THEN
    PERFORM core.lock_matter(d.firm_id, d.project_id);
    UPDATE core.deletions SET state = 'erasing' WHERE id = p_id AND state = 'trash' AND erase_after <= now() AND NOT core.held(d.firm_id, d.client_id, d.project_id);
  END IF;
  RETURN QUERY SELECT firm_id, project_id, document_id FROM core.deletions WHERE id = p_id AND state = 'erasing';
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.erasing(p_id uuid) RETURNS TABLE (firm uuid, project uuid, document uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, project_id, document_id FROM core.deletions WHERE id = p_id AND state = 'erasing' $$;
-- +goose StatementEnd
-- Counted before anything goes. A second count after a crash would be too low, so
-- only the first one is kept.
-- +goose StatementBegin
CREATE FUNCTION core.count_erasing(p_id uuid, p_counts jsonb) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  UPDATE core.deletions SET counts = p_counts WHERE id = p_id AND state = 'erasing' AND counts = '{}' $$;
-- +goose StatementEnd
-- Last of all, once every other service has nothing left. The record keeps the
-- matter's name, who asked, who approved, and counts.
-- +goose StatementBegin
CREATE FUNCTION core.finish_erasing(p_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d core.deletions; files bigint;
BEGIN
  SELECT * INTO d FROM core.deletions WHERE id = p_id FOR UPDATE;
  IF d.state = 'erased' THEN RETURN; END IF; -- the same call again
  IF d.state IS DISTINCT FROM 'erasing' THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  SELECT count(*) INTO files FROM core.documents WHERE firm_id = d.firm_id AND project_id = d.project_id AND (d.document_id IS NULL OR id = d.document_id);
  DELETE FROM core.documents WHERE firm_id = d.firm_id AND project_id = d.project_id AND (d.document_id IS NULL OR id = d.document_id);
  IF d.document_id IS NULL THEN
    UPDATE core.deletions SET state = 'restored' WHERE firm_id = d.firm_id AND project_id = d.project_id AND document_id IS NOT NULL AND state = 'trash'; -- gone with the matter
    DELETE FROM core.folders WHERE firm_id = d.firm_id AND project_id = d.project_id;
    DELETE FROM core.work WHERE firm_id = d.firm_id AND project_id = d.project_id;
    DELETE FROM core.projects WHERE firm_id = d.firm_id AND id = d.project_id;
  END IF;
  UPDATE core.deletions SET state = 'erased', erased_at = now(), counts = counts || jsonb_build_object('files', files) WHERE id = p_id;
  INSERT INTO core.audit_events (firm_id, user_id, project_id, action) VALUES (d.firm_id, coalesce(d.decided_by, d.asked_by), d.project_id, CASE WHEN d.document_id IS NULL THEN 'deletion.erased' ELSE 'document.erased' END);
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.in_trash(uuid,uuid), core.held(uuid,uuid,uuid), core.trashed_files(), core.refresh_matter(uuid,uuid), core.lock_matter(uuid,uuid), core.ask_deletion(uuid), core.withdraw_deletion(uuid), core.decide_deletion(uuid,boolean), core.owns_in_trash(uuid), core.my_trash(), core.restore_matter(uuid), core.trash_file(uuid,uuid), core.restore_file(uuid,uuid), core.file_trash(uuid), core.deletion_of(uuid), core.list_deletions(), core.set_trash_days(int), core.place_hold(uuid,uuid,uuid,text), core.lift_hold(uuid), core.list_holds(), core.due_deletions(), core.start_erasing(uuid), core.erasing(uuid), core.count_erasing(uuid,jsonb), core.finish_erasing(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.trashed_files(), core.ask_deletion(uuid), core.withdraw_deletion(uuid), core.decide_deletion(uuid,boolean), core.my_trash(), core.restore_matter(uuid), core.trash_file(uuid,uuid), core.restore_file(uuid,uuid), core.file_trash(uuid), core.deletion_of(uuid), core.list_deletions(), core.set_trash_days(int), core.place_hold(uuid,uuid,uuid,text), core.lift_hold(uuid), core.list_holds(), core.due_deletions(), core.start_erasing(uuid), core.count_erasing(uuid,jsonb), core.finish_erasing(uuid) TO app_core;
GRANT EXECUTE ON FUNCTION core.trashed_files() TO app_search;
DROP POLICY visible ON core.documents;
CREATE POLICY visible ON core.documents FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = documents.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = documents.project_id) AND id <> ALL ((SELECT core.trashed_files())::uuid[]));
-- +goose Down
DROP POLICY visible ON core.documents;
CREATE POLICY visible ON core.documents FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = documents.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = documents.project_id));
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.refresh_access(p_firm uuid, p_user uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(p_firm::text || p_user::text, 0));
  DELETE FROM core.project_access WHERE firm_id = p_firm AND user_id = p_user;
  INSERT INTO core.project_access (firm_id, user_id, project_id, role)
  SELECT p_firm, p_user, p.id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))]
  FROM (SELECT project_id, role FROM core.project_members WHERE firm_id = p_firm AND user_id = p_user
        UNION ALL SELECT pg.project_id, pg.role FROM core.project_groups pg JOIN core.group_members gm ON gm.firm_id = pg.firm_id AND gm.group_id = pg.group_id
          WHERE pg.firm_id = p_firm AND gm.user_id = p_user) g
  JOIN core.projects p ON p.firm_id = p_firm AND p.id = g.project_id
  WHERE EXISTS (SELECT 1 FROM core.users u WHERE u.firm_id = p_firm AND u.id = p_user AND u.active)
    AND NOT core.walled(p_firm, p_user, p.client_id, p.id)
  GROUP BY p.id;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.matters_without_owner() RETURNS TABLE (project uuid, name text, client text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  PERFORM core.must_be_admin();
  RETURN QUERY SELECT p.id, p.name, c.name FROM core.projects p JOIN core.clients c ON c.firm_id = p.firm_id AND c.id = p.client_id
    WHERE p.firm_id = core.my_firm() AND NOT EXISTS (SELECT 1 FROM core.project_access a WHERE a.firm_id = p.firm_id AND a.project_id = p.id AND a.role = 'owner')
      AND NOT core.walled(p.firm_id, core.me(), p.client_id, p.id)
    ORDER BY lower(c.name), lower(p.name);
END $$;
-- +goose StatementEnd
-- A matter that was in the trash opens again: the older version cannot erase it.
DROP FUNCTION core.held(uuid,uuid,uuid), core.trashed_files(), core.refresh_matter(uuid,uuid), core.lock_matter(uuid,uuid), core.ask_deletion(uuid), core.withdraw_deletion(uuid), core.decide_deletion(uuid,boolean), core.owns_in_trash(uuid), core.my_trash(), core.restore_matter(uuid), core.trash_file(uuid,uuid), core.restore_file(uuid,uuid), core.file_trash(uuid), core.deletion_of(uuid), core.list_deletions(), core.set_trash_days(int), core.place_hold(uuid,uuid,uuid,text), core.lift_hold(uuid), core.list_holds(), core.due_deletions(), core.start_erasing(uuid), core.erasing(uuid), core.count_erasing(uuid,jsonb), core.finish_erasing(uuid);
DROP TABLE core.holds;
DELETE FROM core.deletions WHERE document_id IS NOT NULL;
-- +goose StatementBegin
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT DISTINCT m.firm_id, m.user_id FROM core.project_members m UNION SELECT DISTINCT firm_id, user_id FROM core.group_members LOOP PERFORM core.refresh_access(r.firm_id, r.user_id); END LOOP;
END $$;
-- +goose StatementEnd
DROP FUNCTION core.in_trash(uuid,uuid);
DROP TABLE core.deletions;
ALTER TABLE core.firms DROP COLUMN trash_days;
