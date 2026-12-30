-- +goose Up
-- The saved case facts an answer took into account, by ID, and whether it was written
-- from the passages behind them alone.
ALTER TABLE research.questions
  ADD COLUMN fact_ids uuid[] DEFAULT '{}' NOT NULL,
  ADD COLUMN from_facts boolean DEFAULT false NOT NULL;
GRANT UPDATE (fact_ids, from_facts) ON research.questions TO app_research;

-- +goose Down
ALTER TABLE research.questions DROP COLUMN from_facts, DROP COLUMN fact_ids;
