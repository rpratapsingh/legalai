-- +goose Up
-- A thread may read a second matter, when the firm's admins allow it. Off until they do.
ALTER TABLE core.firms ADD COLUMN two_matters boolean NOT NULL DEFAULT false;
GRANT UPDATE (two_matters) ON core.firms TO app_core;

-- Which matters were read together, written before a question that reads both. Such an
-- answer holds what stands in either, so a legal hold on one keeps the other too.
CREATE TABLE core.matters_read_together (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    second_matter_id uuid NOT NULL,
    first_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, matter_id, second_matter_id),
    CONSTRAINT matters_read_together_check CHECK (matter_id <> second_matter_id),
    FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE,
    FOREIGN KEY (firm_id, second_matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE
);
CREATE INDEX matters_read_together_second_idx ON core.matters_read_together (firm_id, second_matter_id);
ALTER TABLE core.matters_read_together ENABLE ROW LEVEL SECURITY;
CREATE POLICY open_both ON core.matters_read_together TO app_core
    USING (firm_id = (SELECT core.my_firm())
      AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matters_read_together.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matters_read_together.matter_id)
      AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matters_read_together.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matters_read_together.second_matter_id));
GRANT SELECT, INSERT ON core.matters_read_together TO app_core;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.legal_holds h WHERE h.firm_id = p_firm AND h.lifted_at IS NULL AND (h.client_id = p_client OR h.matter_id = p_matter
    OR EXISTS (SELECT 1 FROM core.matters_read_together t JOIN core.matters m ON m.firm_id = t.firm_id AND m.id = CASE WHEN t.matter_id = p_matter THEN t.second_matter_id ELSE t.matter_id END
      WHERE t.firm_id = p_firm AND (t.matter_id = p_matter OR t.second_matter_id = p_matter) AND (h.matter_id = m.id OR h.client_id = m.client_id)))) $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.fill_hold() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE p core.matters; c core.clients; together uuid[];
BEGIN
  -- The matters that were read together with what is held. A hold keeps them as well.
  SELECT array_agg(o.id) INTO together FROM core.matters m
    JOIN core.matters_read_together t ON t.firm_id = m.firm_id AND m.id IN (t.matter_id, t.second_matter_id)
    JOIN core.matters o ON o.firm_id = t.firm_id AND o.id = CASE WHEN t.matter_id = m.id THEN t.second_matter_id ELSE t.matter_id END
   WHERE m.firm_id = NEW.firm_id AND (m.id = NEW.matter_id OR m.client_id = NEW.client_id);
  -- Every client at once and in one order: erasing one of their matters locks its client first.
  PERFORM 1 FROM core.clients k WHERE k.firm_id = NEW.firm_id AND (k.id = NEW.client_id
    OR k.id IN (SELECT m.client_id FROM core.matters m WHERE m.firm_id = NEW.firm_id AND (m.id = NEW.matter_id OR m.id = ANY (together)))) ORDER BY k.id FOR UPDATE;
  -- The same locks as deciding a deletion takes, so the two never cross.
  IF NEW.matter_id IS NOT NULL THEN
    p := core.lock_matter(NEW.firm_id, NEW.matter_id);
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = p.client_id;
  ELSE
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = NEW.client_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  END IF;
  -- Too late: part of it is gone already, and saying "held" would be untrue.
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = NEW.firm_id AND state = 'erasing' AND (matter_id = NEW.matter_id OR client_id = NEW.client_id OR matter_id = ANY (together))) THEN
    RAISE EXCEPTION 'being erased' USING ERRCODE = '23514';
  END IF;
  NEW.name := coalesce(p.name, c.name);
  NEW.client := c.name;
  RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.legal_holds WHERE firm_id = p_firm AND lifted_at IS NULL AND (client_id = p_client OR matter_id = p_matter)) $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.fill_hold() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
DECLARE p core.matters; c core.clients;
BEGIN
  -- The same locks as deciding a deletion takes, so the two never cross.
  IF NEW.matter_id IS NOT NULL THEN
    p := core.lock_matter(NEW.firm_id, NEW.matter_id);
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = p.client_id;
  ELSE
    SELECT * INTO c FROM core.clients WHERE firm_id = NEW.firm_id AND id = NEW.client_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'not found' USING ERRCODE = 'P0002'; END IF;
  END IF;
  -- Too late: part of it is gone already, and saying "held" would be untrue.
  IF EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = NEW.firm_id AND state = 'erasing' AND (matter_id = NEW.matter_id OR client_id = NEW.client_id)) THEN
    RAISE EXCEPTION 'being erased' USING ERRCODE = '23514';
  END IF;
  NEW.name := coalesce(p.name, c.name);
  NEW.client := c.name;
  RETURN NEW;
END $$;
-- +goose StatementEnd
DROP TABLE core.matters_read_together;
REVOKE UPDATE (two_matters) ON core.firms FROM app_core;
ALTER TABLE core.firms DROP COLUMN two_matters;
