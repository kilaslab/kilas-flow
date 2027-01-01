---
id: BUG-pwv0nn
title: Microsoft Excel drops fields and rows without a word
status: done
priority: medium
created: "2027-01-01T17:41:44Z"
updated: "2027-01-01T17:41:45Z"
---

# Description

Microsoft Excel, Append, left data out without a word:

1. A field without a column of its name was dropped, also one mapped by hand whose column was renamed in the sheet. When no field had a column, the step added an empty row and said that it was added.
2. Raw mode writes the rows of the first item. With an expression that gives each item rows of its own, the rows of the others were lost.

# Expected

The run names the fields that are not saved, and the rows that are left out. An item of which nothing can be saved fails, as in a Data table.

# Acceptance Criteria
- [x] `TestExcelWorksheetAppendSaysWhatItDoesNotWrite` fails before the fix and passes after it

# Related Files
- nodes/microsoft_excel_exec.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `72886613` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `72886613` — fix(nodes): Microsoft Excel says what an append does not write
