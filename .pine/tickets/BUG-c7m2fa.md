---
id: BUG-c7m2fa
title: 'Small webhook calls wait until the large ones of other callers are through'
status: done
priority: high
labels:
    - reliability
    - engine
created: "2027-01-01T15:45:00Z"
updated: "2027-01-01T16:00:00Z"
---

# Description

Every other run that a worker takes is one that somebody waits for. It was the oldest of these, also a large one, so the callers of small runs waited until the large runs of all callers before them were through. On a slow machine that took as long as the callers wait.

# Acceptance Criteria
- [x] A small run that somebody waits for and that has waited for 2 seconds goes before older large ones that somebody waits for
- [x] A large one that has waited for a minute goes first, however many small ones come
- [x] Runs that nobody waits for keep every other turn
- [x] SQLite and PostgreSQL

# Related Files
internal/engine/awaited.go, internal/engine/small_first.go, internal/webhook/awaited.go
