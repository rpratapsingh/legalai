-- +goose Up
-- The requisition list: papers the files name that are not in the matter.
-- answered_by is the file a lawyer gave for one; it counts only while that file
-- is read and in the matter. A lawyer can also add a paper no file names.
ALTER TABLE agents.problems ADD COLUMN answered_by uuid,
  ADD CONSTRAINT problems_answered_check CHECK (answered_by IS NULL OR (kind = 'missing_paper' AND review = 'accepted')),
  DROP CONSTRAINT problems_check, DROP CONSTRAINT problems_found_by_check,
  ADD CONSTRAINT problems_check CHECK (jsonb_array_length(sources) >= CASE WHEN kind = 'contradiction' THEN 2 WHEN found_by = 'lawyer' THEN 0 ELSE 1 END),
  ADD CONSTRAINT problems_found_by_check CHECK (found_by IN ('run', 'agent') OR (found_by = 'lawyer' AND kind = 'missing_paper'));
GRANT UPDATE (answered_by) ON agents.problems TO app_agents, agents_erase;

-- +goose Down
DELETE FROM agents.problems WHERE found_by = 'lawyer';
REVOKE UPDATE (answered_by) ON agents.problems FROM app_agents, agents_erase;
ALTER TABLE agents.problems DROP CONSTRAINT problems_check, DROP CONSTRAINT problems_found_by_check, DROP CONSTRAINT problems_answered_check, DROP COLUMN answered_by,
  ADD CONSTRAINT problems_check CHECK (jsonb_array_length(sources) >= CASE WHEN kind = 'contradiction' THEN 2 ELSE 1 END),
  ADD CONSTRAINT problems_found_by_check CHECK (found_by IN ('run', 'agent'));
