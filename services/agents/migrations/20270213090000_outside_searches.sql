-- +goose Up
-- What a search outside the firm brought: leads to look at, never a source.
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract', 'proposed_plan', 'plan_decision', 'counterpoint', 'second_reading', 'written_document', 'outside_search']));

-- +goose Down
DELETE FROM agents.events WHERE kind = 'outside_search';
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract', 'proposed_plan', 'plan_decision', 'counterpoint', 'second_reading', 'written_document']));
