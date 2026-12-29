-- +goose Up
-- How a lawyer settled papers that disagree: one source is right, or both are.
-- right_source counts from 0 in sources, whose places never change: erasing a file
-- blanks its words there and leaves the rest where they are.
ALTER TABLE agents.problems ADD COLUMN settled text DEFAULT '' NOT NULL, ADD COLUMN right_source integer,
  ADD CONSTRAINT problems_settled_check CHECK (settled = '' OR (kind = 'contradiction' AND settled = 'one' AND review = 'accepted') OR (kind = 'contradiction' AND settled = 'both' AND review = 'dismissed')),
  ADD CONSTRAINT problems_right_source_check CHECK ((settled = 'one') = (right_source IS NOT NULL) AND (right_source IS NULL OR (right_source >= 0 AND right_source < jsonb_array_length(sources))));
GRANT UPDATE (settled, right_source) ON agents.problems TO app_agents;

-- +goose Down
REVOKE UPDATE (settled, right_source) ON agents.problems FROM app_agents;
ALTER TABLE agents.problems DROP CONSTRAINT problems_right_source_check, DROP CONSTRAINT problems_settled_check, DROP COLUMN right_source, DROP COLUMN settled;
