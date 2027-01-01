---
id: BUG-q5c9nr
title: CSV files, data tables and sums of text
status: done
priority: medium
labels:
    - nodes
    - datastore
created: "2027-01-01T12:00:00Z"
updated: "2027-01-01T12:00:00Z"
---

# Description

Every value of a CSV file is text. A data table refused `"2"` for a number column, so each import needed an Edit Fields step. Summarize gave 0 for the Sum of such a column, without a word, and its Max said 900 and not 12500.

A table gave other answers in PostgreSQL than in SQLite: the last microsecond of a day was the next day, `-0` kept its sign, `like` on a date matched another text, and of several faulty columns the message named any one. A CSV import refused an option with a space at its end.

# Decision

- The Data table step converts a value when nothing is lost, in rows and in conditions. `"1.500"` (1.5 or 1500), `"0812"` and a number of 20 digits are refused as before. An empty text leaves a number or a date empty, as a CSV import does, and stays refused in a condition, where it would match every empty cell.
- The REST API and the table itself convert nothing.
- Summarize reads a text that is plainly a number as one, and the run names what a Sum or Average leaves out. Steps saved before 0.2.0 go on leaving text out, with that warning.
- PostgreSQL gets a date cut to milliseconds. SQLite keeps the microseconds that it was given, so a row written before still matches its own value.
- The second of two columns `phone` in an import goes into `phone_1`. Extract From File does the same, in BUG-d7w2jq.
- Left: `$('Name').first().binary` in a Code step. What the engine keeps of an earlier step's files has no file id, so code could read the name but not pass the file on, and workflows that return it today would fail. The guide says to use a Merge.

# Acceptance Criteria
- [x] `TestADataTableStepConvertsWhatFitsItsColumn`, `TestDatastoreAdvice`
- [x] `TestSummarizeReadsNumbersThatAreText`
- [x] `TestDatesAndZeroAreTheSameOnBothDrivers` (SQLite, PostgreSQL)
- [x] `TestImportTakesAnOptionWithSpacesAroundIt`, `TestImportReadsTheSecondColumnOfAName`

# Related Files
nodes/datastore_convert.go
nodes/summarize_texts.go
internal/datastore/filter.go
internal/api/handlers/datastores_csv.go
