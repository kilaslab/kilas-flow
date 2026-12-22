---
id: BUG-d8q2nf
title: 'Integers from a database are not numbers to expressions and conditions'
status: done
priority: high
labels:
    - engine
    - expressions
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T14:50:00Z"
---

# Description

Database drivers answer with Go's `int64`; everything that reads an item knows
the types JSON decodes to. Until an item had been through JSON, `$json.price * 2`
was null, `$json.id > 0` false, `$json.qty + 1` "31", and a strict number
condition failed the run. Found by building a small shop backend on endpoints.

# Acceptance Criteria
- [x] The engine settles integers up to 2^53 to `float64` in every node's output, so an executor cannot reintroduce this.
- [x] Integers past 2^53 keep their type, and expressions and conditions compare and print them.
- [x] A test runs expressions and IF on a node that answers with `int64`, and fails without the fix.
