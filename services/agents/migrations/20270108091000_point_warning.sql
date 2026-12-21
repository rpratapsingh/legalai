-- +goose Up
-- Why a lawyer should look at a point first, as in research.paragraphs.
ALTER TABLE agents.part_points ADD COLUMN warning text NOT NULL DEFAULT '';
-- +goose Down
ALTER TABLE agents.part_points DROP COLUMN warning;
