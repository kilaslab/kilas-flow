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

A retry starts at the first step and does again what the failed run did. Remove Duplicates lets through what it let through there, as often and in the same pass of a loop. The items come back to it from the history, which knows who let them through. A retry of a run that succeeded lets nothing through twice.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestARetryLetsThroughWhatTheFailedRunDid`, by value and above the highest value, over two retries
- [x] The docs say what a retry does here

# Notes
- Reading the trace was slow in a loop and impossible for a large run. BUG-n9qper replaces it, and covers a run that begins again because the server died.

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
