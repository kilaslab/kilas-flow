---
id: BUG-951z5y
title: The answer of the last node is the step before it when one item failed
status: done
priority: medium
created: "2027-01-01T17:52:09Z"
updated: "2027-01-01T17:52:10Z"
---

# Description

A webhook that answers *When the last node finishes* passed over the last node with all of its items when it failed on one of several and was set to continue. The caller got the data of the step before it, with a 200, as if that were the result.

# Expected

The answer has the items that went well. A failed one says `Error in workflow` and no more, since its message names nodes and services. A node that failed on every item is still passed over.

# Acceptance Criteria
- [x] Failing test first: `TestTheLastNodeAnswersWithTheItemsItDidNotFailOn`

# Related Files
- internal/webhook/webhook.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `9092bfe8` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `9092bfe8` — fix(webhook): the last node answers with the items that it did not fail on
