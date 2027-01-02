---
id: BUG-m1teys
title: A Merge behind a step that two branches feed lost the items of all but the last branch
status: done
priority: medium
created: "2027-01-01T18:16:14Z"
updated: "2027-01-01T18:16:16Z"
---

IF > A and B, both into X, X into input 1 of a Merge. X runs twice, once for each branch, and the Merge got only what the last run put out. The items of the other branch were gone, and the run succeeded. The same for a step further on, for Compare Datasets and for a store with two loaders.

Cause: what an edge delivered to a node that branches meet in was the last run of its source. That is right for a step a loop goes back to, and wrong for one that several branches lead to.

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `d0e0e342` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `d0e0e342` — fix(engine): a Merge gets every branch that a step before it ran for
- Files changed (base → working tree):

```
 nodes/batch_shape_test.go | 4 ++--
 1 file changed, 2 insertions(+), 2 deletions(-)
```
