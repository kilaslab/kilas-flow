---
id: BUG-h7t4xa
title: A null in a text is written as the word null
status: done
priority: medium
labels:
    - expressions
created: "2027-01-01T09:30:00Z"
updated: "2027-01-01T09:30:00Z"
---

# Description

`Hello {{ $json.name }}!` with a name that is null sent "Hello null!" to customers. n8n writes nothing, and so did this server for a field that does not exist.

# Decision

Null is nothing in a text. A text that is JSON keeps it, or a body such as `{"a": {{ $json.x }}}` would break. The rule reads what the author wrote, not the kind of the parameter: a text is JSON if it begins with `{` or `[` and ends with `}` or `]`. So `[Order] for {{ $json.name }}` is none. Between quotes null is nothing in JSON as well.

It holds for saved workflows too, because an expression is not a step that could keep its old results. It has a line in the upgrade notes. JavaScript's own `'a' + null` and `${null}` stay "null".

# Acceptance Criteria
- [x] `TestANullInATextIsNothingButInJSON`
- [x] The same number of allocations in `BenchmarkOrdinaryExpressions`, and the same time within what the machine varies

# Related Files
internal/expression/expression.go
internal/expression/evaluator.go
