---
id: FEAT-h9w3ec
title: The canvas reads whole, stays still and answers the pointer
status: done
priority: medium
labels:
    - editor
    - canvas
    - a11y
created: "2026-12-23T02:10:00Z"
updated: "2026-12-23T03:10:00Z"
---

# Description

A sweep of the workflow editor found three kinds of friction. The canvas cut its own words: an agent's slots read "Chat Mo…" and "Output …", a step's name stopped at about twenty letters, a phone showed one letter of the workflow's name. It moved while one was looking at it: every copy, paste and run opened a strip that pushed all nodes down. And it did not take what the pointer offered: a wire dropped on a node opened the picker, its end could not be moved, and a right click opened the browser's menu. A run could not be stopped from the editor at all.

# Acceptance Criteria
- [x] Every slot under a hub shows its whole name in one row, in the editor and in the replay; a step's name takes a second line and shows in full on hover
- [x] A step added after a hub stands as far from its tile as from any other
- [x] A double click writes on a sticky note, as one undoable edit; ordered lists keep their numbers
- [x] One Tidy up; the workflow's name has room on a wide screen and is readable on a phone
- [x] What an action or a run came to is shown over the canvas and can be dismissed; a list that opens above the canvas leaves the nodes where they are on screen
- [x] The canvas's run button is Stop while a run goes, and a stopped run is not reported as a failure
- [x] The shortcut list closes on Escape and gives focus back; focus also returns after a rename, a cancelled Publish or Restore, and a restore
- [x] A refused activation lists each fault once
- [x] A wire dropped on a node connects to its first port that can take it, and either end of a wire can be dragged to another step
- [x] The canvas, a wire and a selection have the editor's own menu
- [x] The panel shows for one selected node, not for several; wires show their actions when hovered or selected alone
- [x] What is pasted lands in the middle of the view; letting go of one node of 300 redraws only that node
- [x] The page scrolls over a replayed canvas; Ctrl, Cmd or a pinch zooms it

# Implementation Plan

# Notes

A hub's minimum width follows its slot count (`hubMinWidth`), 48 px a slot, so three slots and fewer keep the old tile. Saved positions are not touched.

A host that does not pass `onStop` (the embedded editor) keeps the button that only says a run is going. Attachment wires have no grips: their slots' names are there.
