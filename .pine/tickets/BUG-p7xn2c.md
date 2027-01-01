---
id: BUG-p7xn2c
title: Long runs of one tenant hold all places, and every other tenant waits for one of them to end
status: done
priority: high
labels:
    - engine
created: "2027-01-01T09:00:00Z"
updated: "2027-01-01T11:00:00Z"
---

# Description

Tenants take turns in the queue, but a run that has its place keeps it until it is over or waits for a service. Ten slow runs of one tenant so took all places of a server, and a webhook of another tenant was answered once one of them had ended, after minutes where they take minutes.

# Acceptance Criteria
- [x] Once all places have been taken for a second, a tenant with no run at work gets one beside them, for a request, a queued run and a run that comes back from a wait: `TestATenantWithNoRunAtWorkBeginsBesideTheOthers`, `TestOneThatWaitsBeginsBesideTheOthersInTime`, `TestLongRunsOfOneTenantDoNotHoldUpAnothersQueue`
- [x] At random, every place is counted once and nobody waits who may begin: `TestPlacesAtRandom`
- [x] `execution.max_concurrent` stays a strict bound where somebody set it, and so do three places or fewer
- [x] No place less for the tenant that is busy, and the same speed

# Related Files
internal/engine/fast_slots.go, internal/engine/run_place.go, internal/repository/executions.go
