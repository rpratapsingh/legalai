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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION core.held(p_firm uuid, p_client uuid, p_matter uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'core'
    AS $$
  SELECT EXISTS (SELECT 1 FROM core.legal_holds WHERE firm_id = p_firm AND lifted_at IS NULL AND (client_id = p_client OR matter_id = p_matter)) $$;
-- +goose StatementEnd
DROP TABLE core.matters_read_together;
REVOKE UPDATE (two_matters) ON core.firms FROM app_core;
ALTER TABLE core.firms DROP COLUMN two_matters;
