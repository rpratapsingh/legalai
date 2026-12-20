-- +goose Up
-- Time limits such as "within fifteen days of receipt". They are kept apart from
-- agents.dates, so a date we worked out is never read as one written in a file.
CREATE TABLE agents.limits (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, document_id uuid NOT NULL, document_name text NOT NULL,
  passage_id uuid NOT NULL, page int NOT NULL, position int NOT NULL, -- no limit without a place to check it
  written text NOT NULL CHECK (written <> ''), sentence text NOT NULL CHECK (sentence <> ''),
  amount int NOT NULL, unit text NOT NULL CHECK (unit IN ('hour','day','week','month','year')), backwards boolean NOT NULL,
  cannot text NOT NULL DEFAULT '' CHECK (cannot IN ('','hours','working_days','clear_days','length','first_day','window')),
  -- The starting date comes from the same passage (start_written) or from a lawyer (start_by).
  start_day date, start_written text NOT NULL DEFAULT '', start_by uuid, start_at timestamptz, ends date,
  review text NOT NULL DEFAULT 'open' CHECK (review IN ('open','confirmed','dismissed')), reviewed_by uuid, reviewed_at timestamptz,
  CHECK ((start_day IS NULL) = (ends IS NULL)),
  CHECK (start_day IS NULL OR (start_written <> '') <> (start_by IS NOT NULL)),
  CHECK (cannot = '' OR ends IS NULL),
  -- Nobody can confirm a limit while its end date is still to be worked out.
  CHECK (review <> 'confirmed' OR ends IS NOT NULL OR cannot <> ''));
CREATE INDEX ON agents.limits (firm_id, project_id, ends);
CREATE INDEX ON agents.limits (document_id, position);
ALTER TABLE agents.limits ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.limits FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = limits.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = limits.project_id));
CREATE POLICY add ON agents.limits FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
CREATE POLICY change ON agents.limits FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT SELECT, INSERT ON agents.limits TO app_agents;
GRANT UPDATE (start_day, start_written, start_by, start_at, ends, review, reviewed_by, reviewed_at) ON agents.limits TO app_agents;
-- A finding is about a date or a limit, never both.
ALTER TABLE agents.findings ALTER COLUMN date_id DROP NOT NULL, ADD COLUMN limit_id uuid REFERENCES agents.limits,
  DROP CONSTRAINT findings_kind_check, ADD CONSTRAINT findings_kind_check CHECK (kind IN ('possible_deadline','year_missing','time_limit')),
  ADD CONSTRAINT findings_about_one CHECK (num_nonnulls(date_id, limit_id) = 1 AND (kind = 'time_limit') = (limit_id IS NOT NULL));
CREATE INDEX ON agents.findings (limit_id);
-- +goose Down
DELETE FROM agents.findings WHERE limit_id IS NOT NULL;
ALTER TABLE agents.findings DROP CONSTRAINT findings_about_one, DROP COLUMN limit_id, ALTER COLUMN date_id SET NOT NULL,
  DROP CONSTRAINT findings_kind_check, ADD CONSTRAINT findings_kind_check CHECK (kind IN ('possible_deadline','year_missing'));
DROP TABLE agents.limits;
