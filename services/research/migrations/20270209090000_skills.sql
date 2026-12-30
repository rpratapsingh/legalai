-- +goose Up
-- The skill a question ran: its ID and its name as it was then.
ALTER TABLE research.questions ADD COLUMN skill jsonb;

-- +goose Down
ALTER TABLE research.questions DROP COLUMN skill;
