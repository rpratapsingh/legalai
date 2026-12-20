# Runbooks
One page for each alert in `infra/monitoring/alerts.yaml`. Start with "First", stop as
soon as the cause is clear, and write down what you did and when.

**Rules that hold in every emergency**
- Never open a matter, a file or a question to find a fault. Numbers, status codes and
  trace IDs are enough. If they are not, add a number.
- Never copy a log or a database out of the cell.
- Staff have no standing access. Ask for it, say why, and it ends by itself.
- If someone may have seen data that is not theirs, stop and start the breach plan
  before you repair anything.

**One request through all services:** log lines written for a request have a `trace`.
Search all services for the same value. Some lines, such as those of background
work, have none yet.

**Not written yet, because they need AWS:** restoring the database, losing the data
centre, rolling back a release and changing a key. They are written and practised
before the first client's data.
