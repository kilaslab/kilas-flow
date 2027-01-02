---
id: BUG-adetth
title: A Merge started before the branch that another Merge still had to bring
status: done
priority: medium
created: "2027-01-01T18:18:20Z"
updated: "2027-01-01T18:18:22Z"
---

Two Merges that wait, and a step between them that both lead to. The run started the second one while the first, which brings one of its inputs, had yet to run. The second ran once, without those items, and they were lost in it.

Cause: looking for the Merge that comes first, the search did not go back over a step it had passed on its way to another Merge.

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `78a371dd` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `306f94a7` — fix(engine): a Merge waits for the one that leads to it over a shared step
- Files changed (base → working tree):

```
 internal/engine/convergence.go |  6 +++++-
 nodes/batch_shape_test.go      |  4 ++--
 nodes/branches_meet_test.go    | 14 ++++++++++++++
 3 files changed, 21 insertions(+), 3 deletions(-)
```
