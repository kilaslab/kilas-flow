---
id: BUG-s3wq7k
title: Rows of overlapping runs in Google Sheets and Excel, and limits for the calculator and dotted names
status: done
priority: high
labels:
    - nodes
    - stability
created: "2026-12-26T14:00:00Z"
updated: "2026-12-26T16:10:00Z"
---

# Description

Two runs that append to one spreadsheet at the same time each read the last used row, wrote below it, and the second replaced the row of the first without an error. The calculator and the nodes that write a dotted field name had no limit on how deep an expression or a name nests, as expressions have.

# Acceptance Criteria
- [x] Eight runs at once that append to a Google sheet leave eight rows: `TestSheetsAppendKeepsTheRowsOfRunsThatOverlap`
- [x] Runs of one tenant write a document one after the other, a run that gives up leaves its place, another tenant waits for nobody: `TestDocumentWritersGoOneAfterTheOther`
- [x] Excel appends below a sheet whose only cell is a heading: `TestExcelWorksheetAppendBelowASingleHeading`
- [x] A calculation past 1000 levels fails its step: `TestCalculatorBoundsHowDeepAnExpressionNests`
- [x] A dotted field name past 1000 fields inside one another fails its step: `TestADottedNameHasABoundOnItsDepth`

# Notes

- Runs of two server processes on the same spreadsheet are not put in order. Google's own append ("Minimise API calls") finds the row itself.

# Related Files
nodes/document_writers.go, nodes/google_sheets_exec.go, nodes/microsoft_excel_exec.go, nodes/ai.go, nodes/data_utility.go, nodes/executors.go
