-- +goose Up
-- A call for a question that reads two matters holds words of both. Its record is open
-- only to someone who may read the records of one and can open the other, and it goes when
-- either is erased. What it was given follows it.
ALTER TABLE modelgw.model_calls ADD COLUMN second_matter_id uuid;
CREATE INDEX model_calls_second_matter_idx ON modelgw.model_calls (firm_id, second_matter_id) WHERE second_matter_id IS NOT NULL;
GRANT INSERT (second_matter_id) ON modelgw.model_calls TO modelgw_record;
CREATE POLICY both_matters ON modelgw.model_calls AS RESTRICTIVE FOR SELECT TO app_modelgw
    USING (second_matter_id IS NULL OR EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_calls.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_calls.second_matter_id));
DROP POLICY erasing_only ON modelgw.model_calls;
CREATE POLICY erasing_only ON modelgw.model_calls AS RESTRICTIVE TO modelgw_erase
    USING (core.erasing_in(firm_id, matter_id) OR second_matter_id IS NOT NULL AND core.erasing_in(firm_id, second_matter_id));
DROP POLICY erasing_only ON modelgw.model_call_sources;
CREATE POLICY erasing_only ON modelgw.model_call_sources AS RESTRICTIVE TO modelgw_erase
    USING (EXISTS (SELECT 1 FROM modelgw.model_calls c WHERE c.id = call_id)); -- the rule above applies inside

-- +goose Down
-- The rules before this change would show these to people who can open only one of the matters.
DELETE FROM modelgw.model_calls WHERE second_matter_id IS NOT NULL;
DROP POLICY erasing_only ON modelgw.model_call_sources;
CREATE POLICY erasing_only ON modelgw.model_call_sources AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP POLICY erasing_only ON modelgw.model_calls;
CREATE POLICY erasing_only ON modelgw.model_calls AS RESTRICTIVE TO modelgw_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP POLICY both_matters ON modelgw.model_calls;
ALTER TABLE modelgw.model_calls DROP COLUMN second_matter_id;
