-- +goose Up
-- How a firm wants every answer written, such as "Evidence before conclusions". Everyone
-- in the firm may read them; an admin adds, changes and removes them.
CREATE TABLE core.review_rules (
    id uuid NOT NULL,
    firm_id uuid NOT NULL REFERENCES core.firms (id),
    text text NOT NULL CHECK (text <> '' AND length(text) <= 200),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (firm_id, id)
);
ALTER TABLE core.review_rules ENABLE ROW LEVEL SECURITY;
CREATE POLICY own_firm ON core.review_rules FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY admins_add ON core.review_rules FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_change ON core.review_rules FOR UPDATE TO app_core
    USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin())) WITH CHECK (firm_id = (SELECT core.my_firm()));
CREATE POLICY admins_remove ON core.review_rules FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT SELECT, INSERT, DELETE ON core.review_rules TO app_core;
GRANT UPDATE (text) ON core.review_rules TO app_core;

-- +goose Down
DROP TABLE core.review_rules;
