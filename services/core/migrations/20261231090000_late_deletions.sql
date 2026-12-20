-- +goose Up
-- How many approved deletions are more than a day overdue. A number for the alert,
-- with no firm and no matter in it.
-- +goose StatementBegin
CREATE FUNCTION core.late_deletions() RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT count(*) FROM core.deletions d WHERE d.state IN ('trash', 'erasing') AND d.erase_after < now() - interval '1 day' AND (d.state = 'erasing' OR NOT core.held(d.firm_id, d.client_id, d.project_id)) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.late_deletions() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.late_deletions() TO app_core;
-- +goose Down
DROP FUNCTION core.late_deletions();
