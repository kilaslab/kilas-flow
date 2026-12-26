---
id: BUG-n8same
title: Workflows moved from n8n give the same result here, or the import says why not
status: done
priority: high
labels:
    - n8n
    - import
    - expressions
created: "2026-12-26T13:30:00Z"
updated: "2026-12-26T15:00:00Z"
---

# Description

The same workflow files were run in n8n 2.50 and here, and the items compared: every common node with its versions and settings, and 217 expressions. Several gave another value here without an error and without an entry in the import report, and some exports ran differently in n8n.

# Acceptance Criteria
- [x] An If or Filter of version 1 set to "any" stays "any", a Set of version 1, 2 and 3.0 to 3.2 writes the same fields, an HTML template is filled in, Markdown converts in its default mode, Merge keeps its settings: `same_result_test.go`, `html_import_test.go`, `markdown_import_test.go`
- [x] A missing field is not below a number in If, Filter and Switch: `same_result_test.go`, `triggerfilter_test.go`
- [x] Date differences, date properties, `flat(depth)` and `toBoolean` in expressions: `n8n_values_test.go`
- [x] Split Out splits every field it names, and Date & Time moves a date by a fraction: `TestSplitOutSplitsEveryFieldItNames`, `TestTheDateNodeMovesADateByAFraction`
- [x] An export of conditions and of Merge runs the same in n8n: `same_result_test.go`
- [x] The import names each expression that cannot run here, and each result that comes out in another shape: `TestImportNamesTheExpressionsThatCannotRun`, `TestImportNamesWhatComesOutInAnotherShape`, `TestFileMovedAsBase64SaysWhereTheTextIs`
- [x] Merge's Enrich Input 2 and "output data from" keep to the input they name, with three inputs too: `TestMergeCombinesStreamsEveryWayItAdvertises`

# Notes

- Still different, because a change would alter workflows that run today: Sort is case-sensitive, a missing value in a text is written `null`, an empty list from an HTTP request is one empty item, an item that gets a file loses its other fields, and an HTML selector with several matches joins them.

# Related Files
internal/interop/n8n/parameters.go, internal/interop/n8n/lost_expressions.go, internal/expression/methods.go, nodes/conditions.go, nodes/executors.go, nodes/datetime.go
