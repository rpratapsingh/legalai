-- +goose Up
-- Whether a corrected line could be put into the words that search and answers
-- use. It cannot when the line is not on its page exactly once.
ALTER TABLE core.readings_to_check ADD COLUMN used boolean DEFAULT true NOT NULL;
GRANT UPDATE (used) ON core.readings_to_check TO app_core;

-- +goose Down
REVOKE UPDATE (used) ON core.readings_to_check FROM app_core;
ALTER TABLE core.readings_to_check DROP COLUMN used;
