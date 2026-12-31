-- +goose Up
-- What an admin reads of the questions asked in the firm: when, by whom, in which matter
-- and how it ended. No column holds a word of a question or an answer. A matter walled
-- from the admin has no name here, and a question without a matter is left out: it is
-- its author's alone.
CREATE VIEW research.admin_questions WITH (security_barrier = true) AS
  SELECT q.id, q.asked_at AS at, q.finished_at, q.status AS state, coalesce(nullif(p.name, ''), p.email) AS who,
    m.restricted OR coalesce(s.restricted, false) AS restricted,
    CASE WHEN m.restricted OR coalesce(s.restricted, false) THEN '' ELSE m.name END AS matter,
    CASE WHEN m.restricted OR coalesce(s.restricted, false) THEN '' ELSE m.client END AS client,
    q.removed, q.retried
  FROM research.questions q
  JOIN core.people p ON p.firm_id = q.firm_id AND p.id = q.asked_by
  JOIN core.admin_matters m ON m.id = q.matter_id
  LEFT JOIN core.admin_matters s ON s.id = q.second_matter_id
  WHERE q.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin());
GRANT SELECT ON research.admin_questions TO app_research;

-- +goose Down
DROP VIEW research.admin_questions;
