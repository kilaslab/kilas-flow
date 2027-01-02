---
id: BUG-f4w8sy
title: Merge, Limit, Loop Over Items, Wait and Remove Duplicates saved settings that they read as others
status: done
priority: medium
created: "2027-01-01T17:36:18Z"
updated: "2027-01-01T17:36:19Z"
---

# Description

Settings that save and then mean something else at run time, without a word:

1. Merge: *Branch to keep* as the text "2" passed on input 1, and so did one the node cannot read. *Include unpaired items* as an expression was off. An unknown *Output type* was *Keep matches*.
2. Limit and Loop Over Items: 2.5 was 2.
3. Remove Duplicates with a history: the name of a field in place of an expression (`id`) is the same value for every item, so one item passed in the first run and none ever after.
4. Wait: *Limit wait time* as the text "true" was off, and an unknown limit type was an interval. An unknown unit, a text that is no date, or a pause longer than the server allows failed every run.

# Expected

A new or changed workflow is refused with the field named. One that is already active runs as before, apart from Merge: it passes on the branch that the text names, fails where it names none, and works out the expression for unpaired items.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestASettingNoRunHonoursIsRefusedWhenSaved`, `TestAStepOfTheWholeBatchWorksItsExpressionsOut`
- [x] An active workflow with such a setting still compiles (`CompileAdmitted`), in the same test
- [x] n8n import tests pass unchanged

# Related Files
- nodes/flow.go
- nodes/executors.go
- nodes/loop.go
- nodes/wait.go
- nodes/remove_duplicates_history.go
- nodes/parameter_bounds.go
- nodes/batch_parameters.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `4941d044` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `4941d044` — fix(nodes): refuse settings that Merge, Limit, Loop, Wait and Remove Duplicates read as others
- Files changed (base → working tree):

```
 nodes/batch_shape_test.go | 18 ++++++++++++++++++
 nodes/subworkflow.go      | 22 ++++++++++++++--------
 2 files changed, 32 insertions(+), 8 deletions(-)
```
