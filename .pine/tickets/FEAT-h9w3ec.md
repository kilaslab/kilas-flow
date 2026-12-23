---
id: FEAT-h9w3ec
title: Wires and menus answer the pointer where it is
status: done
priority: medium
labels:
    - editor
    - canvas
created: "2026-12-23T02:40:00Z"
updated: "2026-12-23T02:40:00Z"
---

# Description

A wire dropped on a node, but not on its port, opened the step picker instead of connecting. The end of a wire could not be moved: it had to be deleted and drawn again. A right click on the canvas, a wire or a selection opened the browser's menu. With several nodes selected the panel showed the first one as if it stood for all.

# Acceptance Criteria
- [x] A wire dropped on a node connects to its first port that can take it
- [x] Either end of a wire can be dragged to another step as one undoable edit; let go over nothing, it stays
- [x] The canvas, a wire and a selection have the editor's own menu, reachable and closable by keyboard once open
- [x] What is pasted lands in the middle of the view, and letting go of one node of 300 redraws only that node
- [x] The panel shows for one selected node, not for several

# Implementation Plan

# Notes

The grips sit on the wire beside the ports, so a port still starts a new wire. Attachment wires (an agent's model, memory, tools) have no grips: their slots' names are there.
