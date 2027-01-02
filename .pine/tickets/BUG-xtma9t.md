---
id: BUG-xtma9t
title: 'MCP Client Tool: a list from an expression hides no tool'
status: done
priority: medium
created: "2027-01-01T17:54:50Z"
updated: "2027-01-01T17:54:51Z"
---

# Description

On the MCP Client Tool, an expression in Tools to hide that gives a list hides nothing: the list is read as its JSON text and split at the commas. An expression in Tools to expose or Tools to hide that gives nothing counts as an empty field, so the agent gets every tool of the server.

Request timeout takes 0, a negative number or a word and uses the default.

# Expected

A list is read as names. An expression that gives nothing fails the node and names the field. The timeout is refused when the node is saved; an active version goes on.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestMCPClientToolExcludeListHidesTools`
- [x] `TestAnActiveVersionKeepsASettingThatIsRefusedNow`, case "MCP Client"

# Related Files
- nodes/ai.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `321e7b54` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `321e7b54` — fix(nodes): an expression in the MCP tool lists keeps its limit
