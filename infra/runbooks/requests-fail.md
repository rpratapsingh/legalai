# Requests fail
**People notice:** "That didn't work. Check your connection and try again."

**First**
1. Dashboard *services*: one service or all? One route or all?
2. Logs of that service: lines with `request failed`. `pg_code` says what the database
   answered, `route` says where.

| You see | Do |
|---|---|
| `pg_code` starting with 08 or 57 | The database is away or restarting. Wait for it; services reconnect by themselves. |
| `pg_code` 53300 | Too many connections. Look for a service with many more copies than usual. |
| It began with a release | Roll the release back. Database changes work with the version before. |
| Calls to one service are `Unavailable` | Go on with *service-down*. |

**Do not** restart everything. It hides the cause and drops running answers.
