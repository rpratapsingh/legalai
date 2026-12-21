-- +goose Up
-- Why a lawyer should look at a paragraph first. Found by plain code; empty when it
-- found no reason.
ALTER TABLE research.paragraphs ADD COLUMN warning text NOT NULL DEFAULT '';
-- +goose Down
ALTER TABLE research.paragraphs DROP COLUMN warning;
