---
id: PERF-w8q4zn
title: 'Queued runs: no shared row to wait for, and cheap idle workers'
status: done
priority: high
labels:
    - performance
    - engine
    - database
created: "2026-12-22T16:00:00Z"
updated: "2026-12-22T17:00:00Z"
---

# Description

Measured while benchmarking API endpoints. 32 callers of a workflow with one node got 108 answers a second on PostgreSQL whose disk takes 2.6 ms for a write, however many workers there were. Sampling pg_stat_activity showed the sessions waiting for each other in two places:

- `Lock/object`: a transaction that called `pg_notify` holds a lock of the whole database cluster until its commit is on disk, and every enqueue did.
- `Lock/transactionid`: every ending run adds itself to the tenant's one `usage_days` row and holds it until its commit is on disk.

And an idle server with 32 workers sent 344 statements a second, because every look at an empty queue was a transaction with four queries, and every queued run set off two or three looks beyond the one that takes it.

# Acceptance Criteria
- [x] The notice of a queued run leaves after the commit and does not wait for the disk. A notice that is lost costs one poll interval.
- [x] A run that finds the day's usage row taken goes on, and usage stays exact: once per ended run, in its transaction.
- [x] The down migration folds the shares back.
- [x] A claim that finds nothing is one indexed read.
- [x] Live events are relayed off the run's path, in order, together, and flushed when the server stops.

# Decisions
- A second table rather than a share column in `usage_days`, so the migration only adds and most tenants never have a share.
- Left for later: `executions` has twelve indexes and each status change writes all of them; four of them are nearly always empty and could be partial.
