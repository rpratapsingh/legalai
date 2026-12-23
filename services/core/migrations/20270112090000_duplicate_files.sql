-- +goose Up
-- A file whose bytes match another file of the same matter is marked as a copy of
-- it and not read. Files are only ever compared within their own matter, so
-- nothing tells whether a file exists anywhere else. The fingerprint is the
-- SHA-256 of the bytes as they were scanned.
ALTER TABLE core.files ADD COLUMN fingerprint bytea CHECK (octet_length(fingerprint) = 32), ADD COLUMN same_as uuid,
  DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed','needs_password','duplicate')),
  ADD CONSTRAINT files_same_as_duplicate CHECK (same_as IS NULL OR status = 'duplicate');
CREATE INDEX ON core.files (firm_id, matter_id, fingerprint) WHERE fingerprint IS NOT NULL;

-- Notes the fingerprint the first time a file is checked, and says which file of
-- its matter it copies, if any. A file checked again, after a password or after
-- "read it anyway", keeps its first fingerprint and is not compared again; a copy
-- stays a copy until someone chooses to read it. Failed files, copies and files
-- in the trash are not originals.
-- +goose StatementBegin
CREATE FUNCTION core.file_fingerprint(p_file uuid, p_fingerprint bytea) RETURNS TABLE (same_as uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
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
-- +goose StatementEnd

-- Reading a copy after all. Its run is one of its own, as after a password. It
-- returns the file it copied, to put back if that run cannot start.
-- +goose StatementBegin
CREATE FUNCTION core.read_copy(p_matter uuid, p_file uuid) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE
  was uuid;
BEGIN
  SELECT d.same_as INTO was FROM core.files d WHERE d.firm_id = core.my_firm() AND d.id = p_file FOR UPDATE;
  UPDATE core.files d SET status = 'checking', same_as = NULL
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.matter_id = p_matter AND d.status = 'duplicate'
    AND core.can_edit(p_matter) AND d.id <> ALL (core.trashed_files())
    AND EXISTS (SELECT 1 FROM core.matters m WHERE m.firm_id = d.firm_id AND m.id = p_matter AND m.status = 'active');
  IF NOT FOUND THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
  RETURN was;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.copy_again(p_file uuid, p_same_as uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  UPDATE core.files d SET status = 'duplicate', same_as = p_same_as
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status = 'checking' AND core.can_edit(d.matter_id) $$;
-- +goose StatementEnd

-- A copy hears no more progress: a retried check must not start reading it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages int, p_warnings jsonb) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed','duplicate') AND core.can_edit(d.matter_id);
  IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status IN (p_status, 'duplicate')) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.file_fingerprint(uuid,bytea), core.read_copy(uuid,uuid), core.copy_again(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.file_fingerprint(uuid,bytea), core.read_copy(uuid,uuid), core.copy_again(uuid,uuid) TO app_core;

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages int, p_warnings jsonb) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed') AND core.can_edit(d.matter_id);
  IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status = p_status) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION core.copy_again(uuid,uuid), core.read_copy(uuid,uuid), core.file_fingerprint(uuid,bytea);
UPDATE core.files SET status = 'failed', problem = 'A copy of another file in this matter.' WHERE status = 'duplicate';
ALTER TABLE core.files DROP CONSTRAINT files_same_as_duplicate, DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed','needs_password')),
  DROP COLUMN same_as, DROP COLUMN fingerprint;
