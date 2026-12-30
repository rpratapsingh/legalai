-- +goose Up
-- An answer may have sections, sums our code did and tables. What was read for it is
-- kept too, so a lawyer can see how it came about. Inside a sum or a table a source is
-- a number, the place in the paragraph's sources, so erasing a file blanks it once.
ALTER TABLE research.paragraphs
  ADD COLUMN section text DEFAULT '' NOT NULL,
  ADD COLUMN quoted boolean, -- empty for paragraphs saved before this was noted
  ADD COLUMN calculation jsonb,
  ADD COLUMN answer_table jsonb,
  ADD CONSTRAINT paragraphs_section_check CHECK (section = ANY (ARRAY['', 'conclusion', 'next_steps', 'not_settled'])),
  ADD CONSTRAINT paragraphs_one_kind_check CHECK (calculation IS NULL OR answer_table IS NULL);

ALTER TABLE research.questions
  ADD COLUMN sources_read jsonb DEFAULT '[]' NOT NULL,
  ADD COLUMN removed_why jsonb DEFAULT '{}' NOT NULL,
  ADD COLUMN retried boolean DEFAULT false NOT NULL,
  ADD COLUMN ask_next jsonb DEFAULT '[]' NOT NULL;
GRANT UPDATE (sources_read, removed_why, retried, ask_next) ON research.questions TO app_research;
GRANT UPDATE (sources_read) ON research.questions TO research_erase;

-- +goose Down
REVOKE UPDATE (sources_read) ON research.questions FROM research_erase;
REVOKE UPDATE (sources_read, removed_why, retried, ask_next) ON research.questions FROM app_research;
ALTER TABLE research.questions DROP COLUMN ask_next, DROP COLUMN retried, DROP COLUMN removed_why, DROP COLUMN sources_read;
ALTER TABLE research.paragraphs DROP CONSTRAINT paragraphs_one_kind_check, DROP CONSTRAINT paragraphs_section_check,
  DROP COLUMN answer_table, DROP COLUMN calculation, DROP COLUMN quoted, DROP COLUMN section;
