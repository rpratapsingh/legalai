-- +goose Up
-- Time limits such as "within fifteen days of receipt". They are kept apart from
-- agents.dates, so a date we worked out is never read as one written in a file.
CREATE TABLE agents.time_limits (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, matter_id uuid NOT NULL, file_id uuid NOT NULL, file_name text NOT NULL,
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
CREATE INDEX ON agents.time_limits (firm_id, matter_id, ends);
CREATE INDEX ON agents.time_limits (file_id, position);
ALTER TABLE agents.time_limits ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON agents.time_limits FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.matter_access a WHERE a.firm_id = time_limits.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = time_limits.matter_id));
CREATE POLICY add ON agents.time_limits FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
CREATE POLICY change ON agents.time_limits FOR UPDATE USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(matter_id));
GRANT SELECT, INSERT ON agents.time_limits TO app_agents;
GRANT UPDATE (start_day, start_written, start_by, start_at, ends, review, reviewed_by, reviewed_at) ON agents.time_limits TO app_agents;
-- A finding is about a date or a limit, never both.
ALTER TABLE agents.date_checks ALTER COLUMN date_id DROP NOT NULL, ADD COLUMN time_limit_id uuid REFERENCES agents.time_limits,
  DROP CONSTRAINT date_checks_kind_check, ADD CONSTRAINT date_checks_kind_check CHECK (kind IN ('possible_deadline','year_missing','time_limit')),
  ADD CONSTRAINT date_checks_about_one CHECK (num_nonnulls(date_id, time_limit_id) = 1 AND (kind = 'time_limit') = (time_limit_id IS NOT NULL));
CREATE INDEX ON agents.date_checks (time_limit_id);
-- +goose Down
DELETE FROM agents.date_checks WHERE time_limit_id IS NOT NULL;
ALTER TABLE agents.date_checks DROP CONSTRAINT date_checks_about_one, DROP COLUMN time_limit_id, ALTER COLUMN date_id SET NOT NULL,
  DROP CONSTRAINT date_checks_kind_check, ADD CONSTRAINT date_checks_kind_check CHECK (kind IN ('possible_deadline','year_missing'));
DROP TABLE agents.time_limits;
