---
id: PERF-u7t3kd
title: 'Undo, redo, Tidy up and select all on 300 nodes without a frozen page'
status: done
priority: medium
labels:
    - performance
    - web
    - canvas
created: "2026-12-23T16:10:00Z"
updated: "2026-12-23T17:00:00Z"
---

# Description

On a workflow of 300 nodes one undo, redo or Tidy up stopped the page for about 230 ms. A CPU profile of the canvas showed four causes:

- A node that had only moved was projected anew and lost the measurements Svelte Flow keeps on it. Flow draws a node without them wherever it is, in view or not, takes its wires off and measures it again: 300 tiles built and thrown away for one key press.
- Whether the workflow is changed was decided by writing both documents out as sorted JSON after every edit (8 ms).
- Tidy up worked the layout out (50 ms) and drew it in the same frame, and fitted the view twice.
- Select all started 600 CSS transitions, a border and a shadow per tile, in one frame.

# Acceptance Criteria
- [x] A node that only moved keeps its tile, its `data` and its measurements; one that changed in any other way is projected and measured as before.
- [x] Random edits, undos and redos draw the same canvas as one built from scratch.
- [x] The document comparison answers what comparing the sorted JSON answered.
- [x] Tidy up is one history step, and a key or button pressed right after it finds the canvas tidied.
- [x] Undo of a Tidy up gives back the view it was pressed at, and redo shows the whole workflow again; a view moved by hand stays.
- [x] An end-to-end test counts the tiles an undo draws, so a slow machine can't fail it.

# Decisions
- `data.workflowNode.position` may be older than the node's place. Nothing reads it; the Flow node's own `position` is the current one.
- Above 150 nodes (LARGE_CANVAS_NODES) the selection ring appears at once instead of fading in.
- The view after Tidy up, its undo and Fit view is worked out here and set once, together with the moved steps. The library's fitView drew the steps in the old view first, started its animation over with every step drawn on the way (seconds on a long chain), and one that was cut short stayed pending and moved the view at the next edit.
- A tile copies its lucide icon from the first one drawn, and has a toolbar only while it is the one node selected.
- Left: undoing a Tidy up of a long chain that was wholly in view builds some 200 tiles in one frame.
