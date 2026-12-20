# Many sign-ins are refused
**First**
1. Logs of `core`: lines with `sign-in refused`. `reason` says why.

| Reason | Do |
|---|---|
| `the login does not answer` | One firm's login is away. Tell that firm. Others are not affected. |
| `code exchange failed` | Our secret for that login expired. Renew it in the cell's settings. |
| `no active account` | Someone tries addresses, or a firm's user sync stopped. Look at which login it comes through. |
| `state mismatch` | Old tabs, or someone sends people forged links. Many from one network: block it at the edge. |

A firm's admin sees refused sign-ins of their own people in the activity log.
