---
id: BUG-k7m2xd
title: Large requests that came first are refused while later ones are served
status: done
priority: medium
labels:
    - webhooks
    - memory
created: "2027-01-01T12:10:00Z"
updated: "2027-01-01T13:10:00Z"
---

# Description

Requests of more than 64 KB take turns for a small part of the memory. When one came free, the first body that fitted took it, so one a few bytes smaller went ahead of those that had waited for longer. With 1,000 callers and bodies of 100 KB nearly all of the first ones waited ten seconds and got a 503.

# Acceptance Criteria
- [x] Smaller bodies that go ahead of an older one of their workspace have at most a quarter of its part, so that the older one finds room
- [x] They still go ahead, so that a slow sender and a large body behind it hold up nobody else
- [x] Another workspace waits for neither

# Related Files
internal/runmemory/body.go
