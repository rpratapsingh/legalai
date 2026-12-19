-- +goose Up
ALTER TABLE research.questions ADD COLUMN look_in text NOT NULL DEFAULT 'both' CHECK (look_in IN ('both','files','law'));
-- +goose Down
ALTER TABLE research.questions DROP COLUMN look_in;
