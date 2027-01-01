---
id: PERF-w7ait3
title: A caller who waits for an answer stands behind runs that nobody waits for
status: done
priority: medium
labels:
    - engine
created: "2027-01-01T09:00:00Z"
updated: "2027-01-01T10:00:00Z"
---

# Description

A webhook that answers from its run has the run queued where no place comes free within a second. It then stood behind all that its tenant had in the queue, also runs that were acknowledged long before, and its caller gave up or got a 504.

# Acceptance Criteria
- [x] A run that somebody waits for goes before older ones of its tenant every other time: `TestRunsThatSomebodyWaitsForGoFirst`, `TestWhichRunsGoBeforeTheOldest`
- [x] The older ones keep at least half of the claims, and the tenants their turns: `TestAwaitedRunsLeaveOtherTenantsTheirTurns`, `TestCallersOneByOneLeaveTheOlderRunsTheirTurn`
- [x] Held webhooks, chats, streams, MCP calls, tools and whoever follows a run: `TestACallerDoesNotWaitForRunsThatNobodyWaitsFor`
- [x] Ordinary load is as fast as before

# Related Files
internal/engine/awaited.go
internal/engine/small_first.go
internal/repository/fair_claim.go
internal/webhook/awaited.go
