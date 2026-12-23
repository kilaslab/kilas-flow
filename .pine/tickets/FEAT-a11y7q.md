<<<<<<< HEAD
---
id: FEAT-a11y7q
title: The app can be used without a mouse, and CI says when that breaks
status: done
priority: high
labels:
    - accessibility
    - editor
    - frontend
created: "2026-12-23T06:50:00Z"
updated: "2026-12-23T07:20:00Z"
---

# Description

Nothing checked accessibility. In the editor, Tab opened the node picker from every node, so nobody without a mouse got past the first one to the zoom, Execute or the panel; two steps that were already there could only be connected by dragging; and a node told a screen reader its name but not what it is or how its run ended.

# Acceptance Criteria
- [x] Tab goes through the nodes and connections and on to the canvas's buttons; on a selected node it still adds a step
- [x] Connect to… in a node's menu draws a connection without a drag
- [x] A node describes its type, whether it is off or pinned, how its last run ended and which keys work on it, in the reader's language
- [x] Shortcuts of one key can be turned off
- [x] A form that comes back incomplete opens on the first field to look at
- [x] A browser test runs axe-core's WCAG 2.2 A and AA rules over the main surfaces in both themes, fails on a serious finding, and is shown to fail on a planted one
- [x] The docs say what is checked and what is not

# Implementation Plan

# Notes

Not a claim of conformance: no real screen reader, no outside audit. The findings of the audit, with what stayed open, went to the lead of the UI sweep.
||||||| b575cc111
=======
---
id: FEAT-a11y7q
title: The app can be used without a mouse, and CI says when that breaks
status: done
priority: high
labels:
    - accessibility
    - editor
    - frontend
created: "2026-12-23T06:50:00Z"
updated: "2026-12-23T07:20:00Z"
---

# Description

Nothing checked accessibility. In the editor, Tab opened the node picker from every node, so nobody without a mouse got past the first one to the zoom, Execute or the panel; two steps that were already there could only be connected by dragging; and a node told a screen reader its name but not what it is or how its run ended.

# Acceptance Criteria
- [x] Tab goes through the nodes and connections and on to the canvas's buttons; on a selected node it still adds a step
- [x] Connect to… in a node's menu draws a connection without a drag
- [x] A node describes its type, whether it is off or pinned, how its last run ended and which keys work on it, in the reader's language
- [x] Shortcuts of one key can be turned off
- [x] A form that comes back incomplete says so in its title, and a required group of boxes says that it is required
- [x] A browser test runs axe-core's WCAG 2.2 A and AA rules over the main surfaces in both themes, fails on a serious finding, and is shown to fail on a planted one
- [x] The docs say what is checked and what is not

# Implementation Plan

# Notes

Not a claim of conformance: no real screen reader, no outside audit. The findings of the audit, with what stayed open, went to the lead of the UI sweep.
>>>>>>> fix/accessibility
