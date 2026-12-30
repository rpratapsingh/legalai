-- +goose Up
-- A task may show its plan first and wait for the lawyer. The time it waits for a person
-- does not count towards its limit. And three more things a lawyer sees: the plan and what
-- they decided, the points the other side could argue, and what the second reader did.
ALTER TABLE agents.tasks
  ADD COLUMN plan_first boolean DEFAULT false NOT NULL,
  ADD COLUMN waiting_since timestamp with time zone,
  ADD COLUMN waited interval DEFAULT '0' NOT NULL;
GRANT UPDATE (waiting_since, waited) ON agents.tasks TO app_agents;
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check, DROP CONSTRAINT events_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract', 'proposed_plan', 'plan_decision', 'counterpoint', 'second_reading'])),
  ADD CONSTRAINT events_check CHECK (kind NOT IN ('paragraph', 'counterpoint') OR jsonb_array_length(data -> 'sources') > 0);

-- +goose Down
DELETE FROM agents.events WHERE kind IN ('proposed_plan', 'plan_decision', 'counterpoint', 'second_reading');
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check, DROP CONSTRAINT events_check;
ALTER TABLE agents.events
  ADD CONSTRAINT events_kind_check CHECK (kind = ANY (ARRAY['step', 'note', 'plan', 'message', 'question', 'reply', 'paragraph', 'part', 'table', 'draft', 'contract'])),
  ADD CONSTRAINT events_check CHECK (kind <> 'paragraph' OR jsonb_array_length(data -> 'sources') > 0);
ALTER TABLE agents.tasks DROP COLUMN waited, DROP COLUMN waiting_since, DROP COLUMN plan_first;
