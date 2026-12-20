# No copy of a service answers
**People notice:** core down: nobody can sign in or open anything. Others: only that
part fails. With `ingest` or `docproc` down, files wait and nothing is lost.

**First**
1. `kubectl -n legalai get pods -l app=<app>` and `kubectl -n legalai describe pod <pod>`
2. `kubectl -n legalai logs <pod> --previous | tail -50`

| You see | Do |
|---|---|
| `missing setting` | The last release forgot a setting. Roll the release back. |
| `OOMKilled` | Raise the memory limit in the values file. Look at what grew. |
| `Pending` | No room on the nodes. Look at the node scaler. |
| It starts and stops at once | Its database or sign-in server is away. See its `reaches` line in the chart's values. |

**After:** one copy down is normal and raises no alert. If all went at once, ask what
they share.
