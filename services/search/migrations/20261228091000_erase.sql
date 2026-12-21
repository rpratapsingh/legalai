-- +goose Up
-- A file in the trash is left out of every read at once.
DROP POLICY visible ON search.passages;
CREATE POLICY visible ON search.passages FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = passages.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = passages.project_id)
  AND document_id <> ALL ((SELECT core.trashed_files())::uuid[]));
CREATE INDEX ON search.passages (firm_id, project_id);
-- These act only on what core.erasing allows: approved, due and not held.
-- +goose StatementBegin
CREATE FUNCTION search.erasing(p_deletion uuid) RETURNS TABLE (firm uuid, project uuid, document uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, search AS $$ SELECT firm, project, document FROM core.erasing(p_deletion) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION search.list_erasing(p_deletion uuid, p_after uuid, p_limit int) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, search AS $$
  SELECT p.id FROM search.passages p JOIN core.erasing(p_deletion) e ON p.firm_id = e.firm AND p.project_id = e.project AND (e.document IS NULL OR p.document_id = e.document)
  WHERE p_after IS NULL OR p.id > p_after ORDER BY p.id LIMIT p_limit $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION search.erase(p_deletion uuid, p_count_only boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, search AS $$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF p_count_only THEN SELECT count(*) INTO n FROM search.passages WHERE firm_id = e.firm AND project_id = e.project AND (e.document IS NULL OR document_id = e.document);
  ELSE DELETE FROM search.passages WHERE firm_id = e.firm AND project_id = e.project AND (e.document IS NULL OR document_id = e.document); GET DIAGNOSTICS n = ROW_COUNT; END IF;
  RETURN n;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION search.erasing(uuid), search.list_erasing(uuid,uuid,int), search.erase(uuid,boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION search.erasing(uuid), search.list_erasing(uuid,uuid,int), search.erase(uuid,boolean) TO app_search;
-- +goose Down
DROP FUNCTION search.erase(uuid,boolean), search.list_erasing(uuid,uuid,int), search.erasing(uuid);
DROP INDEX search.passages_firm_id_project_id_idx;
DROP POLICY visible ON search.passages;
CREATE POLICY visible ON search.passages FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = passages.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = passages.project_id));
