---
id: BUG-x7b2qn
title: Limits on the memory, depth and text work of one expression
status: done
priority: high
labels:
    - expressions
    - stability
created: "2026-12-24T06:00:00Z"
updated: "2026-12-24T08:30:00Z"
---

# Description

The step budget counts what an expression runs. It should count too what the expression makes, how long the texts are that it works through and how deep its functions call each other, so that one expression can't slow a server down for everybody.

# Acceptance Criteria
- [x] What an expression makes is counted before it is made, and stops at 128 MiB held at a time: `TestAnExpressionStopsAtItsLimits`
- [x] Functions that call each other too deep, and values nested too deep to write out, stop it: the same test
- [x] Work on a long text counts as steps by its length: the same test
- [x] Large ordinary expressions work as before: `TestLargeOrdinaryExpressionsAreNotStopped`
- [x] Every expression in the tests, templates, docs and skills, and 500,000 generated ones, answer as before (compared with the version before, not part of the repository)
- [x] An error names a list or an object and cuts a long text, instead of writing out the item: `TestErrorsLeaveThePayloadOut`
- [x] `Array.from(list, function)` uses its function, which it left out without a word: `TestArrayFromTakesAFunction`
- [x] Expressions beside each other take turns above 8 MiB, results that add up stop when the server is nearly full, a small server allows less, and an expression ends with its node: `share_test.go`

# Notes

- What was made on the way to a value is given back when the value is there, so a map over many rows may use a megabyte for each.
- A result may have 256 MiB, because most of it can be the item's own data.
- A long text that `+`, a template or `concat` adds to is added to in place. A report built by `reduce` took the square of its length: 10,000 rows of 150 bytes took 9 seconds and take 10 milliseconds.
- `unique` compares by a set, `sort()` makes each entry's text once, `match()` compiles a pattern once for a list, `$('Name')` in a function is read once, and a time zone is loaded once.
- Small expressions take as long as before. The numbers are in the pull request.

# Related Files
internal/expression/limits.go, internal/expression/writing.go, internal/expression/runes.go, internal/expression/pattern.go, internal/expression/share.go
