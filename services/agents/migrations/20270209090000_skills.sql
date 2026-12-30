-- +goose Up
-- The skill a task runs, with its words as they were then, so a later change to the skill
-- does not change work that has begun.
ALTER TABLE agents.tasks ADD COLUMN skill jsonb;

-- +goose Down
ALTER TABLE agents.tasks DROP COLUMN skill;
