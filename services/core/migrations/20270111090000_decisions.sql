-- +goose Up
-- A lawyer's decision on the AI's work goes into the activity log in the same
-- transaction as the decision itself, so neither can be kept without the other.
-- Only IDs and short words: what kind of thing, which one, what was decided.
-- +goose StatementBegin
CREATE FUNCTION core.log_decision(p_matter uuid, p_on text, p_item uuid, p_how text, p_in uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF p_on NOT IN ('date', 'time_limit', 'date_check', 'problem', 'cell', 'rule', 'edit', 'draft', 'section', 'paragraph', 'note')
    OR p_how !~ '^[a-z_]{1,20}$' OR p_item IS NULL
    OR NOT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = p_matter AND role IN ('owner', 'editor')) THEN
    RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002';
  END IF;
  PERFORM core.note_change(p_matter, 'decision.made', jsonb_strip_nulls(jsonb_build_object('on', p_on, 'item', p_item, 'how', p_how, 'of', p_in)));
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.log_decision(uuid,text,uuid,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.log_decision(uuid,text,uuid,text,uuid) TO app_agents;
-- +goose Down
DROP FUNCTION core.log_decision(uuid,text,uuid,text,uuid);
