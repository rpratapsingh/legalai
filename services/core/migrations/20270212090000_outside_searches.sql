-- +goose Up
-- Searches outside the firm. Off until an admin turns them on and ticks the sources
-- that may be asked.
ALTER TABLE core.firms ADD COLUMN outside_searches boolean NOT NULL DEFAULT false, ADD COLUMN outside_sources text[] NOT NULL DEFAULT '{}';
GRANT UPDATE (outside_searches, outside_sources) ON core.firms TO app_core;

-- A matter for which nothing is ever searched outside. Anyone on the matter puts it
-- here; only its owner or an admin takes it off the list.
CREATE TABLE core.matters_kept_inside (
    firm_id uuid NOT NULL,
    matter_id uuid NOT NULL,
    person_id uuid NOT NULL,
    at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (firm_id, matter_id),
    FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE,
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
ALTER TABLE core.matters_kept_inside ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON core.matters_kept_inside FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND (
  EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matters_kept_inside.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matters_kept_inside.matter_id)
  OR EXISTS (SELECT 1 FROM core.admin_matters m WHERE m.id = matters_kept_inside.matter_id AND NOT m.restricted)));
CREATE POLICY add ON core.matters_kept_inside FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me())
  AND EXISTS (SELECT 1 FROM core.matter_access a WHERE a.firm_id = matters_kept_inside.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = matters_kept_inside.matter_id));
CREATE POLICY lift ON core.matters_kept_inside FOR DELETE TO app_core USING (firm_id = (SELECT core.my_firm()) AND (
  core.is_owner(matter_id) OR EXISTS (SELECT 1 FROM core.admin_matters m WHERE m.id = matters_kept_inside.matter_id AND NOT m.restricted)));
GRANT SELECT, INSERT, DELETE ON core.matters_kept_inside TO app_core;

-- Every search that was sent or held back, word for word. It is written before
-- anything leaves. Where something was taken out of a search that was held back, the
-- words say only what kind of thing stood there.
CREATE TABLE core.outside_searches (
    id uuid NOT NULL,
    firm_id uuid NOT NULL,
    matter_id uuid, -- empty for a court record looked up before there is a matter
    person_id uuid NOT NULL,
    number bigint GENERATED ALWAYS AS IDENTITY,
    at timestamp with time zone NOT NULL DEFAULT now(),
    source text NOT NULL,
    court text NOT NULL DEFAULT '',
    words text NOT NULL,
    state text NOT NULL,
    reason text NOT NULL DEFAULT '',
    results integer NOT NULL DEFAULT 0,
    tries integer NOT NULL DEFAULT 1,
    PRIMARY KEY (firm_id, id),
    CONSTRAINT outside_searches_state_check CHECK (state = ANY (ARRAY['sending', 'sent', 'failed', 'held'])),
    CONSTRAINT outside_searches_reason_check CHECK (reason = ANY (ARRAY['', 'named', 'empty', 'points', 'unchecked', 'not_allowed']) AND (reason <> '') = (state = 'held')),
    CONSTRAINT outside_searches_words_check CHECK (length(words) <= 4000 AND length(source) <= 200 AND length(court) <= 200),
    FOREIGN KEY (firm_id, matter_id) REFERENCES core.matters (firm_id, id) ON DELETE CASCADE,
    FOREIGN KEY (firm_id, person_id) REFERENCES core.people (firm_id, id)
);
CREATE INDEX outside_searches_log_idx ON core.outside_searches (firm_id, number DESC);
CREATE INDEX outside_searches_matter_idx ON core.outside_searches (firm_id, matter_id);
ALTER TABLE core.outside_searches ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON core.outside_searches FOR SELECT TO app_core USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
CREATE POLICY add ON core.outside_searches FOR INSERT TO app_core WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()) AND (matter_id IS NULL OR core.can_edit(matter_id)));
CREATE POLICY finish ON core.outside_searches FOR UPDATE TO app_core USING (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()) AND state <> 'held')
  WITH CHECK (firm_id = (SELECT core.my_firm()) AND person_id = (SELECT core.me()));
GRANT SELECT, INSERT, UPDATE (state, results, tries) ON core.outside_searches TO app_core;

-- What an admin reads of it: the words, and the matter by name only. Of a matter walled
-- from them they learn that something was sent, and no words.
CREATE VIEW core.admin_outside_searches WITH (security_barrier = true) AS
  SELECT s.number, s.at, coalesce(nullif(p.name, ''), p.email) AS who, s.matter_id IS NOT NULL AS of_matter, coalesce(m.restricted, false) AS restricted,
    coalesce(m.name, '') AS matter, coalesce(m.client, '') AS client, s.source, s.court,
    CASE WHEN m.restricted THEN '' ELSE s.words END AS words, s.state, s.reason, s.results, s.tries
  FROM core.outside_searches s
  JOIN core.people p ON p.firm_id = s.firm_id AND p.id = s.person_id
  LEFT JOIN core.admin_matters m ON m.id = s.matter_id
  WHERE s.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin());
GRANT SELECT ON core.admin_outside_searches TO app_core;

-- +goose Down
DROP VIEW core.admin_outside_searches;
DROP TABLE core.outside_searches;
DROP TABLE core.matters_kept_inside;
REVOKE UPDATE (outside_searches, outside_sources) ON core.firms FROM app_core;
ALTER TABLE core.firms DROP COLUMN outside_searches, DROP COLUMN outside_sources;
