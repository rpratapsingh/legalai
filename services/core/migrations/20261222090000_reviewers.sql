-- +goose Up
-- A reviewer is one of our own lawyers, who checks public law for everyone. They
-- belong to no client's work: every firm service refuses their identity, and the
-- database refuses to put them in a matter.
ALTER TABLE core.people ADD COLUMN is_reviewer boolean NOT NULL DEFAULT false, ADD CHECK (NOT (is_reviewer AND is_admin));
-- +goose StatementBegin
CREATE FUNCTION core.keep_reviewers_apart() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
BEGIN
  IF TG_TABLE_NAME = 'matter_members' THEN
    IF EXISTS (SELECT 1 FROM core.people WHERE firm_id = NEW.firm_id AND id = NEW.person_id AND is_reviewer) THEN
      RAISE EXCEPTION 'a reviewer cannot join a matter' USING ERRCODE = '23514';
    END IF;
  ELSIF NEW.is_reviewer AND EXISTS (SELECT 1 FROM core.matter_members WHERE firm_id = NEW.firm_id AND person_id = NEW.id) THEN
    RAISE EXCEPTION 'a member of a matter cannot be a reviewer' USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_apart BEFORE INSERT OR UPDATE ON core.matter_members FOR EACH ROW EXECUTE FUNCTION core.keep_reviewers_apart();
CREATE TRIGGER keep_apart BEFORE INSERT OR UPDATE OF is_reviewer ON core.people FOR EACH ROW EXECUTE FUNCTION core.keep_reviewers_apart();
-- The old function stays for the version that is still running during an update.
-- +goose StatementBegin
CREATE FUNCTION core.session_identity(p_hash bytea) RETURNS TABLE (firm uuid, person uuid, reviewer boolean)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, core AS $$
  SELECT s.firm, s.person, u.is_reviewer FROM core.use_session(p_hash) s JOIN core.people u ON u.firm_id = s.firm AND u.id = s.person $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION core.session_identity(bytea), core.keep_reviewers_apart() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.session_identity(bytea) TO app_core;
-- +goose Down
DROP FUNCTION core.session_identity(bytea);
DROP TRIGGER keep_apart ON core.people;
DROP TRIGGER keep_apart ON core.matter_members;
DROP FUNCTION core.keep_reviewers_apart();
ALTER TABLE core.people DROP COLUMN is_reviewer;
