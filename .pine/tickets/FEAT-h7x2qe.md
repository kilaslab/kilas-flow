---
id: FEAT-h7x2qe
title: Expressions read regular expressions, new Date(), spread and functions with a body
status: done
priority: high
labels:
    - expressions
    - n8n-import
    - editor
created: "2026-12-26T18:00:00Z"
updated: "2026-12-26T22:00:00Z"
---

# Description

About one in nine of the most used public n8n templates failed here on its first item, because its expressions use JavaScript that the evaluator refused. The common part of it works now, inside the same limits of steps, memory, nesting and time. There is still no JavaScript engine in the evaluator, and what it cannot answer as JavaScript does is an error that says why.

# Acceptance Criteria
- [x] Regular expressions with the flags `g i m s u`, `new RegExp()`, `match`, `matchAll`, `replace` with `$1` and functions, `split`, `search`, `test` and `exec` answer as Node 22 does or refuse: `internal/expression/node_parity_test.go`, made by `scripts/expression-parity.mjs`
- [x] `new Date()`, `Date.now()`, `Date.parse()`, `Date.UTC()` and the methods of a Date, on the workflow's clock
- [x] Spread, computed keys, `typeof`, comments, a last `;`, `new Set()`, destructured parameters, and functions with `const`, `if` and `return`
- [x] `$if`, `$ifEmpty`, `$max`, `$min`, `toLocaleString()` in American English, and the functions of n8n whose answer is certain
- [x] What templates write works, and what is refused says why: `internal/expression/javascript_test.go`
- [x] Everything new counts its steps and memory: `limits_test.go`, `counted_test.go`
- [x] The editor splits, colours and marks the same text the server does: `internal/expression/testdata/syntax.json`, read by both
- [x] An import no longer reports what works: `internal/interop/n8n/same_result_test.go`
- [x] An ordinary expression is as fast as before and allocates the same: `bench_test.go`

# Notes

- Patterns are matched by Go's engine, whose time follows the length of the text. It has no lookahead, no lookbehind and no backreference; those are refused when the expression is read.
- A Date's days and hours are those of the workflow's zone. n8n uses the zone of its process, which its setup guide has people set to the same one.
- Left out: functions of n8n whose answer its description does not settle (`toTitleCase`, `toSnakeCase`, `isEmail`, `merge`, `pluck` and others), `$jmespath`, loops, assignment, `new URL()`.
