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
updated: "2026-12-23T18:35:00Z"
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

PostgreSQL may store a write whose caller gave up on it, even later. Rows are therefore numbered from the table's own sequence before they are sent, and a second try skips the numbers that are stored; a first statement that arrives after the second fails on them. SQLite runs in the process, so a failed write there did not happen.

One write takes up to 2,000 rows on PostgreSQL. On SQLite it is 1,000, about 30 ms in which nothing else can write. A write that takes more than 10 s is tried again with half the rows.

A page of the list ends at an id, but gaps are found by time, and a slow request stands above some that arrived after it. The page's cursor (`next`, passed as `before`) therefore also holds how far back the gaps have been told, which makes it a string.

A stop writes the count of what is missing first, then the rows, then what there was no time for: 4 s at the most after the server's 15 s, inside the 20 s of `stop_grace_period`.

# Limits

- A count of missing requests that failed without an answer may be added twice. The number says that requests are missing, and saying too few would be the worse error.
- After 10,000 counted minutes without a database, a workspace's newest count moves on to the current minute.
- A crash loses what was not written yet, and that is not counted. So is what is answered after the shutdown time, but for a line in the server's log.
