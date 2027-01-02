---
id: BUG-2e1dt8
title: IF, Filter and Switch did not say which item or which rule failed
status: done
priority: medium
created: "2027-01-01T17:40:07Z"
updated: "2027-01-01T17:40:08Z"
---

# Description

An item whose value a condition cannot read fails an IF, a Filter or a Switch. In a list of hundreds the message did not say which item it was. A Switch named the rule counted from 0, while the canvas counts Rule 1, Rule 2.

# Expected

The message has the item's number, counted from 1 and in the node's whole input, and the rule's as the canvas shows it.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnItemAStepCouldNotCheckIsNoMatch`

# Related Files
- nodes/flow.go
- nodes/executors.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `5f2a9cda` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `5f2a9cda` — fix(nodes): IF, Filter and Switch name the item that failed
