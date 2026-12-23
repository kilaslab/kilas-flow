---
id: BUG-p7w3sd
title: 'A panic after the last node of a fast or automatic run ends the server'
status: done
priority: urgent
labels:
    - engine
    - stability
created: "2026-12-23T08:10:00Z"
updated: "2026-12-23T08:10:00Z"
---

# Description

A run in the process that took the request has no worker to catch a panic. One in a node was caught, one while its record was made was not: a custom node's output whose own JSON method panics ended the server, on Fast, on Automatic, and on Automatic past the first second. A node that ends its goroutine left a caller on Fast waiting forever.

# Acceptance Criteria
- [x] The run fails with `execution.persist_failed`, keeps the rows of its other nodes, and says nothing of the panic's text
- [x] Its caller is answered, its place and its lease are free, and it is not run again
- [x] A last guard ends the run the same way when anything else panics while it is settled
- [x] The item encoder can be used again after a panic
- [x] Tested on SQLite and PostgreSQL for a run on Fast, in memory, stored, and shown
