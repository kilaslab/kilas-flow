---
id: BUG-tz4k7d
title: Dates that two steps read differently, or not at all
status: done
priority: high
labels:
    - expressions
    - nodes
    - dates
created: "2026-12-27T02:30:00Z"
updated: "2026-12-27T03:00:00Z"
---

# Description

Found by running a shop's workflows in Asia/Jakarta against data tables, PostgreSQL, SQLite, CSV and XLSX files and JSON, and comparing with Node and Luxon.

# Acceptance Criteria
- [x] A date in a PostgreSQL text column is ISO 8601: `TestATextParameterTakesADate`
- [x] A date inside an item or a list reaches HTTP queries and headers, data tables, SQL parameters and files as a date: `nodes/date_in_item_test.go`
- [x] A data table's date reads like its text right after the step: `TestAnItemsDateReadsLikeItsText`, and stays a date: `TestAnItemsDateStaysADate`
- [x] Date & Time rounds and counts on the wall clock: `TestTheDateNodeCountsOnTheWallClock`
- [x] Conditions, Date & Time and Wait read dates without seconds and with short offsets: `TestADateIsComparedWithATextInTheWorkflowsZone`, `TestParseReadsWhatOtherPeoplesAPIsSend`
- [x] Sunday may be 7 in a cron expression: `TestSundayMayBeSeven`
- [x] `setZone` keeps the clock when told to: `TestFromFormatReadsWhatLuxonReads`

# Notes

- Left as they are: the Date of a Code step is on the server's clock, a data table reads text without an offset in UTC, `new Date()` goes into a DATE column as the day in UTC, and MySQL takes a date in UTC.

# Related Files
internal/expression/storeddate.go, internal/expression/luxon.go, internal/sqlnode/text_parameters.go, nodes/datetime.go, internal/scheduler/sunday.go
