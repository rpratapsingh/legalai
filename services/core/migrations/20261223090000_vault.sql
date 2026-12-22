-- +goose Up
-- Folders are one level deep, inside one matter. The key on documents names the
-- matter too, so a file can never sit in another matter's folder, and a folder
-- that still holds files cannot be deleted.
CREATE TABLE core.folders (
  id uuid NOT NULL, firm_id uuid NOT NULL, matter_id uuid NOT NULL, name text NOT NULL CHECK (name <> ''),
  created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), UNIQUE (firm_id, matter_id, id),
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id));
CREATE UNIQUE INDEX folder_name ON core.folders (firm_id, matter_id, lower(name));
ALTER TABLE core.folders ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.folders FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.matter_access a WHERE a.firm_id = folders.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = folders.matter_id));
CREATE POLICY make ON core.folders FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND core.can_edit(matter_id));
CREATE POLICY rename ON core.folders FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY remove ON core.folders FOR DELETE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
GRANT SELECT, INSERT, UPDATE (name), DELETE ON core.folders TO app_core;

-- A locked file waits for its password. Only how many wrong ones were typed is
-- kept, never the password.
ALTER TABLE core.files ADD COLUMN folder_id uuid, ADD COLUMN unlocked_by uuid,
  ADD COLUMN password_tries int NOT NULL DEFAULT 0, ADD COLUMN password_tries_from timestamptz,
  ADD FOREIGN KEY (firm_id, matter_id, folder_id) REFERENCES core.folders (firm_id, matter_id, id),
  DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed','needs_password'));
CREATE INDEX ON core.files (firm_id, matter_id, folder_id);
CREATE POLICY file_away ON core.files FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
GRANT UPDATE (folder_id) ON core.files TO app_core;

-- After an unlock the work continues as the person who typed the password.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_job(p_file uuid) RETURNS TABLE (firm uuid, person uuid, matter uuid, file_name text, size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, COALESCE(unlocked_by, uploaded_by), matter_id, name, bytes FROM core.files
  WHERE id = p_file AND status NOT IN ('ready','failed','needs_password') $$;
-- +goose StatementEnd

-- Counts a try before it is made, so many at once cannot pass the limit: five in
-- fifteen minutes for each file. Below zero means wait.
-- +goose StatementBegin
CREATE FUNCTION core.claim_password_try(p_matter uuid, p_file uuid) RETURNS TABLE (tries_left int, wait_minutes int)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  RETURN QUERY UPDATE core.files d SET
    password_tries = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN LEAST(d.password_tries + 1, 6) ELSE 1 END,
    password_tries_from = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN d.password_tries_from ELSE now() END
  WHERE d.firm_id = core.my_firm() AND d.matter_id = p_matter AND d.id = p_file AND d.status = 'needs_password' AND core.can_edit(d.matter_id)
  RETURNING 5 - d.password_tries, GREATEST(1, ceil(extract(epoch FROM d.password_tries_from + interval '15 minutes' - now()) / 60))::int;
  IF NOT FOUND THEN RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002'; END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.file_unlocked(p_matter uuid, p_file uuid, p_bytes bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  UPDATE core.files d SET status = 'checking', bytes = p_bytes, unlocked_by = core.me(), password_tries = 0, password_tries_from = NULL
  WHERE d.firm_id = core.my_firm() AND d.matter_id = p_matter AND d.id = p_file AND d.status = 'needs_password' AND core.can_edit(d.matter_id);
  IF NOT FOUND THEN RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002'; END IF;
END $$;
-- +goose StatementEnd
-- When reading could not be started, the lawyer can type the password again.
-- +goose StatementBegin
CREATE FUNCTION core.file_locked_again(p_file uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  UPDATE core.files d SET status = 'needs_password'
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status = 'checking' AND d.unlocked_by = core.me() AND core.can_edit(d.matter_id) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.claim_password_try(uuid,uuid), core.file_unlocked(uuid,uuid,bigint), core.file_locked_again(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.claim_password_try(uuid,uuid), core.file_unlocked(uuid,uuid,bigint), core.file_locked_again(uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.file_locked_again, core.file_unlocked, core.claim_password_try;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_job(p_file uuid) RETURNS TABLE (firm uuid, person uuid, matter uuid, file_name text, size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, uploaded_by, matter_id, name, bytes FROM core.files WHERE id = p_file AND status NOT IN ('ready','failed') $$;
-- +goose StatementEnd
REVOKE UPDATE (folder_id) ON core.files FROM app_core;
DROP POLICY file_away ON core.files;
UPDATE core.files SET status = 'failed', problem = 'This file needs a password. Upload a copy without one.' WHERE status = 'needs_password';
ALTER TABLE core.files DROP COLUMN folder_id, DROP COLUMN unlocked_by, DROP COLUMN password_tries, DROP COLUMN password_tries_from,
  DROP CONSTRAINT files_status_check,
  ADD CONSTRAINT files_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed'));
DROP TABLE core.folders;
