---
id: BUG-q7m4za
title: Large files, database bytes, items written together and the night the clocks go forward
status: done
priority: medium
labels:
    - files
    - databases
    - schedules
    - vector-stores
created: "2026-12-26T22:30:00Z"
updated: "2026-12-26T23:15:00Z"
---

# Description

Five faults known from the bug hunt before v0.2.0 that no branch had taken yet:

- Extract From File read the first 32 MiB of a larger file and left the rest out without a word.
- A `bytea` or `BLOB` value that is no text lost its bytes to U+FFFD.
- A PostgreSQL or MySQL step (version 2) with Query batching at its default kept the items before a failing one, and Retry on fail wrote them again on every try.
- A schedule at an hour the clocks jump over in spring did not run that day.
- Get many on a vector store searched for the first of several items only.

# Acceptance Criteria
- [x] A file past the limit fails with the limit: `TestExtractFromFileRefusesAFilePastItsLimit`
- [x] Bytes arrive as hex and can be written back: `nodes/sql_bytes_live_test.go`, `TestSQLiteBytesThatAreNoTextComeAsHex`
- [x] A step's items are saved together or not at all, inside a Database Transaction as well; what cannot run in a transaction is sent as before: `nodes/sql_together_test.go`
- [x] A time the clocks jump over runs once, when they do: `TestASchedulePinnedToAnHourFiresTheNightTheClocksGoForward`
- [x] Get many answers each item when Query holds an expression: done before, by `nodes/vectorstore_expressions_test.go`

# Notes

- The `live` tests and those of `sql_together_test.go` need `KILASFLOW_TEST_POSTGRES_DSN` or `KILASFLOW_TEST_MYSQL_DSN`.
- Left as documented: with Query empty, Get many searches for the first item's `text`. Pinecone's searches for each item's.
- A transaction holds its locks to its end. One that the database ends because two waited for each other starts over, up to five times.

# Related Files
nodes/extract.go, nodes/postgres_v2.go, nodes/sql_options.go, internal/sqlnode/sqlnode.go, internal/sqlnode/read.go, internal/sqlnode/transaction.go, internal/sqlguard/sqlguard.go, internal/scheduler/scheduler.go
