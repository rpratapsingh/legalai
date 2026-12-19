# 1. Long tasks borrow the identity of the person who started them

**Decision.** A background job holds only an ID. At every step it asks core to open that ID. Core checks that the person can still edit the project and returns their signed identity, which lasts one minute. The job can get an identity only for work that person started, in one project, until the work ends or 14 days pass.

**Why.** A service account that can read every project would make one mistake, or one break-in, a leak of everything. With this design a person who is removed or walled off stops their own jobs within one step, and the database's row rules apply to jobs exactly as they do to people.

**Cost.** One extra call to core per step. Nobody can act for a person who has lost access, so a small database function marks their runs as stopped and can do nothing else.
