---
id: BUG-bf3r94
title: Execute Sub-workflow with one run per item failed all items for a fault in the first
status: done
priority: medium
created: "2027-01-01T17:36:20Z"
updated: "2027-01-01T17:36:21Z"
---

# Description

With *One run per incoming item* and *On error* set to continue, a field that could not be worked out on the first item failed every item, and no sub-workflow ran. The node resolved all of its parameters on the first item only to learn its mode. A field that failed on another item did not say on which.

# Expected

The first item fails alone, as any other. The message names the item, counted from 1, in both ways to send.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestPerItemModesOfWholeBatchNodesReportEachItem`

# Related Files
- nodes/subworkflow.go
- nodes/batch_shape_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `2d2ce0f1` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `2d2ce0f1` — fix(nodes): a fault in the first item fails only its own sub-workflow run
