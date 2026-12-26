---
id: BUG-d4t7kw
title: A person's data comes back as it was put in, on both databases
status: done
priority: high
labels:
    - data-tables
    - files
    - databases
created: "2026-12-26T13:55:00Z"
updated: "2026-12-26T14:50:00Z"
---

# Description

A check of data tables, files, database nodes and saved workflows before v0.2.0, with the same operations run on SQLite and PostgreSQL and compared. What came back wrong, incomplete or not at all is fixed here.

# Acceptance Criteria
- [x] A column added after another one was deleted can be made unique: `position_test.go`
- [x] An update or upsert of more rows than one statement takes values answers with its rows: `update_many_test.go`
- [x] A row's own createdAt and updatedAt match it in a filter, and patterns work on every type and with a backslash, on both databases: `filter_drivers_test.go`
- [x] A date or a text that cannot be read back is refused with a reason, and one stored before does not hide the table: `storable_test.go`
- [x] An empty CSV cell is an empty value, a file that is not UTF-8 is refused, semicolon and tab files are read: `datastores_csv_cells_test.go`
- [x] Extract From File reads the text files and workbooks spreadsheet programs write: `extract_encoding_test.go`
- [x] A float that is no number arrives as text and does not fail the run: `sql_floats_live_test.go`
- [x] A PostgreSQL or MySQL step that stops at its row limit says so on the run: `sql_read_limits_live_test.go`
- [x] Of several saves made from one revision, one is kept and the others answer 409: `draft_guard_test.go`, `workflows_conflict_test.go`
- [x] An export that cannot be finished ends as a failed download: `datastores_export_cut_test.go`

# Notes

- The tests with `live` in their name and the PostgreSQL half of the data table tests need `KILASFLOW_TEST_POSTGRES_DSN`.
- Left as it is, because a workflow may count on it: with Query batching "Single query" the rows before a failing one stay written, so Retry on fail writes them again; json and array columns arrive as text; bytes that are no text lose what cannot be shown.
- Text still sorts by the database's own order on PostgreSQL, and `ilike` on SQLite ignores case for A to Z only.

# Related Files
internal/datastore/filter.go, internal/datastore/rows.go, internal/datastore/limits.go, internal/datastore/engine.go, internal/api/handlers/datastores_csv.go, internal/api/handlers/workflows.go, internal/repository/workflows.go, internal/sqlnode/sqlnode.go, nodes/extract.go, nodes/postgres_v2.go
