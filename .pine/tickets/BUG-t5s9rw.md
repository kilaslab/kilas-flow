---
id: BUG-t5s9rw
title: Data tables differ between SQLite and PostgreSQL in small things
status: done
priority: medium
labels:
    - datastore
created: "2027-01-01T15:50:00Z"
updated: "2027-01-01T16:30:00Z"
---

# Description

PostgreSQL rounded 23:59:59.999999 up to the next day, in a cell and in a filter, so that "until the end of the year" missed the last rows. It also kept -0. Of several faulty columns in a row either database named any one. A CSV import refused an option that ends with a space.

# Acceptance Criteria
- [x] `TestBothDatabasesGiveTheSameAnswers` (SQLite, PostgreSQL)
- [x] `TestCSVImportTakesAnOptionWithASpaceAtItsEnd`
- [x] The docs say that `like` on a date sees the database's own text

# Related Files
internal/datastore/rows.go
internal/api/handlers/datastores_csv.go
