-- +goose Up
-- A person can end their own sessions, all at once. They see and touch nobody else's.
CREATE POLICY own ON core.sessions TO app_core
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
GRANT SELECT (firm_id, person_id), DELETE ON core.sessions TO app_core;
-- A thread without a matter needs no matter's access, only an active person of the firm.
GRANT EXECUTE ON FUNCTION core.is_member() TO app_research;

-- +goose Down
REVOKE EXECUTE ON FUNCTION core.is_member() FROM app_research;
REVOKE SELECT (firm_id, person_id), DELETE ON core.sessions FROM app_core;
DROP POLICY own ON core.sessions;
