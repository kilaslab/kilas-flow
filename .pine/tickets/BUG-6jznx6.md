---
id: BUG-6jznx6
title: Remove Duplicates and Sort misread numbers longer than 2^53
status: done
priority: medium
created: "2027-01-01T17:24:18Z"
updated: "2027-01-01T17:24:20Z"
---

# Description

Items keep an integer past 2^53, such as an ID of Discord, X or a database, as the integer it is. Two steps did not know that type or rounded it:

1. Remove Duplicates, *Value is higher than any previous value*: an ID as text was read as a float64, so two IDs close to each other were the same and the later one was dropped. As a number it failed with "is not a number".
2. Sort compared such a number as text with any other: 9007199254740995 came before 95. Summarize left it out of a sum.

Cause: `numericValue` did not know int64 and uint64, and a mark was a float64.

# Expected

The mark compares numbers exactly. Marks that are already stored still read. Sort orders all numbers as numbers.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestRemoveDuplicatesTellsLongNumbersApart`, `TestSortOrdersByFieldsAndDirections`

# Related Files
- nodes/remove_duplicates_history.go
- nodes/transform.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `9e59eaac` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `9e59eaac` — fix(nodes): Remove Duplicates and Sort read numbers longer than 2^53
