---
id: FEAT-w3h9qd
title: 'SQLite reads on connections of their own'
status: done
priority: medium
labels:
    - database
    - performance
created: "2026-12-23T03:30:00Z"
updated: "2026-12-23T03:30:00Z"
---

# Description

SQLite had one connection for everything, so a page that lists runs waited for every write queued before it. WAL mode was on, and nothing used what it is for: readers beside the writer.

# Acceptance Criteria
- [x] A SELECT outside a transaction goes to one of four read-only connections; every transaction and every write keeps the single writing connection
- [x] A read sees each write whose call has returned
- [x] A statement that only looks like a query (INSERT ... RETURNING, WITH ... UPDATE) stays with the writer, and the read connections refuse to write
- [x] A database in memory, and one opened from a whole URI, keep one connection
- [x] Measured at 1 and 32 callers, 80 % reads and 20 % writes: 139 to 194 and 164 to 220 reads a second; the list of runs under that load from 34 to 2 ms

# Notes

No durability changes. `synchronous=NORMAL` was and is set: after a power cut SQLite may miss its last commits, and never holds half of one.
