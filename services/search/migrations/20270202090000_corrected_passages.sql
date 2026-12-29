-- +goose Up
-- A lawyer can correct a line that was read wrongly from a scan. as_read keeps
-- the words as they were first read, so a correction can be taken back.
ALTER TABLE search.passages ADD COLUMN as_read text;
CREATE POLICY correct ON search.passages FOR UPDATE TO app_search USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id))
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
GRANT UPDATE (body, as_read) ON search.passages TO app_search;

-- +goose Down
REVOKE UPDATE (body, as_read) ON search.passages FROM app_search;
DROP POLICY correct ON search.passages;
UPDATE search.passages SET body = as_read WHERE as_read IS NOT NULL;
ALTER TABLE search.passages DROP COLUMN as_read;
