---
id: BUG-t5h8rw
title: 'Small requests wait twice while large runs are at work'
status: done
priority: high
labels:
    - reliability
    - engine
created: "2027-01-01T17:05:00Z"
updated: "2027-01-01T17:20:00Z"
---

# Description

A request waits in the line in memory for longer than a second where its turn seems near. How near is told from how often the places came free lately. Large runs make that wrong: the request waited for some seconds in the line, and then in the queue again.

In the queue, large runs that somebody waits for went before older large ones whose callers had given up. These stayed behind until they had waited for a minute, and then went before all small ones at once.

# Acceptance Criteria
- [x] Beside large runs a request waits for two seconds in the line at most, and goes to the queue then, where small runs pass large ones
- [x] Without large runs the line is as long as before
- [x] Large runs keep their order, whether somebody waits for them or not

# Related Files
internal/engine/fast_slots.go, internal/engine/awaited.go
