---
id: BUG-4rx0kw
title: An active workflow whose output parser has a $ref stops after the upgrade
status: done
priority: medium
created: "2027-01-01T17:34:32Z"
updated: "2027-01-01T17:34:33Z"
---

# Description

A Structured Output Parser with a `$ref` ran in 0.1.0: the model is sent the whole schema, `$defs` included, and the parts the server reads were checked. The refusal added in this cycle sat in `Validate` and in the run, so an active workflow with such a parser would have failed every run after an upgrade.

# Expected

Saving and activating refuse it, naming the place. An active version goes on.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnActiveVersionKeepsASettingThatIsRefusedNow` (case "parser")

# Related Files
- internal/ai/outputschema.go
- nodes/ai.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `ffa5c845` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `ffa5c845` — fix(nodes): an active output parser with a reference goes on
