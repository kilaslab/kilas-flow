---
id: BUG-n6v4qe
title: A step that finds nothing puts out one empty item, and the steps after it run
status: done
priority: high
labels:
    - nodes
created: "2027-01-01T07:30:00Z"
updated: "2027-01-01T07:30:00Z"
---

# Description

HTTP Request put out `{}` for an answer of `[]`, Gmail and Google Drive did for a search without a result, and the Select of PostgreSQL and MySQL put out `{"rowsAffected": 0}`. In n8n the branch ends there, and so it does after every other search here. An imported "new mail, then Telegram" sent an empty message each time it ran.

# Decision

They put out nothing. Saved workflows may rely on the item, so they go on as they were: each revision has the defaults it was written against (`workflow_versions.defaults_version`, migration 72), and reading one from before puts the setting `emptyItemWhenNothingFound` on the steps that changed. The stored bytes stay. The setting shows only where it is on, and can be switched off.

A new `typeVersion` was the other way. It does not work here: an imported step keeps n8n's number, 4.2 for HTTP Request, which would have taken the new version in a workflow that was saved long ago.

An Execute query still says `{"rowsAffected": 0}`: it may have written. An empty body, `null` and `{}` are still one item.

# Acceptance Criteria
- [x] `TestAStepThatFindsNothingPutsOutNoItem`, `TestASelectWithoutARowPutsOutNoItem` (PostgreSQL, MySQL)
- [x] `TestAWorkflowFromBeforeKeepsItsEmptyItems` (SQLite, PostgreSQL), also after a restore
- [x] An agent's HTTP Request tool hears `[]`, not an error

# Related Files
internal/workflow/empty_item.go
nodes/core.go
