-- +goose Up
-- Other services read the live access answer instead of keeping a copy, so a
-- wall or removal takes effect everywhere at once.
-- +goose StatementBegin
CREATE FUNCTION core.can_edit(p_project uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT EXISTS (SELECT 1 FROM core.project_access a JOIN core.projects p ON p.firm_id = a.firm_id AND p.id = a.project_id
    WHERE a.firm_id = core.my_firm() AND a.user_id = core.me() AND a.project_id = p_project
      AND a.role IN ('owner','editor') AND p.status = 'active') $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.can_edit(uuid) FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO app_research;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.can_edit(uuid) TO app_research;
GRANT SELECT ON core.project_access TO app_research;
-- +goose Down
REVOKE ALL ON core.project_access FROM app_research;
REVOKE ALL ON FUNCTION core.my_firm(), core.me() FROM app_research;
DROP FUNCTION core.can_edit(uuid);
REVOKE USAGE ON SCHEMA core FROM app_research;
