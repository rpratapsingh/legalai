-- +goose Up
-- The Microsoft 365 a firm's admin connected. It holds no key: what a person may
-- import is decided by their own account at Microsoft.
CREATE TABLE core.microsoft_firms (
    firm_id uuid PRIMARY KEY REFERENCES core.firms (id),
    tenant text NOT NULL CHECK (tenant ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'),
    connected_by uuid NOT NULL,
    at timestamp with time zone NOT NULL DEFAULT now(),
    FOREIGN KEY (firm_id, connected_by) REFERENCES core.people (firm_id, id)
);
ALTER TABLE core.microsoft_firms ENABLE ROW LEVEL SECURITY;
CREATE POLICY own_firm ON core.microsoft_firms FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()));
CREATE POLICY admins_add ON core.microsoft_firms FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND connected_by = (SELECT core.me()) AND (SELECT core.am_admin()));
CREATE POLICY admins_end ON core.microsoft_firms FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT SELECT, INSERT, DELETE ON core.microsoft_firms TO app_core;

-- A person's own Microsoft account. The keys are sealed by core before they get here.
-- They go when the firm is disconnected, the person is made inactive or their address
-- changes.
CREATE TABLE core.microsoft_accounts (
    firm_id uuid NOT NULL REFERENCES core.microsoft_firms (firm_id) ON DELETE CASCADE,
    person_id uuid NOT NULL,
    address text NOT NULL,
    sealed bytea NOT NULL,
    at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, person_id),
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
ALTER TABLE core.microsoft_accounts ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.microsoft_accounts TO app_core USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
CREATE POLICY admins_see ON core.microsoft_accounts FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_end ON core.microsoft_accounts FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY sync_end ON core.microsoft_accounts TO core_sync USING (firm_id = (SELECT core.my_firm()) AND core.sync_key_ok());
CREATE POLICY sync_key ON core.microsoft_accounts AS RESTRICTIVE TO core_sync USING (core.sync_key_ok()) WITH CHECK (core.sync_key_ok());
GRANT SELECT, INSERT, DELETE, UPDATE (address, sealed, at) ON core.microsoft_accounts TO app_core;
GRANT SELECT (firm_id, person_id), DELETE ON core.microsoft_accounts TO core_sync;

-- A sign-in at Microsoft that has not finished. One for each person at a time.
CREATE TABLE core.microsoft_sign_ins (
    firm_id uuid NOT NULL,
    person_id uuid NOT NULL,
    of_firm boolean NOT NULL, -- an admin connecting the firm
    tenant text NOT NULL,     -- empty: any company's account
    sealed bytea NOT NULL,
    ends_at timestamp with time zone NOT NULL,
    pause integer NOT NULL,
    ask_after timestamp with time zone NOT NULL,
    PRIMARY KEY (firm_id, person_id),
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
ALTER TABLE core.microsoft_sign_ins ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.microsoft_sign_ins TO app_core USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()))
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
CREATE POLICY admins_see ON core.microsoft_sign_ins FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
CREATE POLICY admins_end ON core.microsoft_sign_ins FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin()));
GRANT SELECT, INSERT, UPDATE, DELETE ON core.microsoft_sign_ins TO app_core;

-- Where a file came from, when it was not uploaded. "sealed" says how to fetch it, and
-- is emptied once the file is here.
CREATE TABLE core.file_origins (
    firm_id uuid NOT NULL,
    file_id uuid NOT NULL,
    place text NOT NULL,           -- the site, such as firm.sharepoint.com
    page text NOT NULL DEFAULT '', -- its own page there; empty for a link that anyone may open
    sealed bytea,
    PRIMARY KEY (firm_id, file_id),
    FOREIGN KEY (firm_id, file_id) REFERENCES core.files (firm_id, id) ON DELETE CASCADE
);
ALTER TABLE core.file_origins ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.file_origins FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND EXISTS (SELECT 1 FROM core.files f WHERE f.firm_id = file_origins.firm_id AND f.id = file_id));
CREATE POLICY add ON core.file_origins FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND EXISTS (
  SELECT 1 FROM core.files f WHERE f.firm_id = file_origins.firm_id AND f.id = file_id AND f.uploaded_by = (SELECT core.me()) AND f.status = 'uploading' AND core.can_edit(f.matter_id)));
CREATE POLICY fetched ON core.file_origins FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND EXISTS (
  SELECT 1 FROM core.files f WHERE f.firm_id = file_origins.firm_id AND f.id = file_id AND f.uploaded_by = (SELECT core.me()) AND core.can_edit(f.matter_id))) WITH CHECK (sealed IS NULL);
GRANT SELECT, INSERT, UPDATE (sealed) ON core.file_origins TO app_core;

-- +goose Down
DROP TABLE core.file_origins;
DROP TABLE core.microsoft_sign_ins;
DROP TABLE core.microsoft_accounts;
DROP TABLE core.microsoft_firms;
