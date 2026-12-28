---
id: BUG-r3wcp8
title: Steps do not find a column with a comma, a colon or a space at its end in its name
status: done
priority: high
labels:
    - nodes
created: "2026-12-27T10:30:00Z"
updated: "2026-12-27T10:50:00Z"
---

# Description

Sort, Summarize, Aggregate, Remove Duplicates, Merge by fields, Split Out and Edit Fields take the names of fields as one text with commas between them. A form's column is often called "Place, date of birth", which was read as two fields that no item has; "Start: time" was read by Sort as "Start" with a direction, and the space of "name " was cut off. Nothing said so: Remove Duplicates kept one row of all, Merge matched none, Sort left the order as it was.

# Acceptance Criteria
- [x] What is a column of the items is read as one name, alone and among others: `TestStepsReadColumnsWithOddNames`
- [x] Without such a column every list is read as before, and at the same speed

# Related Files
nodes/field_names.go

# Also here
`"\ud83d\ude00"` in an expression is the emoji, not two broken characters: `TestAnEscapedPairIsOneCharacter`
