---
id: BUG-c5sh7k
title: 'Google Sheets differs from n8n for missing values, tabs that are there and early versions'
status: done
priority: medium
labels:
    - google-sheets
    - n8n
created: "2027-01-02T01:40:00Z"
updated: "2027-01-02T02:50:00Z"
---

# Description

Found by going through the situations that a Google Sheets step meets, operation by operation, against Google's documentation and what n8n does.

- A filter on a field that the item lacks found every row whose cell is empty.
- Creating a tab that is there already failed the run. n8n leaves the item out.
- Append or Update refused a sheet whose header row isn't there yet, where Append writes it.
- A link with `/u/0/` was no spreadsheet link.
- The list of sheets offered charts.
- Imported steps of version 4.0 wrote values as typed, those up to 4.1 read the sheet for each item, and the report said nothing of a row per filter before 4.6.

# Acceptance Criteria
- [x] Each of these has a test that failed before
- [x] With On Error set to go on, a tab that is there stays an error
- [x] The import report says what this server does another way

# Related Files
nodes/google_sheets_exec.go, nodes/google_sheets_write.go, nodes/google_sheets_structure.go, internal/interop/n8n/googlesheets.go, internal/loadoptions/googlesheets.go
