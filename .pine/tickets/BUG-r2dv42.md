---
id: BUG-r2dv42
title: A Loop Over Items left in the middle of a list took the next list for what came back
status: done
priority: medium
created: "2027-01-01T17:12:46Z"
updated: "2027-01-01T17:12:47Z"
---

# Description

A Loop Over Items inside another loop can be left before its list is through: an error output leads straight on to the next item of the outer loop, a step drops the batch, or the loop itself fails past its *Maximum iterations* while it continues on error. The next list it got was then taken for what its body gave back. Its items left by `done` without having been through the body, mixed with those of the list before, and the rest of the old list went on in their place. After a failure past the maximum, every later list failed at once as well. The run succeeded.

Cause: the runner keeps a loop's place in its node state until `done`, and nothing cleared it when the batch never came back or when a tolerated failure ended the loop.

# Expected

Items that do not come back from the batch a loop is on begin a new list. A loop that failed and was told to continue begins anew too.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestALoopThatWasLeftBeginsAnew`
- [x] Loops that come to their end, meet in a Merge or wait for an approval run as before

# Related Files
- internal/engine/runner.go
- internal/engine/convergence.go
- nodes/branches_meet_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `482229b8` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `482229b8` — fix(engine): a loop left in the middle of its list begins with the next one
