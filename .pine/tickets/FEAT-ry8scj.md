---
id: FEAT-ry8scj
title: 'Debug in editor: load an execution''s node outputs into the canvas as pinned data'
status: todo
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T18:26:30Z"
updated: "2026-12-02T18:26:30Z"
---

# Description

Split out of FEAT-zn5rqy on 2026-12-03. Pinned data (FEAT-70j6dn) now exists: `setPinnedData` in `web/src/lib/workflow-editor/document.ts` and `pinned-data.ts`.

# Acceptance Criteria
- [ ] "Debug in editor" on an execution opens its workflow in the editor with the run's node outputs loaded as pinned data
- [ ] The 256 KB per-node limit holds, and redacted or binary output is never pinned (the node is skipped and the user is told which)
- [ ] The action is offered only to a caller who may write the workflow, and nothing is saved until the user saves
