-- +goose Up
-- The other services show an admin figures about their own work, in views that ask
-- whether the reader is an admin. They cannot read core.people, so the question is
-- answered with the owner's rights, as core.can_edit is. It says yes or no and no more.
ALTER FUNCTION core.am_admin() SECURITY DEFINER;
GRANT EXECUTE ON FUNCTION core.am_admin() TO app_research, app_agents, app_modelgw;

-- +goose Down
REVOKE EXECUTE ON FUNCTION core.am_admin() FROM app_research, app_agents, app_modelgw;
ALTER FUNCTION core.am_admin() SECURITY INVOKER;
