---
id: BUG-n9qper
title: A run that starts again after a crash drops what it had itself let through Remove Duplicates
status: todo
priority: medium
created: "2027-01-01T19:55:38Z"
updated: "2027-01-01T19:55:38Z"
---

# Summary
Remove Duplicates, *Remove items processed in previous executions*: new orders, Remove Duplicates, a step that sends them. The server dies while that step works. The orders are in the history by then, so the run that another worker starts again drops all of them and ends as succeeded, and so does every later run. Nothing says that the orders were never sent. The same after a Wait, and in a workflow that the run calls. By value and above the highest value.

# Fix
Every value in the history now names who let it through: the execution, the attempt at it and, in a sub-workflow, the called execution (migration 000081). A run takes over what a broken-off attempt of its own has, and what a failed run has that it retries. That replaces reading the failed run's trace (BUG-3crnna), which was slow in a loop and impossible for a large run.

- Attempts before a Wait that the run goes on from are in its checkpoint (`claims`) and stay its own.
- A mark (highest number or date) remembers its last 100 steps with who made them.
- Rows from before the migration count for every run, as they did.

# Acceptance Criteria
- [x] Failing tests first: `TestARunThatStartsAgainGetsItsOwnItemsBack` (from the start twice, after a Wait, in a called workflow)
- [x] 3,000 random orders of runs, waits, broken-off attempts and retries give what they would if nothing had broken off
- [x] A real server killed with SIGKILL, on SQLite and PostgreSQL: [3 4] sent after the restart, nothing before
- [x] Two retries at once share the items out, each to one of them

# Related Files
- internal/repository/dedupe.go
- internal/engine/dedupe.go
- internal/engine/checkpoint.go
- nodes/remove_duplicates_history.go
