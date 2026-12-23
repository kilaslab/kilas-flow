---
id: FEAT-r7x2nq
title: 'A query that only reads takes one round trip and leaves nothing to clean up'
status: done
priority: high
labels:
    - nodes
    - performance
created: "2026-12-23T02:10:00Z"
updated: "2026-12-23T02:10:00Z"
---

# Description

Every query of a PostgreSQL node took two round trips, and eight statements after it to clean the session for the next run. On an endpoint that reads one row, that was several times the query itself, and the database was what limited the endpoint.

# Acceptance Criteria
- [x] A statement recognised as reading only (one SELECT or WITH ... SELECT, no locking clause, no function outside a list) is sent as BEGIN READ ONLY, query, COMMIT in one trip
- [x] The server enforces it: a view that writes is refused as a read and then run as before
- [x] Values, column types, truncation and errors are what they were, compared type by type with the database/sql path
- [x] Any failure falls back to the path every other statement takes
- [x] A session that ran anything else is cleaned before the next run, with DISCARD ALL

# Implementation Plan

# Notes

Three rounds, 32 callers, fast endpoints, PostgreSQL on one core: read 1,869 to 3,411 per second, checkout 719 to 950, list of 20 1,566 to 1,887.

# Related Files

# Attachments

## Progress
