---
id: BUG-q3jhz8
title: Canvas and Logs count an agent's sub-nodes as run when they only handed over configuration
status: testing
priority: medium
created: "2027-01-01T09:05:33Z"
updated: "2027-01-01T09:15:00Z"
---

# Description

After a chat run of an AI Agent, every attached sub-node (model, memory, all
tools) showed a green check with "1 item", including tools the model never
called. The Logs list put them all before the agent.

# Steps to Reproduce

1. AI Agent with a chat model, Simple Memory, Calculator Tool and four Data table tools.
2. Ask in the test chat "listkan product yg available" (session ebf2304d…, execution exec_01a2d07b…).
3. Every node is green; Logs reads Chat, Model, Calculator, the four tools, Memory, AI Agent.

# Root Cause

`internal/engine/runner.go` `configReady` runs each attachment before its
agent so it can hand over its configuration (`$ai` descriptor), and each
handoff is a node run with status succeeded. `runOverlayViews` and
`runOverview` read those rows as runs. What a sub-node actually did is in
the agent's `aiLog` (model calls, tool calls with `source` = tool node name).

Only the agent loop (`internal/ai/loop.go`) logs calls; chains and classifiers
do not, so their sub-nodes follow the parent's status.

# Fix

UI only (owner's choice; engine and stored records unchanged, old executions
render right too):
- `web/src/lib/workflow-editor/attachment-runs.ts`: sub-nodes, calls of a run, calls through a sub-node.
- `runOverlayViews`: a sub-node shows the calls made through it (model: runs = model calls; tool: runs = its calls), memory/parser follow the agent, unused tools show nothing, failed handoffs stay failed, attachment wires carry no item count.
- `stepRows` + Logs column: steps in run order, each agent followed by a failed handoff, then memory-like sub-nodes, then one line per call on its model or tool.

# Evidence

- Tests: `event-stream.test.ts` "an agent and its sub-nodes", `run-overview.test.ts` "stepRows" (failed before the fix). Web: 196 files, 3530 tests; svelte-check 0 errors.
- App: new chat run and the replay of exec_01a2d07b… show Model (2 runs), Simple Memory and Find products marked, Calculator/Add/Delete/Update unmarked; Logs: Chat, AI Agent, Simple Memory, Model, Find products, Model.

# Related Files

- web/src/lib/workflow-editor/attachment-runs.ts (new), event-stream.svelte.ts, run-overview.ts
- web/src/lib/components/workflow-editor/logs-column.svelte, logs-dock.svelte, workflow-editor.svelte
- CHANGELOG.md, docs/src/content/docs/guides/ai-agents.md

# Attachments
