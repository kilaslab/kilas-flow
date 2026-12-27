---
id: BUG-n5vqx2
title: A data table's CSV export writes a negative number as text
status: done
priority: medium
labels:
    - datastore
created: "2026-12-27T10:10:00Z"
updated: "2026-12-27T10:20:00Z"
---

# Description

The export puts a quote before a cell that a spreadsheet could read as a formula. It did so for the numbers of a number column too: -5 became '-5, which Excel, LibreOffice and Sheets take for a text and leave out of a sum.

# Acceptance Criteria
- [x] A negative number is exported as a number; a text that begins with `-`, `=`, `+` or `@` keeps its quote: `TestCSVExportNeutralisesFormulaCells`
- [x] An export of before, with the quote, can still be imported: `TestCSVImportAcceptsNeutralisedNumericCells`

# Related Files
internal/api/handlers/datastores_csv.go, internal/api/datastore_column_types_test.go
