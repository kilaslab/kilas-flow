---
id: BUG-02cyqd
title: Limit and Duplicate count take a number that is none
status: done
priority: medium
created: "2027-01-01T17:52:31Z"
updated: "2027-01-01T17:52:33Z"
---

# Description

Settings that say how many took a number that is none without a word: Limit kept 2 items for 2.5, and Edit Fields with *Duplicate item* put out one item for -3.

# Expected

Refused when the step is saved, with the name of the field. A workflow that is active with such a number goes on as it did.

# Acceptance Criteria
- [x] `TestACountThatIsNoneIsRefusedOnSave` fails before the fix and passes after it

# Related Files
- nodes/parameter_bounds.go
- nodes/flow.go
- nodes/core.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `5585edb6` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `84e11d2b` — fix(nodes): a count that is none is refused on save
- Files changed (base → working tree):

```
 docs/src/content/docs/guides/code-javascript.md |  1 +
 internal/jsrun/console_test.go                  |  7 ++++
 internal/jsrun/js/runtime.js                    | 20 ++++++++++-
 nodes/batch_parameters_test.go                  | 44 +++++++++++++++++++++++++
 nodes/core.go                                   |  1 +
 nodes/flow.go                                   |  1 +
 nodes/parameter_bounds.go                       | 21 ++++++++++++
 7 files changed, 94 insertions(+), 1 deletion(-)
```
