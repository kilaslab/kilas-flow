---
id: BUG-c7r2hw
title: The canvas says its names whole
status: done
priority: medium
labels:
    - editor
    - canvas
created: "2026-12-23T02:10:00Z"
updated: "2026-12-23T02:10:00Z"
---

# Description

The canvas cut what it had to say. An agent's slots read "Chat Mo…" and "Output …" in two rows over the wires, a step's name stopped at about twenty letters, and on a phone the workflow's own name was one letter. A step added after an agent landed against its tile, a sticky note could only be written in the panel, and the toolbar had a second Tidy up.

# Acceptance Criteria
- [x] Every slot under a hub shows its whole name in one row, clear of its neighbours, in the editor and in the replay
- [x] A step's name takes a second line, and hovering shows all of it
- [x] A step added after a hub stands as far from its tile as from any other
- [x] A double click writes on a sticky note, as one undoable edit; ordered lists keep their numbers
- [x] One Tidy up; the workflow's name has room on a wide screen and is readable on a phone
- [x] Wires show their actions when hovered or selected alone, not all at once when everything is selected
- [x] The page scrolls over a replayed canvas; Ctrl, Cmd or a pinch zooms it

# Implementation Plan

# Notes

A hub's minimum width follows its slot count (`hubMinWidth`), 48 px a slot, so three slots and fewer keep the old tile. Saved positions are not touched.
