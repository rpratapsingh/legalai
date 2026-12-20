# An approved deletion is overdue
A firm was told its data is gone after a certain day. This is a promise, so it is
urgent, even though nobody notices.

**First**
1. Does the hourly look run? In Temporal: the workflow `erase-due`.
2. Which one is late? In Temporal: workflows that start with `erase-`, and their last
   error. It names a step and never a matter.
3. Look again now, without waiting for the hour: `ingest erase-due`

| You see | Do |
|---|---|
| A service is away | Repair it. The job goes on by itself. |
| `something is left after erasing` | A new table or a new place in storage is not erased. Add it to that service's erase function, then run it again. |
| Nobody has looked for 15 minutes | `core` cannot reach the database. Go on with *requests-fail*. |

**Never** delete rows by hand, and never mark a deletion as done. The record would be
false. A matter under a legal hold is not late and raises no alert.
