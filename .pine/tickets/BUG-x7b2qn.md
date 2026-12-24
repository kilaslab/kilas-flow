---
id: BUG-x7b2qn
title: An expression can make more text than the server has memory
status: done
priority: high
labels:
    - expressions
    - stability
created: "2026-12-24T06:00:00Z"
updated: "2026-12-24T06:40:00Z"
---

# Description

The step budget counts what an expression runs and not what it writes. Text that a `reduce` doubles, or a list that holds itself twice at every level, passed every limit.

# Acceptance Criteria
- [x] What a step makes is counted before it is made, and the expression stops with a sentence that says so: `TestAnExpressionStopsBeforeItFillsTheMemory`
- [x] A value nested too deep to write out stops it too: `TestAnExpressionStopsAtAValueNestedTooDeep`
- [x] A report over thousands of rows works as before: `TestALargeReportIsStillWritten`
- [x] `Array.from(list, function)` uses its function, which it left out without a word: `TestArrayFromTakesAFunction`

# Notes

- One text has at most 128 MiB, and so have the texts together that an expression collects in lists and objects. All its steps write at most 32 GiB, because a text built piece by piece is copied for every piece.
- Ordinary expressions take about 7% longer than before (200 rows mapped and joined: 85 to 92 µs).

# Related Files
internal/expression/textbudget.go
