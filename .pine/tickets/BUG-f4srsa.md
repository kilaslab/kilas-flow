---
id: BUG-f4srsa
title: An object as text has its ampersands written as \u0026
status: done
priority: medium
created: "2027-01-01T17:45:36Z"
updated: "2027-01-01T17:45:37Z"
---

# Description

An object or a list that became text had `&`, `<` and `>` written as `\u0026`, `\u003c` and `\u003e`: a String field of Edit Fields, a cell of Google Sheets or Microsoft Excel, a cell of an HTML table, and any text field of a step that was given an object, such as a message. It is valid JSON, but people read it: "Jones \u0026 Co". Cause: `json.Marshal` escapes for a web page. Expressions no longer did this.

# Expected

The characters stand as they are.

# Acceptance Criteria
- [x] `TestSetWritesN8nsValuesForEmptyAndTextualInput` and `TestSheetsWritesAListAsPeopleReadIt` fail before the fix and pass after it

# Related Files
- nodes/convert_to_file.go
- nodes/http.go
- nodes/assignments.go
- nodes/google_sheets_write.go
- nodes/html.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `a0e976a2` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `a0e976a2` — fix(nodes): an object as text keeps its & and <
