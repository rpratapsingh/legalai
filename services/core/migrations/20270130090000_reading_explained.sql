-- What reading a file found, and how it went: a title, a date, a kind and a
-- short summary drawn from the file; whether its figures were read the same
-- twice; when each step of the reading was reached; and the readings of figures
-- that a lawyer is asked to confirm. And a switch for each firm, on by default,
-- that lets legalAI do this work by itself after an upload.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE core.files ADD COLUMN title text NOT NULL DEFAULT '',
  ADD COLUMN doc_date date,
  ADD COLUMN doc_type text NOT NULL DEFAULT '',
  ADD COLUMN summary text NOT NULL DEFAULT '',
  ADD COLUMN summary_sources jsonb NOT NULL DEFAULT '[]',
  ADD COLUMN figures text NOT NULL DEFAULT '',
  ADD CONSTRAINT files_title_check CHECK (length(title) <= 200),
  ADD CONSTRAINT files_summary_check CHECK (length(summary) <= 2000),
  ADD CONSTRAINT files_doc_type_check CHECK (doc_type = ANY (ARRAY['', 'contract', 'correspondence', 'evidence', 'court_order', 'invoice', 'other'])),
  ADD CONSTRAINT files_figures_check CHECK (figures = ANY (ARRAY['', 'checked', 'partly']));
GRANT UPDATE (title, doc_date, doc_type, summary, summary_sources, figures) ON core.files TO app_core;

ALTER TABLE core.firms ADD COLUMN auto_work boolean NOT NULL DEFAULT true;
GRANT UPDATE (auto_work) ON core.firms TO app_core;

-- The first time a file reached each step. Kept with the file, so it goes with it.
CREATE TABLE core.file_steps (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    step text NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT file_steps_step_check CHECK (step = ANY (ARRAY['checking', 'reading', 'indexing', 'ready', 'described', 'failed', 'needs_password', 'duplicate', 'unpacked'])),
    PRIMARY KEY (firm_id, file_id, step),
    FOREIGN KEY (firm_id, file_id) REFERENCES core.files (firm_id, id) ON DELETE CASCADE
);
CREATE INDEX file_steps_matter_idx ON core.file_steps (firm_id, matter_id, at DESC);
ALTER TABLE core.file_steps ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.file_steps FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND EXISTS (
  SELECT 1 FROM core.matter_access a WHERE a.firm_id = file_steps.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = file_steps.matter_id));
CREATE POLICY add ON core.file_steps FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY erase ON core.file_steps TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.file_steps AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON core.file_steps TO app_core;
GRANT SELECT (firm_id, matter_id), DELETE ON core.file_steps TO core_erase;

-- A line of a scanned page whose figures were read differently the second time.
-- The lawyer looks at the page and says the first reading is right, or corrects it.
CREATE TABLE core.readings_to_check (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    file_id uuid NOT NULL,
    page integer NOT NULL,
    read_as text NOT NULL,
    second text NOT NULL,
    decision text DEFAULT '' NOT NULL,
    corrected text DEFAULT '' NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    CONSTRAINT readings_to_check_page_check CHECK (page > 0),
    CONSTRAINT readings_to_check_text_check CHECK (length(read_as) <= 2000 AND length(second) <= 2000 AND length(corrected) <= 2000),
    CONSTRAINT readings_to_check_decision_check CHECK (decision = ANY (ARRAY['', 'right', 'corrected'])),
    CONSTRAINT readings_to_check_decided_check CHECK ((decision = '') = (decided_by IS NULL)),
    PRIMARY KEY (firm_id, id),
    UNIQUE (firm_id, file_id, page, read_as),
    FOREIGN KEY (firm_id, file_id) REFERENCES core.files (firm_id, id) ON DELETE CASCADE
);
CREATE INDEX readings_to_check_matter_idx ON core.readings_to_check (firm_id, matter_id) WHERE decision = '';
ALTER TABLE core.readings_to_check ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.readings_to_check FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND EXISTS (
  SELECT 1 FROM core.matter_access a WHERE a.firm_id = readings_to_check.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = readings_to_check.matter_id));
CREATE POLICY add ON core.readings_to_check FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND decision = '');
CREATE POLICY decide ON core.readings_to_check FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id))
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id) AND (decided_by IS NULL OR decided_by = (SELECT core.me())));
CREATE POLICY erase ON core.readings_to_check TO core_erase USING (true) WITH CHECK (true);
CREATE POLICY erasing_only ON core.readings_to_check AS RESTRICTIVE TO core_erase USING (core.erasing_in(firm_id, matter_id)) WITH CHECK (core.erasing_in(firm_id, matter_id));
GRANT SELECT, INSERT ON core.readings_to_check TO app_core;
GRANT UPDATE (decision, corrected, decided_by, decided_at) ON core.readings_to_check TO app_core;
GRANT SELECT (firm_id, matter_id), DELETE ON core.readings_to_check TO core_erase;

-- Each change of a file's status is also kept as the step it reached, once.
CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed','duplicate','unpacked') AND core.can_edit(d.matter_id);
  IF FOUND THEN
    INSERT INTO core.file_steps (firm_id, matter_id, file_id, step)
      SELECT firm_id, matter_id, id, p_status FROM core.files WHERE firm_id = core.my_firm() AND id = p_file
      ON CONFLICT DO NOTHING;
  ELSIF NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status IN (p_status, 'duplicate')) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.file_progress(p_file uuid, p_status text, p_problem text, p_pages integer, p_warnings jsonb) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
BEGIN
  UPDATE core.files d SET status = p_status, problem = p_problem, pages = GREATEST(d.pages, p_pages),
    warnings = CASE WHEN p_warnings IS NULL THEN d.warnings ELSE p_warnings END
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status NOT IN ('ready','failed','duplicate','unpacked') AND core.can_edit(d.matter_id);
  IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM core.files d JOIN core.matter_access a ON a.firm_id = d.firm_id AND a.matter_id = d.matter_id AND a.person_id = core.me()
      WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status IN (p_status, 'duplicate')) THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
END $$;
DROP TABLE core.readings_to_check;
DROP TABLE core.file_steps;
REVOKE UPDATE (auto_work) ON core.firms FROM app_core;
ALTER TABLE core.firms DROP COLUMN auto_work;
REVOKE UPDATE (title, doc_date, doc_type, summary, summary_sources, figures) ON core.files FROM app_core;
ALTER TABLE core.files DROP CONSTRAINT files_figures_check, DROP CONSTRAINT files_doc_type_check, DROP CONSTRAINT files_summary_check, DROP CONSTRAINT files_title_check,
  DROP COLUMN figures, DROP COLUMN summary_sources, DROP COLUMN summary, DROP COLUMN doc_type, DROP COLUMN doc_date, DROP COLUMN title;
-- +goose StatementEnd
