---
id: FEAT-ry8scj
title: 'Debug in editor: load an execution''s node outputs into the canvas as pinned data'
status: done
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T18:26:30Z"
updated: "2026-12-14T19:30:00Z"
---

# Description

Split out of FEAT-zn5rqy on 2026-12-03. Pinned data (FEAT-70j6dn) now exists: `setPinnedData` in `web/src/lib/workflow-editor/document.ts` and `pinned-data.ts`.

# Acceptance Criteria
- [x] "Debug in editor" on an execution opens its workflow in the editor with the run's node outputs loaded as pinned data
- [x] The 256 KB per-node limit holds, and redacted or binary output is never pinned (the node is skipped and the user is told which)
- [x] The action is offered only to a caller who may write the workflow, and nothing is saved until the user saves

# Notes

**2026-12-14:** done. A finished run's page has **Debug in editor**, which opens `/app/workflows/{id}?debug={execution}`. The page takes the parameter off the address, loads the execution, checks it belongs to this workflow, and the editor pins each node's output from the run by node ID (`web/src/lib/workflow-editor/debug-execution.ts`) and draws the run on the canvas. Already pinned nodes keep their pin. Binary output, output past 256 KB, output holding the server's `[redacted]` marker and data-table nodes (whose trace stores counts) are skipped and named in a notice; `pinnableOutput` now refuses redacted output everywhere, matching the engine's reuse rule. The pins are a draft edit: nothing is saved until Save, and Undo removes them. The dashboard has no read-only role today, so the button shows to every dashboard user; a locked or previewing canvas refuses the load with a message.
