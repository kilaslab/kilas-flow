---
id: BUG-w6n2yd
title: 'Webhooks that are answered at once slow down every other request when all places are taken'
status: done
priority: high
labels:
    - performance
    - webhooks
    - engine
created: "2027-01-01T10:50:00Z"
updated: "2027-01-01T12:10:00Z"
---

# Description

A webhook that answers at once starts its run in the process that took it, if a place is free that very moment. If none is, the run goes to the queue in the database, where it costs many times as much, and the workers that take it from there have every other turn. So a few hundred such webhooks a second took most of a server's capacity from its API endpoints.

A delivery to a workflow that was switched off while it arrived was answered with 500 instead of a 503 that has the sender come back.

# Acceptance Criteria
- [x] The run is stored before the sender is answered, as before, and then waits for a place in the line
- [x] A tenant's runs that wait like that and its callers who wait for an answer take turns
- [x] They hold little memory, and a full line sends them to the queue first
- [x] A stop puts those that wait back in the queue, and after a crash they are taken up once their lease is over
- [x] A crash repeats no more runs that had an effect than there are places, as before
- [x] A delivery to a workflow switched off meanwhile gets a 503

# Related Files
internal/engine/fast_slots.go, internal/engine/inline.go, internal/engine/fast_recorder.go, internal/webhook/webhook.go
