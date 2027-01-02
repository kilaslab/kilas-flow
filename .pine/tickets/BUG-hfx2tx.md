---
id: BUG-hfx2tx
title: A write whose condition came to nothing changes or deletes rows that the item is not about
status: done
priority: medium
created: "2027-01-01T17:16:35Z"
updated: "2027-01-01T17:16:36Z"
---

# Description

A write finds its rows by conditions. When an expression in one came to nothing, the write still ran: in a Data table `eq` with null is "is empty" and `neq` with null is "is not empty", and an empty text in `<>`, `>` or `>=` is smaller than every other text. So "delete where session is not {{ $json.session }}" without a session deleted every row, and "update where email equals {{ $json.email }}" without an email wrote over every row that has none. Like and ilike were already refused.

Affected: Data table update, increment and delete, Supabase update and delete with conditions, the delete of PostgreSQL and MySQL.

# Expected

The item fails, names the column, and no row is touched. An empty value that the author typed is still theirs, and SQL's `<> NULL`, which matches nothing, goes on.

# Acceptance Criteria
- [x] `TestAWriteRefusesAComparisonWhoseExpressionCameToNothing` fails before the fix and passes after it
- [x] The delete cases of `TestALiveWriteChangesOnlyTheRowThatItsItemNames` on PostgreSQL and MySQL
- [x] Data tables guide and upgrade notes

# Related Files
- nodes/empty_pattern.go
- nodes/datastore.go
- nodes/supabase_exec.go
- nodes/postgres_v2.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `70ed8c59` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `70ed8c59` — fix(nodes): a write whose condition came to nothing touches no row
- Files changed (base → working tree):

```
 docs/src/content/docs/operate/upgrades.md          |  9 ++++++++
 internal/sqlnode/introspect.go                     | 27 ++++++++++++++++++++++
 nodes/sql_new_columns.go                           |  7 ++++++
 nodes/sql_options.go                               |  2 ++
 .../workflow-editor/property-field.svelte          |  7 ++++--
 .../lib/workflow-editor/resource-mapper.test.ts    | 17 +++++++-------
 web/src/lib/workflow-editor/resource-mapper.ts     | 13 +++++++----
 7 files changed, 66 insertions(+), 16 deletions(-)
```
