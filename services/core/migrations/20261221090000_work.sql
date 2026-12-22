-- +goose Up
-- Long tasks a person started. The agents service can ask for that person's
-- identity again only for work they started themselves, in one matter, until it
-- ends or expires.
CREATE TABLE core.work (
  id uuid NOT NULL PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, started_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL DEFAULT now() + interval '14 days', ended boolean NOT NULL DEFAULT false,
  FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id));
ALTER TABLE core.work ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.work FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND started_by = (SELECT core.me()));
CREATE POLICY start ON core.work FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND started_by = (SELECT core.me()) AND NOT ended AND core.can_edit(matter_id));
CREATE POLICY finish ON core.work FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND started_by = (SELECT core.me()));
GRANT SELECT, INSERT (id, firm_id, matter_id, started_by), UPDATE (ended) ON core.work TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.open_work(p_work uuid) RETURNS TABLE (firm uuid, person uuid, matter uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT firm_id, started_by, matter_id FROM core.work WHERE id = p_work AND NOT ended AND expires_at > now() $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.open_work(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.open_work(uuid) TO app_core;
GRANT USAGE ON SCHEMA core TO app_agents;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me(), core.can_edit(uuid) TO app_agents;
GRANT SELECT ON core.matter_access TO app_agents;
-- +goose Down
REVOKE ALL ON core.matter_access FROM app_agents;
REVOKE ALL ON FUNCTION core.my_firm(), core.me(), core.can_edit(uuid) FROM app_agents;
REVOKE USAGE ON SCHEMA core FROM app_agents;
DROP FUNCTION core.open_work(uuid);
DROP TABLE core.work;
