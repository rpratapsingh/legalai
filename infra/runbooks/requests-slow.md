# Requests are slow
**First**
1. Dashboard *services*, "Slowest routes". Streams are left out on purpose.
2. Is it one route (its query) or all routes of a service (its machine or database)?

| You see | Do |
|---|---|
| One route, more each week | A query without an index. Look at the plan on test data of that size. |
| All routes, database busy | Raise the database's upper limit for now. Find the query that grew. |
| Only file search | The index or the embedding model is slow. See *model-trouble*. |
| It started with a big upload | Uploads should not slow lawyers. Check that `ingest` runs apart from the rest. |
