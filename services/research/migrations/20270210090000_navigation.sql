-- +goose Up
-- A thread without a matter is a question of law that belongs to its author alone. No
-- colleague and no admin sees it. It can read no file, case fact or other thread, and the
-- checks below refuse one that did.
ALTER TABLE research.threads ALTER COLUMN matter_id DROP NOT NULL;
ALTER TABLE research.questions ALTER COLUMN matter_id DROP NOT NULL,
  ADD CONSTRAINT questions_law_only_check CHECK (matter_id IS NOT NULL OR (look_in = 'law' AND file_ids = '{}' AND read_threads = '[]' AND fact_ids = '{}'));
ALTER TABLE research.paragraphs ALTER COLUMN matter_id DROP NOT NULL,
  ADD CONSTRAINT paragraphs_law_only_check CHECK (matter_id IS NOT NULL OR NOT sources @> '[{"kind": "file"}]');

CREATE POLICY own_start ON research.threads FOR INSERT TO app_research
    WITH CHECK (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND (SELECT core.is_member()));
CREATE POLICY own ON research.threads FOR SELECT TO app_research
    USING (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND (SELECT core.is_member()));
CREATE POLICY own_delete ON research.threads FOR DELETE TO app_research
    USING (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND (SELECT core.is_member()));
GRANT DELETE ON research.threads TO app_research;

CREATE POLICY own_ask ON research.questions FOR INSERT TO app_research
    WITH CHECK (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND asked_by = (SELECT core.me())
      AND EXISTS (SELECT 1 FROM research.threads t WHERE t.id = questions.thread_id AND t.matter_id IS NULL)); -- the thread's own rules apply inside
CREATE POLICY own ON research.questions FOR SELECT TO app_research
    USING (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND asked_by = (SELECT core.me()) AND (SELECT core.is_member()));
CREATE POLICY own_progress ON research.questions FOR UPDATE TO app_research
    USING (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND asked_by = (SELECT core.me()) AND (SELECT core.is_member()));

CREATE POLICY own_write ON research.paragraphs FOR INSERT TO app_research
    WITH CHECK (matter_id IS NULL AND firm_id = (SELECT core.my_firm())
      AND EXISTS (SELECT 1 FROM research.questions q WHERE q.id = paragraphs.question_id AND q.matter_id IS NULL AND q.status = 'running'));
CREATE POLICY own ON research.paragraphs FOR SELECT TO app_research
    USING (matter_id IS NULL AND firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM research.questions q WHERE q.id = paragraphs.question_id));

-- "My threads" asks what one person started or asked in, across matters.
CREATE INDEX threads_created_by_idx ON research.threads (firm_id, created_by, created_at DESC);
CREATE INDEX questions_asked_by_idx ON research.questions (firm_id, asked_by, thread_id);

-- The threads a person keeps at the top. Nobody else sees which.
CREATE TABLE research.thread_pins (
    thread_id uuid NOT NULL REFERENCES research.threads (id) ON DELETE CASCADE,
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    pinned_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, person_id, thread_id)
);
CREATE INDEX thread_pins_thread_idx ON research.thread_pins (thread_id);
ALTER TABLE research.thread_pins ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON research.thread_pins TO app_research
    USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me())
      AND EXISTS (SELECT 1 FROM research.threads t WHERE t.id = thread_pins.thread_id));
GRANT SELECT, INSERT, DELETE ON research.thread_pins TO app_research;

-- +goose Down
DROP TABLE research.thread_pins;
DROP INDEX research.questions_asked_by_idx, research.threads_created_by_idx;
DROP POLICY own ON research.paragraphs;
DROP POLICY own_write ON research.paragraphs;
DROP POLICY own_progress ON research.questions;
DROP POLICY own ON research.questions;
DROP POLICY own_ask ON research.questions;
REVOKE DELETE ON research.threads FROM app_research;
DROP POLICY own_delete ON research.threads;
DROP POLICY own ON research.threads;
DROP POLICY own_start ON research.threads;
-- Before this change there was no such thread.
DELETE FROM research.threads WHERE matter_id IS NULL;
ALTER TABLE research.paragraphs DROP CONSTRAINT paragraphs_law_only_check, ALTER COLUMN matter_id SET NOT NULL;
ALTER TABLE research.questions DROP CONSTRAINT questions_law_only_check, ALTER COLUMN matter_id SET NOT NULL;
ALTER TABLE research.threads ALTER COLUMN matter_id SET NOT NULL;
