---
id: BUG-c5q893
title: Under Continue (regular output) an item a step could not check went on as a match
status: done
priority: medium
created: "2027-01-01T17:23:06Z"
updated: "2027-01-01T17:23:07Z"
---

# Description

With *On error* set to *Continue (regular output)*, an item that a step cannot check has to be no match. If and Filter do that. Others put an error item on their first output, which means something else there:

1. Switch: it left by the output of the first rule, without its fields.
2. Remove Duplicates with a history: one item without a value failed all of them, and as many error items went on as new ones. With an error output the good items went there too. The message counted items from 0.
3. Compare Datasets: a failure of the step put an error item in "In A only".
4. Limit: a Max items it could not read handed on one error item for each item that came, however many.

# Expected

1. Switch: to the fallback where there is one, and otherwise left out, as an item that matches no rule.
2. Only the item without a value fails. The others are compared and remembered. The failed one is left out, and as the history does not have it a later run checks it again.
3. Nothing goes on.
4. One error item.

The error output takes failed items with their fields as before.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnItemAStepCouldNotCheckIsNoMatch`
- [x] The message names the item counted from 1: `TestRemoveDuplicatesKeepsOnlyHigherIncrementalValues`
- [x] The docs say where such an item goes

# Related Files
- internal/engine/runner.go
- internal/node/registry.go
- nodes/flow.go
- nodes/remove_duplicates_history.go
- nodes/transform.go
- nodes/data_utility.go
- docs/src/content/docs/concepts/execution-model.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `9f3a425f` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `9f3a425f` — fix(nodes): an item a step could not check is no match in Switch, Remove Duplicates and Compare Datasets
