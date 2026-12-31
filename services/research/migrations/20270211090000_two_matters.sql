-- +goose Up
-- A thread may read a second matter. From then on it is open only to people who can open
-- both, and so is everything in it. A question keeps which second matter it read itself,
-- because a thread may have begun with one matter alone.
ALTER TABLE research.threads ADD COLUMN second_matter_id uuid,
  -- Its first question read both, so its title may come from either.
  ADD COLUMN began_with_both boolean NOT NULL DEFAULT false,
  -- The second matter it read until that was erased. Only the ID is left, as in core's record of the deletion.
  ADD COLUMN erased_matter_id uuid,
  -- Agents worked in it, and everyone on the matter can read that, so no matter is added.
  -- Threads from before this change count as such, because research cannot tell.
  ADD COLUMN has_task boolean NOT NULL DEFAULT true,
  ADD CONSTRAINT threads_second_matter_check CHECK (second_matter_id IS NULL OR matter_id IS NOT NULL AND second_matter_id <> matter_id);
ALTER TABLE research.threads ALTER COLUMN has_task SET DEFAULT false;
ALTER TABLE research.questions ADD COLUMN second_matter_id uuid,
  ADD CONSTRAINT questions_second_matter_check CHECK (second_matter_id IS NULL OR matter_id IS NOT NULL AND second_matter_id <> matter_id);
CREATE INDEX threads_second_matter_idx ON research.threads (firm_id, second_matter_id) WHERE second_matter_id IS NOT NULL;
CREATE INDEX questions_second_matter_idx ON research.questions (firm_id, second_matter_id) WHERE second_matter_id IS NOT NULL;

-- These narrow every other rule: for reading, asking and writing alike.
CREATE POLICY both_matters ON research.threads AS RESTRICTIVE TO app_research
    USING (second_matter_id IS NULL OR EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = threads.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = threads.second_matter_id));
CREATE POLICY both_matters ON research.questions AS RESTRICTIVE TO app_research
    USING (EXISTS (SELECT 1 FROM research.threads t WHERE t.id = questions.thread_id AND (questions.second_matter_id IS NULL OR questions.second_matter_id = t.second_matter_id)));
CREATE POLICY both_matters ON research.paragraphs AS RESTRICTIVE TO app_research
    USING (EXISTS (SELECT 1 FROM research.questions q WHERE q.id = paragraphs.question_id));

-- Only the thread's author adds one, only once, and nobody takes it away again.
CREATE POLICY add_matter ON research.threads FOR UPDATE TO app_research
    USING (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND second_matter_id IS NULL AND NOT has_task AND core.can_edit(matter_id))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND second_matter_id IS NOT NULL AND NOT has_task);
-- Whoever may ask here may put a task in it, and then it stays with its one matter.
CREATE POLICY take_task ON research.threads FOR UPDATE TO app_research
    USING (firm_id = (SELECT core.my_firm()) AND second_matter_id IS NULL AND core.can_edit(matter_id))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND second_matter_id IS NULL AND has_task);
GRANT UPDATE (second_matter_id, has_task) ON research.threads TO app_research;

-- When either matter is erased, so is every answer that read it. The rest of a thread
-- that began with one matter stays with that matter.
DROP POLICY erasing_only ON research.threads;
CREATE POLICY erasing_only ON research.threads AS RESTRICTIVE TO research_erase
    USING (core.erasing_in(firm_id, matter_id) OR coalesce(second_matter_id, erased_matter_id) IS NOT NULL AND core.erasing_in(firm_id, coalesce(second_matter_id, erased_matter_id)));
DROP POLICY erasing_only ON research.questions;
CREATE POLICY erasing_only ON research.questions AS RESTRICTIVE TO research_erase
    USING (core.erasing_in(firm_id, matter_id) OR second_matter_id IS NOT NULL AND core.erasing_in(firm_id, second_matter_id));
DROP POLICY erasing_only ON research.paragraphs;
CREATE POLICY erasing_only ON research.paragraphs AS RESTRICTIVE TO research_erase
    USING (EXISTS (SELECT 1 FROM research.questions q WHERE q.id = paragraphs.question_id)); -- the rule above applies inside
GRANT UPDATE (second_matter_id, erased_matter_id) ON research.threads TO research_erase;
GRANT DELETE ON research.questions TO research_erase;

-- +goose Down
-- The rules before this change would open these answers to people who can open only one of the matters.
DELETE FROM research.threads WHERE second_matter_id IS NOT NULL;
REVOKE DELETE ON research.questions FROM research_erase;
REVOKE UPDATE (second_matter_id, erased_matter_id) ON research.threads FROM research_erase;
DROP POLICY erasing_only ON research.paragraphs;
CREATE POLICY erasing_only ON research.paragraphs AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP POLICY erasing_only ON research.questions;
CREATE POLICY erasing_only ON research.questions AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
DROP POLICY erasing_only ON research.threads;
CREATE POLICY erasing_only ON research.threads AS RESTRICTIVE TO research_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
REVOKE UPDATE (second_matter_id, has_task) ON research.threads FROM app_research;
DROP POLICY take_task ON research.threads;
DROP POLICY add_matter ON research.threads;
DROP POLICY both_matters ON research.paragraphs;
DROP POLICY both_matters ON research.questions;
DROP POLICY both_matters ON research.threads;
ALTER TABLE research.questions DROP COLUMN second_matter_id;
ALTER TABLE research.threads DROP COLUMN has_task, DROP COLUMN erased_matter_id, DROP COLUMN began_with_both, DROP COLUMN second_matter_id;
