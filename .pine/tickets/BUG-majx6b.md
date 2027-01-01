---
id: BUG-majx6b
title: A Coding Agent's permission over the server's limit is refused only by the run
status: done
priority: medium
created: "2027-01-01T17:38:57Z"
updated: "2027-01-01T17:38:58Z"
---

# Description

A Coding Agent node with the permission *Edit files and run any command* on a server whose `codingagent.max_permission` is `edit` saved and activated without a word. Every run was refused. The same for `codingagent.subscription_max_permission`, for a permission that does not exist (through the API), and for Maximum turns, cost or time of 0.

Cause: the node's definition did not know the operator's settings; `limited.go` and `signin.go` checked them in the run only.

# Expected

- Saving (validate, activate, a manual run) names the limit and its setting, in the run's own words.
- An import brings the node in; activating it says the same.
- After the operator lowers the ceiling, an active workflow still starts and its Coding Agent step fails with these words.
- A server without `codingagent.mode`, and the command line's own catalogue, check no ceiling.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestACodingAgentNodeIsCheckedWhenItIsSaved`
- [x] The run and the check share `codingagent.Ceilings`
- [x] Docs: the coding agent guide

# Related Files
- nodes/coding_agent.go
- internal/codingagent/limited.go
- cmd/kilasflow/coding_agent.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `aed8e872` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `aed8e872` — fix(nodes): a Coding Agent over the server's limit is refused when saved
