-- What each file really is, the folder it came in, and the file it came out of.
-- A zip or an e-mail is unpacked into files of their own; the zip itself is then
-- done, as "unpacked", and is never read or searched.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE core.files ADD COLUMN kind text NOT NULL DEFAULT '',
  ADD COLUMN path text NOT NULL DEFAULT '',
  ADD COLUMN part_of uuid,
  ADD CONSTRAINT files_kind_check CHECK (kind = ANY (ARRAY['', 'pdf', 'word', 'excel', 'powerpoint', 'image', 'email', 'archive'])),
  ADD CONSTRAINT files_path_check CHECK (length(path) <= 1000 AND path !~ '(^|/)\.\.(/|$)' AND left(path, 1) <> '/'),
  ADD CONSTRAINT files_part_of_fkey FOREIGN KEY (firm_id, part_of) REFERENCES core.files (firm_id, id) ON DELETE SET NULL (part_of);
ALTER TABLE core.files DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status = ANY (ARRAY['uploading', 'checking', 'reading', 'indexing', 'ready', 'failed', 'needs_password', 'duplicate', 'unpacked']));
CREATE INDEX files_firm_id_part_of_idx ON core.files (firm_id, part_of) WHERE part_of IS NOT NULL;
GRANT UPDATE (kind) ON core.files TO app_core;

-- An unpacked file is done, like a ready one: no job may carry it on.
CREATE OR REPLACE FUNCTION core.file_job(p_file uuid) RETURNS TABLE(firm uuid, person uuid, matter uuid, file_name text, size bigint)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT firm_id, COALESCE(unlocked_by, uploaded_by), matter_id, name, bytes FROM core.files
  WHERE id = p_file AND status NOT IN ('ready','failed','needs_password','unpacked') $$;

CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed','duplicate','unpacked') AND core.can_edit(d.matter_id);
  IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status IN (p_status, 'duplicate')) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_job(p_file uuid) RETURNS TABLE(firm uuid, person uuid, matter uuid, file_name text, size bigint)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT firm_id, COALESCE(unlocked_by, uploaded_by), matter_id, name, bytes FROM core.files
  WHERE id = p_file AND status NOT IN ('ready','failed','needs_password') $$;
CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) RETURNS void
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
REVOKE UPDATE (kind) ON core.files FROM app_core;
DROP INDEX core.files_firm_id_part_of_idx;
UPDATE core.files SET status = 'failed', problem = 'type' WHERE status = 'unpacked';
ALTER TABLE core.files DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status = ANY (ARRAY['uploading', 'checking', 'reading', 'indexing', 'ready', 'failed', 'needs_password', 'duplicate']));
ALTER TABLE core.files DROP CONSTRAINT files_part_of_fkey, DROP CONSTRAINT files_path_check, DROP CONSTRAINT files_kind_check,
  DROP COLUMN part_of, DROP COLUMN path, DROP COLUMN kind;
-- +goose StatementEnd
