-- +goose Up
-- The model gateway keeps a record of each call for a matter. It reads the live
-- access answer like the other services, and opening a record is logged.
GRANT USAGE ON SCHEMA core TO app_modelgw;
GRANT EXECUTE ON FUNCTION core.my_firm(), core.me() TO app_modelgw;
GRANT SELECT ON core.project_access TO app_modelgw;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.log_use(p_project uuid, p_action text, p_item uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d jsonb := CASE WHEN p_item IS NULL THEN '{}' ELSE jsonb_build_object('item', p_item) END;
BEGIN
  IF p_action = 'log.opened' AND p_project IS NULL THEN PERFORM core.must_be_admin();
  ELSIF p_action NOT IN ('matter.opened', 'question.asked', 'source.opened', 'files.searched', 'log.opened', 'record.opened')
    OR NOT EXISTS (SELECT 1 FROM core.project_access WHERE firm_id = core.my_firm() AND user_id = core.me() AND project_id = p_project) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  IF p_action LIKE '%.opened' AND EXISTS (SELECT 1 FROM core.audit_events WHERE firm_id = core.my_firm() AND user_id = core.me() AND action = p_action
      AND at > now() - interval '1 hour' AND project_id IS NOT DISTINCT FROM p_project AND detail = d) THEN RETURN; END IF;
  PERFORM core.note_change(p_project, p_action, d);
END $$;
-- +goose StatementEnd
-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.log_use(p_project uuid, p_action text, p_item uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
DECLARE d jsonb := CASE WHEN p_item IS NULL THEN '{}' ELSE jsonb_build_object('item', p_item) END;
BEGIN
  IF p_action = 'log.opened' AND p_project IS NULL THEN PERFORM core.must_be_admin();
  ELSIF p_action NOT IN ('matter.opened', 'question.asked', 'source.opened', 'files.searched', 'log.opened')
    OR NOT EXISTS (SELECT 1 FROM core.project_access WHERE firm_id = core.my_firm() AND user_id = core.me() AND project_id = p_project) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  IF p_action LIKE '%.opened' AND EXISTS (SELECT 1 FROM core.audit_events WHERE firm_id = core.my_firm() AND user_id = core.me() AND action = p_action
      AND at > now() - interval '1 hour' AND project_id IS NOT DISTINCT FROM p_project AND detail = d) THEN RETURN; END IF;
  PERFORM core.note_change(p_project, p_action, d);
END $$;
-- +goose StatementEnd
REVOKE ALL ON core.project_access FROM app_modelgw;
REVOKE ALL ON FUNCTION core.my_firm(), core.me() FROM app_modelgw;
REVOKE USAGE ON SCHEMA core FROM app_modelgw;
