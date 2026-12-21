-- +goose Up
-- Why a lawyer should look at an answer first. Found by plain code; empty when it
-- found no reason.
ALTER TABLE agents.cell_points ADD COLUMN doubt text NOT NULL DEFAULT '';
-- +goose Down
ALTER TABLE agents.cell_points DROP COLUMN doubt;
