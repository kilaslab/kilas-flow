---
id: BUG-k4u8ew
title: 'Editor and dashboard: thirteen small bugs found by driving them like a person'
status: done
priority: high
labels:
    - web
    - editor
    - datastore
created: "2026-12-26T14:20:00Z"
updated: "2026-12-26T15:10:00Z"
---

# Description

Found by driving the built server in Chromium, Firefox and WebKit through some 90 scenes (undo, copies, two tabs, a line that drops, odd values, double clicks, only the keyboard).

- Emptying an expression box, or deleting a text's last line break, moved the focus to the page: the next Backspace deleted the step.
- `1.05` typed into a row of query parameters, headers, body fields or sub-workflow inputs was saved as `15`.
- Copied steps that got a new name still read the originals through `$('Name')`.
- Steps moved with the arrow keys in a selection box were not saved.
- Delete on a switch or button of the panel, in the node view or the pinned data dialog deleted the step behind it.
- One request without an answer showed "Run failed" for a run that went on.
- "Save mine anyway" saved the draft that was refused, not the canvas.
- A read under way during a save put the revision before it back, and the next save was refused.
- A workflow renamed or switched on in the list opened as it was before.
- More than a hundred ticked rows of a data table could not be deleted.
- A value that does not fit its column was dropped without a word when another cell was opened.
- A double click on a button that opens a dialog closed the dialog again.
- An emptied step name became "Node".

# Acceptance Criteria
- [x] Each has its own commit, and a test that fails without it.
- [x] The whole end-to-end suite passes with all of them, and no visual baseline changes.

# Notes

- `nokey` is the class Svelte Flow leaves alone; it is on the panels and dialogs over the canvas, and not on the canvas itself.
- A dialog ignores a press outside in its first 500 ms (`ui/opening-press.ts`).
- Tests: `e2e/tests/typing-in-fields.spec.ts`, `editor-save-and-line.spec.ts`, and additions to `canvas-hands-on`, `datastore-grid`, `dashboard-lists` and `overlays`; vitest for `document`, `clipboard`, `follow-run`, `key-value`, `workflow-cache` and `opening-press`.
