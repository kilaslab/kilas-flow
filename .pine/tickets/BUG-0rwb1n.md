---
id: BUG-0rwb1n
title: A sub-workflow that ends in a Loop Over Items returned nothing
status: done
priority: medium
created: "2027-01-01T17:43:16Z"
updated: "2027-01-01T17:43:17Z"
---

# Description

A called workflow that goes trigger, Loop Over Items, steps and back to the loop, with nothing connected to `done`, returned no items. The caller's branch ended there, and both runs read succeeded. A webhook that answers with the last node returns the loop's items in that shape.

Cause: a call returns the output of the nodes that lead nowhere, and in this graph every node leads on.

# Expected

Where no node ends the run, the call returns what the last step put out.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestASubWorkflowThatEndsInALoopReturnsItsItems`
- [x] A called workflow with a last step returns the same items as before

# Related Files
- internal/engine/service.go
- internal/engine/subworkflow_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `c339f276` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `c339f276` — fix(engine): a called workflow that ends in a loop returns the loop's items
