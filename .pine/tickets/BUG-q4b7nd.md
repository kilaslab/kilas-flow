---
id: BUG-q4b7nd
title: 'On SQLite, most of the time to store a batch of runs goes into binding its parameters'
status: done
priority: high
labels:
    - performance
    - repository
created: "2027-01-01T09:10:00Z"
updated: "2027-01-01T09:20:00Z"
---

# Description

The SQLite driver looks for each parameter of a statement among all of them, so the time to bind a statement grows with the square of its parameters. Finished runs went to SQLite with up to 500 rows in one statement, several thousand parameters. Under load that took more of the processor than the workflows did, and held the next batch back.

# Acceptance Criteria
- [x] Runs, node runs, custom data and the request log are inserted with a few hundred parameters at the most in one statement
- [x] A batch is still stored all or not at all, and a lost lease or a taken key still stores nothing
- [x] PostgreSQL is sent what it was sent before

# Implementation Plan

# Notes

# Related Files

internal/repository/executions.go

# Attachments

## Progress
