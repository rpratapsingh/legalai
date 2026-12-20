-- +goose Up
-- The agent can propose a review table. It is only shown: a lawyer's click makes it.
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph','part','table'));
-- +goose Down
DELETE FROM agents.events WHERE kind = 'table';
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph','part'));
