---
id: FEAT-w2r6td
title: Finished runs are written by two writers when a whole batch more waits
status: done
priority: high
labels:
    - engine
    - performance
created: "2027-01-01T09:20:00Z"
updated: "2027-01-01T09:30:00Z"
---

# Description

A process wrote its finished runs one batch at a time. Under load the next batch was full long before PostgreSQL had the last one, so requests waited for room in the backlog while the processor and the database both had time left.

# Acceptance Criteria
- [x] With a whole batch waiting, a second one is written beside the first
- [x] Only runs whose order makes no difference go that way: none that was stored while it ran, and none that changed static data
- [x] A run is stored once, a reader of the history finds what was answered before it asked, and a batch that could not be stored waits in its old place
- [x] SQLite and servers with little memory keep one writer

# Related Files
internal/engine/fast_recorder.go
internal/engine/catch_up.go
