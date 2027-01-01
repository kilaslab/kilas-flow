---
id: BUG-d7w2jq
title: Dates in DATE columns, workbooks, conditions and Indonesian
status: done
priority: medium
labels:
    - nodes
    - expression
created: "2027-01-01T10:00:00Z"
updated: "2027-01-01T10:00:00Z"
---

# Description

`new Date()` in a `DATE` column of PostgreSQL was the day in UTC, the day before until 07:00 in Jakarta. MySQL refused it, and MariaDB refused a text with an offset in a `DATETIME`. A MySQL column with a default, read-only in an old list of columns, was left out without a word.

Extract From File gave a workbook's date as its serial number, and only the later of two columns with one name. A date condition read Unix seconds as January 1970. Months and weekdays were English only. A data table's date had no `.length`, `[0]`, `.at()` or `.concat()` in the run, and worked in the editor.

# Decision

- `new Date()` is still UTC text in an item. Only a whole parameter of a SQL step gets the moment, so the step knows which column it goes to.
- An Execute query does not know its columns, so a date goes to MySQL in UTC as before. Its help names `{{ $today.toISODate() }}` for a `DATE` column.
- A number from a hundred million to a hundred billion in a date condition is seconds. Strict types still refuse a number.
- Indonesian names are those Luxon writes. The Code step has its own list of languages and stays as it is.
- Steps saved before 0.2.0 go on as they were where a result changes: PostgreSQL, MySQL, Extract From File, If, Filter and Switch.

# Acceptance Criteria
- [x] `TestALiveDateColumnGetsTheWorkflowsDay`, `TestAWriteReachesTheColumnsThatItsTableGotLater` (PostgreSQL, MariaDB)
- [x] `TestAFormatTellsADateFromANumber`, `TestExtractFromFileGivesTheDatesOfAWorkbook`, `TestExtractFromFileKeepsBothColumnsOfOneName`
- [x] `TestALooseDateConditionReadsATimestamp`, `TestStepsThatCompareReadUnixSeconds`
- [x] `TestTokensInIndonesianAreThoseOfLuxon`, `TestTheDateNodeWritesIndonesian`
- [x] `TestAnItemsDateReadsLikeItsText`, `TestADateInAnObjectReadsLikeItsTextInTheNextStep`

# Related Files
nodes/mysql_dates.go
nodes/extract_xlsx_dates.go
internal/conditions/conditions.go
internal/datetime/language.go
internal/expression/storeddate.go
