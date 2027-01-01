---
id: BUG-9ge2k3
title: An active workflow with a number that is refused now stops after the upgrade
status: done
priority: medium
created: "2027-01-01T17:28:27Z"
updated: "2027-01-01T17:28:28Z"
---

# Description

Settings that the run replaces by a default (iterations of the AI Agent, a model's tokens, timeout and retries, sizes of text splitters, Top K, the time limits of HTTP Request and Code, Data table's Limit per input row) are refused since this cycle when no run can use them. The checks were in the definitions' `Validate`, which `CompileAdmitted` runs as well: an active workflow from 0.1.0 that holds such a number, for example an AI Agent with Maximum iterations 150 or a Vector Store with Top K 200, was refused on every webhook and schedule after an upgrade.

# Expected

Saving and activating refuse the number, naming the field. A version that is active goes on with the result it had.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnActiveVersionKeepsANumberThatIsRefusedNow`
- [x] `TestVectorStoreRoundTripOnSQLite`: a saved Top K of 200 searches for 100, and 0 for 4, as in 0.1.0; an expression outside the bound still fails the step

# Related Files
- nodes/parameter_bounds.go
- nodes/vectorstore_retrieve.go
- nodes/agent_options.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `78522ce7` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `78522ce7` — fix(nodes): an active workflow keeps a number that is refused when saved
