---
id: FEAT-r8v2lq
title: The endpoint request log is complete at full speed, and says so when it is not
status: done
priority: medium
labels:
    - api
    - performance
    - ui
created: "2026-12-23T16:25:00Z"
updated: "2026-12-23T17:15:00Z"
---

# Description

At thousands of requests a second the API page left requests out without a word. The rows waited in a queue of 4,096, a workspace held 1,024 of them, and one busy moment of the database was longer than that. With 32 callers on a 4-core machine SQLite kept about two rows in three.

# Acceptance Criteria
- [x] No row is missing at the speed the server answers, on SQLite and PostgreSQL
- [x] The caller's latency and the database's work for each request do not grow
- [x] Memory is bounded, and one workspace's flood does not push out another's rows
- [x] A database that is away for a while costs no row; each is stored once when it is back
- [x] What has to be left out is counted by workspace and minute, across server processes, and shown in the page, the API and the SDK
- [x] A stop of the server writes what is queued

# Implementation Plan

# Notes

Rows stay queued until they are stored, in chunks of 500, so adding one never copies those that wait. The writer takes up to four chunks at once while it is behind: on a busy SQLite the wait for a turn is most of a write's time.

PostgreSQL gets the rows as arrays (`unnest`), about twice as fast as parameters for each row. `COPY` was a tenth to a quarter faster still, which is not worth a second way to write. On SQLite no form of the statement stores more rows a second: the three indexes are the work.

A write that failed without an answer may have gone through, so its first row is looked up before the rows are sent again.
