-- +goose Up
-- Moving business steps into Go, second area: the steps a lawyer takes on a
-- locked file or a copy are now Go, in services/core/internal/filesteps. Core may now
-- change these columns of a file itself, under the existing rule that it be the
-- person's firm and a matter they may edit; the matter and the firm of a file
-- still cannot be changed. A file in the trash is out of reach of these steps.
-- Two functions stay: core.file_progress and core.file_fingerprint are steps of
-- the reading job, which must go on while a file sits in the trash, and
-- core.file_job starts it before any person is known.
GRANT UPDATE (status, bytes, unlocked_by, password_tries, password_tries_from, same_as) ON core.files TO app_core;
DROP FUNCTION core.file_unlocked(uuid, uuid, bigint);
DROP FUNCTION core.file_locked_again(uuid);
DROP FUNCTION core.read_copy(uuid, uuid);
DROP FUNCTION core.copy_again(uuid, uuid);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION core.file_unlocked(p_matter uuid, p_file uuid, p_bytes bigint)
 RETURNS void
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
BEGIN
  UPDATE core.files d SET status = 'checking', bytes = p_bytes, unlocked_by = core.me(), password_tries = 0, password_tries_from = NULL
  WHERE d.firm_id = core.my_firm() AND d.matter_id = p_matter AND d.id = p_file AND d.status = 'needs_password' AND core.can_edit(d.matter_id);
  IF NOT FOUND THEN RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002'; END IF;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.file_unlocked(uuid, uuid, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.file_unlocked(uuid, uuid, bigint) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.file_locked_again(p_file uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  UPDATE core.files d SET status = 'needs_password'
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status = 'checking' AND d.unlocked_by = core.me() AND core.can_edit(d.matter_id) $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.file_locked_again(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.file_locked_again(uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.read_copy(p_matter uuid, p_file uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
DECLARE
  was uuid;
BEGIN
  SELECT d.same_as INTO was FROM core.files d WHERE d.firm_id = core.my_firm() AND d.id = p_file FOR UPDATE;
  UPDATE core.files d SET status = 'checking', same_as = NULL
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.matter_id = p_matter AND d.status = 'duplicate'
    AND core.can_edit(p_matter) AND d.id <> ALL (core.trashed_files())
    AND EXISTS (SELECT 1 FROM core.matters m WHERE m.firm_id = d.firm_id AND m.id = p_matter AND m.status = 'active');
  IF NOT FOUND THEN
    RAISE EXCEPTION 'file not found' USING ERRCODE = 'P0002';
  END IF;
  RETURN was;
END $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.read_copy(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.read_copy(uuid, uuid) TO app_core;
-- +goose StatementBegin
CREATE FUNCTION core.copy_again(p_file uuid, p_same_as uuid)
 RETURNS void
 LANGUAGE sql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'core'
AS $function$
  UPDATE core.files d SET status = 'duplicate', same_as = p_same_as
  WHERE d.firm_id = core.my_firm() AND d.id = p_file AND d.status = 'checking' AND core.can_edit(d.matter_id) $function$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.copy_again(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.copy_again(uuid, uuid) TO app_core;
REVOKE UPDATE (status, bytes, unlocked_by, password_tries, password_tries_from, same_as) ON core.files FROM app_core;
