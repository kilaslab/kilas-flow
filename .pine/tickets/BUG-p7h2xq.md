---
id: BUG-p7h2xq
title: A SQLite path with a hash or a percent sign opens another file
status: done
priority: medium
labels:
    - reliability
    - database
created: "2026-12-22T16:10:00Z"
updated: "2026-12-22T16:15:00Z"
---

# Description

The database path becomes a `file:` URI for its pragmas, and `#` and `%` were not escaped. `/srv/c#/kilasflow.db` opened `/srv/c`, and a folder called `%41` failed to open. Found because a webhook test whose name repeats (`text#01`) kept its database in `/tmp` and failed on every second run on one machine.

# Acceptance Criteria
- [x] The file opened is the one the path names, for a plain path and for a `file:` URI.
- [x] `SQLitePath` and the folder checks in `internal/config` read a URI the same way.
