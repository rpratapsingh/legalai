-- +goose Up
-- Folders are one level deep, inside one matter. The key on documents names the
-- matter too, so a file can never sit in another matter's folder, and a folder
-- that still holds files cannot be deleted.
CREATE TABLE core.folders (
  id uuid NOT NULL, firm_id uuid NOT NULL, project_id uuid NOT NULL, name text NOT NULL CHECK (name <> ''),
  created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), UNIQUE (firm_id, project_id, id),
  FOREIGN KEY (firm_id, project_id) REFERENCES core.projects (firm_id, id));
CREATE UNIQUE INDEX folder_name ON core.folders (firm_id, project_id, lower(name));
ALTER TABLE core.folders ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.folders FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = folders.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = folders.project_id));
CREATE POLICY make ON core.folders FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND core.can_edit(project_id));
CREATE POLICY rename ON core.folders FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
CREATE POLICY remove ON core.folders FOR DELETE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT SELECT, INSERT, UPDATE (name), DELETE ON core.folders TO app_core;

-- A locked file waits for its password. Only how many wrong ones were typed is
-- kept, never the password.
ALTER TABLE core.documents ADD COLUMN folder_id uuid, ADD COLUMN unlocked_by uuid,
  ADD COLUMN password_tries int NOT NULL DEFAULT 0, ADD COLUMN password_tries_from timestamptz,
  ADD FOREIGN KEY (firm_id, project_id, folder_id) REFERENCES core.folders (firm_id, project_id, id),
  DROP CONSTRAINT documents_status_check,
  ADD CONSTRAINT documents_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed','needs_password'));
CREATE INDEX ON core.documents (firm_id, project_id, folder_id);
CREATE POLICY file_away ON core.documents FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT UPDATE (folder_id) ON core.documents TO app_core;

-- After an unlock the work continues as the person who typed the password.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.document_job(p_document uuid) RETURNS TABLE (firm uuid, person uuid, project uuid, file_name text, size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, COALESCE(unlocked_by, uploaded_by), project_id, name, bytes FROM core.documents
  WHERE id = p_document AND status NOT IN ('ready','failed','needs_password') $$;
-- +goose StatementEnd

-- Counts a try before it is made, so many at once cannot pass the limit: five in
-- fifteen minutes for each file. Below zero means wait.
-- +goose StatementBegin
CREATE FUNCTION core.claim_password_try(p_project uuid, p_document uuid) RETURNS TABLE (tries_left int, wait_minutes int)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  RETURN QUERY UPDATE core.documents d SET
    password_tries = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN LEAST(d.password_tries + 1, 6) ELSE 1 END,
    password_tries_from = CASE WHEN d.password_tries_from > now() - interval '15 minutes' THEN d.password_tries_from ELSE now() END
  WHERE d.firm_id = core.my_firm() AND d.project_id = p_project AND d.id = p_document AND d.status = 'needs_password' AND core.can_edit(d.project_id)
  RETURNING 5 - d.password_tries, GREATEST(1, ceil(extract(epoch FROM d.password_tries_from + interval '15 minutes' - now()) / 60))::int;
  IF NOT FOUND THEN RAISE EXCEPTION 'document not found' USING ERRCODE = 'P0002'; END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.document_unlocked(p_project uuid, p_document uuid, p_bytes bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  UPDATE core.documents d SET status = 'checking', bytes = p_bytes, unlocked_by = core.me(), password_tries = 0, password_tries_from = NULL
  WHERE d.firm_id = core.my_firm() AND d.project_id = p_project AND d.id = p_document AND d.status = 'needs_password' AND core.can_edit(d.project_id);
  IF NOT FOUND THEN RAISE EXCEPTION 'document not found' USING ERRCODE = 'P0002'; END IF;
END $$;
-- +goose StatementEnd
-- When reading could not be started, the lawyer can type the password again.
-- +goose StatementBegin
CREATE FUNCTION core.document_locked_again(p_document uuid) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  UPDATE core.documents d SET status = 'needs_password'
  WHERE d.firm_id = core.my_firm() AND d.id = p_document AND d.status = 'checking' AND d.unlocked_by = core.me() AND core.can_edit(d.project_id) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.claim_password_try(uuid,uuid), core.document_unlocked(uuid,uuid,bigint), core.document_locked_again(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.claim_password_try(uuid,uuid), core.document_unlocked(uuid,uuid,bigint), core.document_locked_again(uuid) TO app_core;
-- +goose Down
DROP FUNCTION core.document_locked_again, core.document_unlocked, core.claim_password_try;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.document_job(p_document uuid) RETURNS TABLE (firm uuid, person uuid, project uuid, file_name text, size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, uploaded_by, project_id, name, bytes FROM core.documents WHERE id = p_document AND status NOT IN ('ready','failed') $$;
-- +goose StatementEnd
REVOKE UPDATE (folder_id) ON core.documents FROM app_core;
DROP POLICY file_away ON core.documents;
UPDATE core.documents SET status = 'failed', problem = 'This file needs a password. Upload a copy without one.' WHERE status = 'needs_password';
ALTER TABLE core.documents DROP COLUMN folder_id, DROP COLUMN unlocked_by, DROP COLUMN password_tries, DROP COLUMN password_tries_from,
  DROP CONSTRAINT documents_status_check,
  ADD CONSTRAINT documents_status_check CHECK (status IN ('uploading','checking','reading','indexing','ready','failed'));
DROP TABLE core.folders;
