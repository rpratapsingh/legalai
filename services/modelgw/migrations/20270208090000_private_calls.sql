-- +goose Up
-- The calls that write a document hold its words, and the document is one lawyer's
-- alone. So only that lawyer reads the record of them, also after it is added to the
-- matter. Their work is named "task:<id>/written".
ALTER POLICY readers ON modelgw.model_calls USING (firm_id = (SELECT core.my_firm()) AND (work NOT LIKE '%/written' OR person_id = (SELECT core.me()))
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_calls.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_calls.matter_id AND a.role IN ('owner', 'editor')));
-- What a call was given follows the call: the inner query runs under the rule above.
ALTER POLICY readers ON modelgw.model_call_sources USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_call_sources.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_call_sources.matter_id AND a.role IN ('owner', 'editor'))
  AND EXISTS (SELECT 1 FROM modelgw.model_calls c WHERE c.id = call_id));

-- +goose Down
-- The rule before this one would show these words to the matter's owner and editors.
-- The documents go when the agents' schema is taken back, and their calls go here.
DELETE FROM modelgw.model_calls WHERE work LIKE '%/written';
ALTER POLICY readers ON modelgw.model_call_sources USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_call_sources.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_call_sources.matter_id AND a.role IN ('owner', 'editor')));
ALTER POLICY readers ON modelgw.model_calls USING (firm_id = (SELECT core.my_firm())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_calls.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_calls.matter_id AND a.role IN ('owner', 'editor')));
