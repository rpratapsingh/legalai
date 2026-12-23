-- +goose NO TRANSACTION
-- +goose Up
-- Two lookups read a whole table in the load test (infra/load/README.md), because
-- each table's key begins with the firm or the matter and the lookup has neither:
--   core.file_job finds a file by its ID alone, at every step of reading it:
--     33 ms with 400,000 files, 0.8 ms with this index;
--   core.refresh_access finds a person's matters by person: rebuilding everyone's
--     access took 16 s, 8.5 s with this index.
-- Built concurrently, so a firm's writes go on while they are made.
CREATE INDEX CONCURRENTLY IF NOT EXISTS files_by_id ON core.files (id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS matter_members_by_person ON core.matter_members (firm_id, person_id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS core.matter_members_by_person;
DROP INDEX CONCURRENTLY IF EXISTS core.files_by_id;
