-- +goose Up
-- What the lawyer chose when asking: only these files, other threads of the matter to
-- take into account, and how much to write. IDs only. read_threads says how many
-- answers were read from each thread.
ALTER TABLE research.questions
  ADD COLUMN file_ids uuid[] DEFAULT '{}' NOT NULL,
  ADD COLUMN read_threads jsonb DEFAULT '[]' NOT NULL,
  ADD COLUMN length text DEFAULT 'medium' NOT NULL,
  ADD CONSTRAINT questions_length_check CHECK (length = ANY (ARRAY['short', 'medium', 'long']));

-- +goose Down
ALTER TABLE research.questions DROP CONSTRAINT questions_length_check, DROP COLUMN length, DROP COLUMN read_threads, DROP COLUMN file_ids;
