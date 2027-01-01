---
id: FEAT-dwq2wx
title: Tools slot keeps its + after the first tool
status: testing
priority: medium
created: "2027-01-01T07:25:31Z"
updated: "2027-01-01T07:30:00Z"
---

# Description

An agent's attachment slots showed their `+` only while empty. The Tools port
takes any number of tools (no `maxConnections`), so after the first tool the
only way to add another was the generic picker plus a manual drag onto the
slot's handle.

The `+` now stays while the port takes one more connection. The rule lives in
`acceptsAnother` (ports.ts), which `canConnect` and the canvas node share, so
the button and the connection check cannot disagree. Single slots (Chat Model,
Memory, Fallback Model, Output Parser) still lose their `+` once filled.

# Acceptance Criteria
- [x] Tools keeps its `+` after one or more tools are attached
- [x] A full single slot (maxConnections 1) shows no `+`
- [x] The `+` opens the picker filtered to tools and wires the new node to Tools
- [x] Test case in the existing `canConnect port limits` block

# Related Files

- web/src/lib/workflow-editor/ports.ts
- web/src/lib/workflow-editor/ports.test.ts
- web/src/lib/components/workflow-editor/canvas-node.svelte

# Attachments

Checked in the editor on a copy of the dev database: added Calculator, then
Date & Time, both through the Tools `+`. Web suite: 194 files, 3515 tests pass;
svelte-check: 0 errors.
