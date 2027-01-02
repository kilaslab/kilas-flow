---
id: BUG-95mq72
title: 'PostgreSQL and MySQL: writes that find their row by a column add rows again or change other rows'
status: done
priority: medium
created: "2027-01-01T17:16:37Z"
updated: "2027-01-01T17:16:38Z"
---

# Description

PostgreSQL and MySQL, Update and Insert or update:

1. The editor lists a serial id as read-only, because the database fills it. The value of a read-only column was dropped even when it was the matching column. Update by id always failed, and Insert or update by id added a new row on every run.
2. Insert or update with null, nothing or an empty text in the matching column: a unique index takes any number of nulls, so each run added the row again, and with an empty text all such items wrote over one row. Update with an empty text changed every row with an empty text.
3. MySQL has no conflict target: it looks only at its unique indexes. Insert or update by a column without one added every row again. PostgreSQL refuses this itself.
4. In the editor, a column ticked to match on lost its box for a value, so Update mapped by hand could not be told which row to change (Google Sheets and Airtable too).

# Expected

1. The value of the matching column is used. Steps saved before 0.2.0 keep adding rows on Insert or update, since an item can hold an unrelated id, and the run says so.
2. The item fails and names the column. A column that the database fills gets a new row, as before.
3. New steps fail and name the columns. Saved steps go on, with a warning on the run.
4. The box is there.

# Acceptance Criteria
- [x] `TestALiveWriteChangesOnlyTheRowThatItsItemNames`, on PostgreSQL and MySQL, fails before the fix and passes after it
- [x] `resource-mapper.test.ts` has the matching columns
- [x] Upgrade notes

# Related Files
- nodes/sql_match.go
- nodes/sql_new_columns.go
- nodes/postgres_v2.go
- internal/sqlnode/introspect.go
- web/src/lib/workflow-editor/resource-mapper.ts
- web/src/lib/components/workflow-editor/property-field.svelte

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `c2f7492f` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `c2f7492f` — fix(nodes): an update or upsert in SQL finds the row that its item names
