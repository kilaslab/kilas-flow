---
id: FEAT-evrynode
title: 'Canvas: every step by keyboard, whole on a phone, and room for many outputs'
status: done
priority: medium
labels:
    - ui
    - canvas
    - accessibility
created: "2026-12-23T16:12:00Z"
updated: "2026-12-23T17:10:00Z"
---

# Description

The canvas draws only the nodes in view, which keeps panning smooth, so Tab knew
nothing of the others: on 300 steps it reached 65 and left. On a phone the
toolbar of the first and the last step ran off the side. A Switch with four
outputs or more had its ports, names and + buttons on top of each other.

# Acceptance Criteria
- [x] Tab reaches every step of a workflow of any size, in the order of the flow, each brought into view, and leaves the canvas after the last one. Shift+Tab does the same the other way.
- [x] Panning 300 nodes is as smooth as before: they are still not all drawn.
- [x] A step's toolbar is whole on a canvas 360 and 390 px wide, wherever the step is.
- [x] A node with four or more ports on a side gives each a row, in the editor and in the replay. Saved positions keep their meaning.
- [x] Tidy up stacks the branches in the order of the outputs.

# Decisions
- **Tab is led, not the drawing switched on.** Drawing all nodes while the focus is on the canvas would give up the frames the option buys, and Tab would go in the order the nodes are saved in, wires first.
- **Connections come after the step they leave**, not all of them before the first step.
- **A tall tile grows around its middle** (Svelte Flow's `origin`), so the wire into it stays straight, and a neighbour in an old workflow gives up half the room at most.
- **Up to three ports a side stay as they were.**

# Not done
- A Switch with six outputs or more touches the name of a step placed right above or below it in an import. Tidy up, or moving it, makes room.
