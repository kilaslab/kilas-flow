---
id: BUG-j5of2q
title: Old faults of the JavaScript engine and of the Code node's runtime
status: done
priority: high
labels:
    - code-node
    - js-runtime
created: "2026-12-26T20:15:00Z"
updated: "2026-12-26T21:10:00Z"
---

# Description

Comparing tens of thousands of random programs and hand-written code with Node 22 found faults that upstream's goja has too, and three of our runtime:

- A sort with `(a - b) * -1` or `-(a - b)` turned the order of equal rows around, in the Sort node's Code type as well.
- A comparator that shortened the array ended the script with "a fault in the server"; one that threw left the array half sorted.
- `eval` in a `switch` that declares a variable ended the script's process.
- `a < b < c` was read as `a < (b < c)`.
- `[-0].includes(0)` was false, `x++` on `-0` gave a 1 that `includes`, `Map` and `Set` did not find, and `Math.sign("x")` was `"x"`.
- Returning a date gave "a fault in the server" with the name of a Go type.
- `console.time`, `group`, `count` and `assert` were not functions.
- `throw { message: 'x' }` showed "[object Object]".

# Acceptance Criteria
- [x] Equal rows keep their order for every way to say "equal", and the array may change while it is sorted: `third_party/goja/sort_test.go`, `internal/jsrun/comparator_test.go`
- [x] The other faults of the engine: `switch_test.go`, `relational_test.go` and `number_test.go` in `third_party/goja`
- [x] The ECMAScript suite passes, also with every loop translated at its first pass: `make goja-test`
- [x] A returned date, `console.time` and a thrown object: `internal/jsrun/jsrun_test.go`, `internal/jsrun/console_test.go`
- [x] Loops are not slower, measured against main in alternating runs

# Notes

- Two tests of upstream asked for the wrong order of a sort. They now ask for what ECMAScript says. `third_party/goja/PROVENANCE.md` lists each change.
- Not changed: `**` with a fraction is off in the last digit for more numbers than in V8 (`8 ** (1 / 3)`), and `arguments` follows the parameters of a function with default values.

# Related Files
third_party/goja/builtin_array.go, third_party/goja/builtin_typedarrays.go, third_party/goja/compiler_stmt.go, third_party/goja/parser/expression.go, third_party/goja/builtin_math.go, third_party/goja/vm.go, internal/jsrun/js/runtime.js
