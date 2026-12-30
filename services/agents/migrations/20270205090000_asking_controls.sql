-- +goose Up
-- What the lawyer chose when asking: only these files, other threads of the matter to
-- take into account, and how much to write. IDs only.
ALTER TABLE agents.tasks
  ADD COLUMN file_ids uuid[] DEFAULT '{}' NOT NULL,
  ADD COLUMN read_threads uuid[] DEFAULT '{}' NOT NULL,
  ADD COLUMN length text DEFAULT 'medium' NOT NULL,
  ADD CONSTRAINT tasks_length_check CHECK (length = ANY (ARRAY['short', 'medium', 'long']));

-- +goose Down
ALTER TABLE agents.tasks DROP CONSTRAINT tasks_length_check, DROP COLUMN length, DROP COLUMN read_threads, DROP COLUMN file_ids;
