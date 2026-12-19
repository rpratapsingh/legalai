# 3. Slow steps report every few seconds that they are alive

**Decision.** Every activity either ends within 30 seconds or uses `temporalx.KeepAlive` with a 30 second heartbeat timeout. Each slow call inside it has its own time limit.

**Why.** Sorting dates first used a four minute timeout, because one model call can take three. When a worker was killed, the lawyer waited four minutes for nothing. Reporting in the background separates "slow" from "dead". Quick steps need this too: a worker killed just after it picked up the planning step left a task "planning" for five minutes.
