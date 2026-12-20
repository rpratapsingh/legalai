-- +goose Up
-- The agent can propose a draft and a contract review. Both are only shown: a
-- lawyer's click makes them.
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph','part','table','draft','contract'));
-- +goose Down
DELETE FROM agents.events WHERE kind IN ('draft','contract');
ALTER TABLE agents.events DROP CONSTRAINT events_kind_check;
ALTER TABLE agents.events ADD CONSTRAINT events_kind_check CHECK (kind IN ('step','note','plan','message','question','reply','paragraph','part','table'));
