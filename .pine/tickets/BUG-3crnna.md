---
id: BUG-3crnna
title: A retry dropped the items that the failed run had let through Remove Duplicates
status: done
priority: medium
created: "2027-01-01T17:51:57Z"
updated: "2027-01-01T17:51:58Z"
---

# Description

Workflow: new orders, Remove Duplicates against earlier runs, a step that sends them. The step fails because the service is down. The orders are in the history by then, so **Retry** on the failed run dropped all of them and ended as succeeded, and so did every later run. Nothing said that the orders were never sent.

# Expected

A retry starts at the first step and does again what the failed run did. Remove Duplicates lets through what it let through there, as often and in the same pass of a loop. The items come from the trace of the run that is retried, or of the one which that run retried if it never got to the step. A retry of a run that succeeded lets nothing through twice.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestARetryLetsThroughWhatTheFailedRunDid`, by value and above the highest value, over two retries
- [x] The docs say what a retry does here

# Notes
- Left open: a run that begins again because the server died. Its trace is removed when another worker takes it over, so nothing says what was let through.

# Related Files
- nodes/remove_duplicates_history.go
- internal/engine/dedupe.go
- internal/engine/wait_service.go
- internal/engine/runner.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `8e60f08e` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `8e60f08e` — fix(engine): a retry keeps the items that the failed run let through Remove Duplicates
