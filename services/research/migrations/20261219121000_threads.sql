-- +goose Up
CREATE TABLE research.threads (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, title text NOT NULL,
  created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ON research.threads (firm_id, project_id, created_at DESC);
CREATE TABLE research.questions (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL,
  thread_id uuid NOT NULL REFERENCES research.threads ON DELETE CASCADE, asked_by uuid NOT NULL,
  body text NOT NULL CHECK (body <> ''), confirmed boolean NOT NULL,
  status text NOT NULL DEFAULT 'running' CHECK (status IN ('running','answered','nothing_found','refused','needs_confirmation','stopped','failed')),
  removed int NOT NULL DEFAULT 0, keyword_only boolean NOT NULL DEFAULT false,
  asked_at timestamptz NOT NULL DEFAULT clock_timestamp(), finished_at timestamptz,
  beat_at timestamptz NOT NULL DEFAULT clock_timestamp(),    -- the writer is alive
  viewed_at timestamptz NOT NULL DEFAULT clock_timestamp()); -- someone is watching
CREATE INDEX ON research.questions (thread_id, asked_at);
CREATE TABLE research.paragraphs (
  question_id uuid NOT NULL REFERENCES research.questions ON DELETE CASCADE, ordinal int NOT NULL CHECK (ordinal > 0),
  firm_id uuid NOT NULL, project_id uuid NOT NULL, body text NOT NULL,
  sources jsonb NOT NULL CHECK (jsonb_array_length(sources) > 0), -- a paragraph without a source cannot be stored
  PRIMARY KEY (question_id, ordinal));

ALTER TABLE research.threads ENABLE ROW LEVEL SECURITY;
ALTER TABLE research.questions ENABLE ROW LEVEL SECURITY;
ALTER TABLE research.paragraphs ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['threads','questions','paragraphs'] LOOP
    EXECUTE format('CREATE POLICY visible ON research.%I FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
      (SELECT 1 FROM core.project_access a WHERE a.firm_id = %I.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = %I.project_id))', t, t, t);
  END LOOP;
END $$;
-- +goose StatementEnd
CREATE POLICY ask ON research.threads FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND created_by = (SELECT core.me()) AND core.can_edit(project_id));
-- A question must sit in a thread of the same project.
CREATE POLICY ask ON research.questions FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND asked_by = (SELECT core.me()) AND core.can_edit(project_id)
  AND EXISTS (SELECT 1 FROM research.threads t WHERE t.id = thread_id AND t.project_id = questions.project_id));
CREATE POLICY progress ON research.questions FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = questions.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = questions.project_id));
-- Only the person who asked adds to an answer, only while it is running, and
-- only while they still have access. This is checked for every paragraph.
CREATE POLICY write ON research.paragraphs FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id) AND EXISTS
  (SELECT 1 FROM research.questions q WHERE q.id = question_id AND q.project_id = paragraphs.project_id AND q.asked_by = (SELECT core.me()) AND q.status = 'running'));
GRANT SELECT, INSERT ON research.threads, research.questions, research.paragraphs TO app_research;
GRANT UPDATE (status, removed, keyword_only, finished_at, beat_at, viewed_at) ON research.questions TO app_research;
-- +goose Down
DROP TABLE research.paragraphs, research.questions, research.threads;
