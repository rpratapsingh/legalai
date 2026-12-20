-- +goose Up
-- A section of an Act can be a source too, beside a judgment and a file.
ALTER TABLE agents.task_passages DROP CONSTRAINT task_passages_kind_check;
ALTER TABLE agents.task_passages ADD CONSTRAINT task_passages_kind_check CHECK (kind IN ('law','file','act'));
-- +goose Down
ALTER TABLE agents.task_passages DROP CONSTRAINT task_passages_kind_check;
ALTER TABLE agents.task_passages ADD CONSTRAINT task_passages_kind_check CHECK (kind IN ('law','file')) NOT VALID;
