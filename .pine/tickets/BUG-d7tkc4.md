---
id: BUG-d7tkc4
title: Steps that take a field's name do not find a column with a dot in its name
status: done
priority: high
labels:
    - nodes
created: "2026-12-27T10:15:00Z"
updated: "2026-12-27T10:35:00Z"
---

# Description

A spreadsheet's column is often called "No. HP" or "Qty.". Sort, Summarize, Remove Duplicates, Merge by fields, Compare Datasets, Split Out, Aggregate, Rename Keys and Convert to File read every dot in a field's name as a path into an object, so they found nothing there and said nothing: Remove Duplicates took every row for the same one and kept only the first, Merge matched none, Sort left the order as it was and Summarize gave 0. Edit Fields wrote a second field beside the column.

# Acceptance Criteria
- [x] A field whose whole name is what the step names comes first; without one, the dots are a path: `TestStepsReadAColumnWithADotInItsName`
- [x] What a step makes of such a column keeps the column's whole name (`sum_Qty.`)

# Related Files
nodes/data_utility.go, nodes/transform.go, nodes/conditions.go
