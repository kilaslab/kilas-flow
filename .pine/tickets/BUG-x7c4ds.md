---
id: BUG-x7c4ds
title: An expression can stop the server
status: done
priority: high
labels:
    - expressions
    - stability
created: "2026-12-24T07:00:00Z"
updated: "2026-12-24T07:40:00Z"
---

# Description

An expression whose functions call each other without end used up the stack, and one that makes a text, a list or a pattern much larger than its item used up the memory. Either ended the process, with the runs of every workspace in it. The step budget sees neither. 0.1.0 has both.

# Acceptance Criteria
- [x] Such an expression fails its step with a sentence that says which limit it met, and the server goes on: `TestAnExpressionStopsAtItsLimits`
- [x] Large ordinary expressions and the deepest one that parses work as before: `TestOrdinaryExpressionsAreFarFromTheLimits`
- [x] No speed lost: the same within noise for fields, templates, map and filter; `JSON.stringify` of 200 rows takes 10% longer.

# Notes

Every parameter, filter, pack template and preview goes through `expression.Evaluate` or `FillSlots`, where the limits are caught. The Code node has limits of its own.

# Related Files
internal/expression/limits.go
