-- +goose Up
CREATE TABLE core.files (
  id uuid NOT NULL, firm_id uuid NOT NULL, matter_id uuid NOT NULL,
  name text NOT NULL CHECK (name <> ''), bytes bigint NOT NULL CHECK (bytes > 0),
  status text NOT NULL DEFAULT 'uploading' CHECK (status IN ('uploading','checking','reading','indexing','ready','failed')),
  problem text NOT NULL DEFAULT '', pages int NOT NULL DEFAULT 0, warnings jsonb NOT NULL DEFAULT '[]',
  uploaded_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (firm_id, id), FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id));
CREATE INDEX ON core.files (firm_id, matter_id, created_at DESC);
ALTER TABLE core.files ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.files FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.matter_access a WHERE a.firm_id = files.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = files.matter_id));
CREATE POLICY upload ON core.files FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND uploaded_by = (SELECT core.me())
  AND status = 'uploading' AND core.can_edit(matter_id));
GRANT SELECT, INSERT ON core.files TO app_core;
GRANT EXECUTE ON FUNCTION core.can_edit(uuid) TO app_core;

-- A job carries only the document's ID. This says whose work it is; what that
-- person may still do is checked by the row rules at every step.
-- +goose StatementBegin
CREATE FUNCTION core.file_job(p_file uuid) RETURNS TABLE (firm uuid, person uuid, matter uuid, file_name text, size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, uploaded_by, matter_id, name, bytes FROM core.files WHERE id = p_file AND status NOT IN ('ready','failed') $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages int, p_warnings jsonb) RETURNS void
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
REVOKE ALL ON FUNCTION core.file_job(uuid), core.file_progress(uuid,text,text,int,jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.file_job(uuid), core.file_progress(uuid,text,text,int,jsonb) TO app_core;
-- The search service keeps document passages and checks access live.
GRANT USAGE ON SCHEMA core TO app_search;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.can_edit(uuid) TO app_search;
GRANT SELECT ON core.matter_access TO app_search;
-- +goose Down
DROP FUNCTION core.file_progress, core.file_job;
DROP TABLE core.files;
REVOKE ALL ON core.matter_access FROM app_search;
REVOKE ALL ON FUNCTION core.my_firm(), core.me(), core.can_edit(uuid) FROM app_search;
REVOKE USAGE ON SCHEMA core FROM app_search;
