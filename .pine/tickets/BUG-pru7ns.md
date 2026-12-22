---
id: BUG-pru7ns
title: Pruning old runs stalls a SQLite server for seconds
status: done
priority: high
labels:
    - reliability
    - sqlite
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the soak on SQLite: with execution.retention on, the sweep that runs every quarter of an hour deletes its batches back to back. SQLite has one connection, so every query of a request waits for a whole batch. Clearing 8,500 runs kept webhook callers waiting for up to 23 seconds and let the queue grow to 131.

# Acceptance Criteria
- [x] On SQLite, a sweep takes at most a quarter of the database's time
- [x] Batches are sized by how long they hold the database
- [x] A shutdown ends a sweep between batches

# Implementation Plan

# Notes

Measured with 100,000 kept runs: discarding 1,000 unsaved ones took 24 s with paced batches alone and 1.2 s with the indexes of 000058, because SQLite read every finished run for each batch. Time spent waiting for the connection is not counted, or a busy server would shrink the batches until the sweep fell behind.

PostgreSQL keeps full batches with no rest: there a batch is mostly the way to the server and back, and pacing by the clock would shrink it to one row on a slow network.

# Related Files

# Attachments

## Progress
