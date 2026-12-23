-- +goose Up
-- The clients rule called core.can_see_client for every row. A function with its
-- owner's rights is never folded into the query, so the list of matters ran it
-- once a matter: a million calls in one load test run, the most database time of
-- anything (infra/load/README.md). The same rule as one condition:
--   a client is visible when the person can open one of its matters. Access
--   already leaves out walled matters and people who have left, so no wall
--   check is needed here.
--   A client the person made and that has no matter yet is checked in full by
--   core.can_see_client; that is rare, and comes last.
DROP POLICY visible ON core.clients;
CREATE POLICY visible ON core.clients FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND (
  EXISTS (SELECT 1 FROM core.matter_access a JOIN core.matters p ON p.firm_id = a.firm_id AND p.id = a.matter_id
          WHERE a.firm_id = clients.firm_id AND a.person_id = (SELECT core.me()) AND p.client_id = clients.id)
  OR created_by = (SELECT core.me())
     AND NOT EXISTS (SELECT 1 FROM core.matters p WHERE p.firm_id = clients.firm_id AND p.client_id = clients.id)
     AND core.can_see_client(id)));

-- +goose Down
DROP POLICY visible ON core.clients;
CREATE POLICY visible ON core.clients FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND core.can_see_client(id));
