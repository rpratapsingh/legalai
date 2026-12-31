-- +goose Up
-- What an admin reads of the longer tasks in the firm: when, by whom, in which matter,
-- how it ended and how much work it was. No column holds a word of a request, a step
-- or an answer. A task stopped while it waited for the lawyer never got to add up that
-- wait, so it is added here. A matter walled from the admin has no name here.
CREATE VIEW agents.admin_tasks WITH (security_barrier = true) AS
  SELECT t.id, t.created_at AS at, t.finished_at, 
    t.waited + CASE WHEN t.waiting_since IS NULL THEN interval '0' ELSE coalesce(t.finished_at, clock_timestamp()) - t.waiting_since END AS waited, t.status AS state, coalesce(nullif(p.name, ''), p.email) AS who,
    m.restricted, coalesce(m.name, '') AS matter, coalesce(m.client, '') AS client, t.turns, t.removed
  FROM agents.tasks t
  JOIN core.people p ON p.firm_id = t.firm_id AND p.id = t.started_by
  JOIN core.admin_matters m ON m.id = t.matter_id
  WHERE t.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin());
GRANT SELECT ON agents.admin_tasks TO app_agents;

-- How often a task used each tool, and how often that failed. A name comes from the
-- model, so the service shows only the names of tools that exist.
CREATE VIEW agents.admin_task_tools WITH (security_barrier = true) AS
  SELECT s.task_id, s.tool, count(*) AS calls, count(*) FILTER (WHERE s.status = 'failed') AS failed
  FROM agents.steps s
  WHERE s.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin())
  GROUP BY s.task_id, s.tool;
GRANT SELECT ON agents.admin_task_tools TO app_agents;

-- How many points the second reader had repaired, by task.
CREATE VIEW agents.admin_task_repairs WITH (security_barrier = true) AS
  SELECT e.task_id, max((e.data -> 'secondReading' ->> 'repaired')::integer) AS repaired
  FROM agents.events e
  WHERE e.kind = 'second_reading' AND e.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin())
  GROUP BY e.task_id;
GRANT SELECT ON agents.admin_task_repairs TO app_agents;

-- +goose Down
DROP VIEW agents.admin_task_repairs;
DROP VIEW agents.admin_task_tools;
DROP VIEW agents.admin_tasks;
