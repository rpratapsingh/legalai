-- +goose Up
-- More about a matter: what the client wants, its practice areas, the firm's own
-- number for it, a description, and the side the firm acts for. An editor of the
-- matter may change them, and its opposing party, court and case number.
ALTER TABLE core.matters
    ADD COLUMN client_goal text NOT NULL DEFAULT '' CHECK (length(client_goal) <= 1000),
    ADD COLUMN practice_areas text[] NOT NULL DEFAULT '{}' CHECK (cardinality(practice_areas) <= 10),
    ADD COLUMN matter_number text NOT NULL DEFAULT '' CHECK (length(matter_number) <= 100),
    ADD COLUMN description text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
    ADD COLUMN our_side text NOT NULL DEFAULT '' CHECK (length(our_side) <= 100);
GRANT INSERT (client_goal, practice_areas, matter_number, description, our_side) ON core.matters TO app_core;
GRANT UPDATE (client_goal, practice_areas, matter_number, description, our_side, opposing_party, court, case_number) ON core.matters TO app_core;
CREATE POLICY change ON core.matters FOR UPDATE TO app_core
    USING (firm_id = (SELECT core.my_firm()) AND core.can_edit(id))
    WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(id));

-- The work of going over a whole matter after its files are read. One waits for
-- each person and matter until it begins, so many files read in a row start it
-- once.
ALTER TABLE core.work
    ADD COLUMN kind text NOT NULL DEFAULT '',
    ADD COLUMN begun boolean NOT NULL DEFAULT false;
GRANT INSERT (kind) ON core.work TO app_core;
GRANT UPDATE (begun) ON core.work TO app_core;
CREATE INDEX work_brief_idx ON core.work (firm_id, matter_id, started_by) WHERE kind = 'brief' AND NOT ended AND NOT begun;

-- +goose Down
DROP INDEX core.work_brief_idx;
REVOKE UPDATE (begun) ON core.work FROM app_core;
REVOKE INSERT (kind) ON core.work FROM app_core;
ALTER TABLE core.work DROP COLUMN begun, DROP COLUMN kind;
DROP POLICY change ON core.matters;
REVOKE UPDATE (client_goal, practice_areas, matter_number, description, our_side, opposing_party, court, case_number) ON core.matters FROM app_core;
REVOKE INSERT (client_goal, practice_areas, matter_number, description, our_side) ON core.matters FROM app_core;
ALTER TABLE core.matters DROP COLUMN our_side, DROP COLUMN description, DROP COLUMN matter_number, DROP COLUMN practice_areas, DROP COLUMN client_goal;
