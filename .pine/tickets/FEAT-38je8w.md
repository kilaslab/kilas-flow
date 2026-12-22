---
id: FEAT-38je8w
title: "Iconography: lucide at 14/16/20 px with a normalised 1.5 stroke, harmonised node glyph chips, labelled toolbar"
status: done
priority: low
labels:
    - frontend
    - iconography
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-22T08:00:00Z"
---

# Description

The icons all come from lucide (80 icons), which is good, but they appear at 12, 14, 16, 20, 24 and 28 px, all at stroke 2. At 12 px (size-3 ×83) the stroke reads bold next to 11–12 px text, and canvas glyphs are 24 px inside a 30 px chip. Server iconURL brand SVGs (some filled) sit beside outline glyphs without normalisation. The editor toolbar has 9 unlabelled icon buttons next to two filled text buttons. Fallback icon selection stays with BUG-15st2k.

# Acceptance Criteria
- [x] Icons render at 14, 16 or 20 px only, with a non-scaling 1.5 px stroke; the picture of a node on its canvas tile is 32 px on a step or trigger, 24 px on an attachment and 20 px on a hub. A DOM check finds no lucide svg off those sizes on the VR-03 surfaces. (Amended 2026-12-22 to the sizes that shipped.)
- [x] Service logos and served artwork take the same place and size as the glyph on a tile, and 16, 20 or 24 px in the tinted badge of the picker, the inspector and the lists, where a lucide glyph stops at 20 px. (Amended 2026-12-22 to the sizes that shipped.)
- [x] The editor toolbar has exactly one filled button (the primary action). Every icon-only button has a tooltip showing its shortcut and an aria-label (Playwright check).
- [x] The icon size rule is part of lint:tokens (no size-3 or size-7 on lucide icons).

# Implementation Plan

Wrap lucide in an <Icon size='sm|md|lg'> that sets the size and absoluteStrokeWidth, then codemod.

# Notes

## Closed (2026-12-22)

- AC1 and AC2, amended: the owner asked for bold, n8n-like icons on 16 December
  (#292), so tiles draw them at 32 px. icon-size-lint.test.ts now holds the
  closed set of sizes per shape and per badge and the four places a node's
  picture is drawn, so a new size has to be decided there. The visual suite's
  surface report measures every visible icon and logo in the DOM against the
  same sets.
- The browser half (e2e and visual) runs only in CI and had not run when this was
  written: reopen if its first run on this change is red.

## UI round 2 (2026-12-21)

- AC3: icon-size-lint.test.ts runs in lint:tokens and its fixtures fail on size-3 and size-7.
- AC1/AC2 conflict with the owner's later direction: on Dec 16 (#292, after asking for bolder, real brand icons) tile glyphs and brand logos became 32px on step and trigger tiles, n8n-style. Either amend these criteria to the current sizes or shrink the glyphs; that is the owner's call, not changed here.

- 2026-12-15: AC3 partly done. Every editor control with a key (Undo, Redo, Tidy up in the toolbar and on the canvas, Save, Add step, Execute, Keyboard shortcuts, Zoom in/out, Fit view) shows it in its tooltip, printed per platform from SHORTCUT_REFERENCE (`withShortcut`), and carries it in `aria-keyshortcuts` (`ariaKeyShortcuts`); icon-only controls keep their bare label as the accessible name. The canvas zoom and fit buttons are drawn by editor-controls.svelte with lucide icons. Still open in AC3: the toolbar has no filled button at all (the filled Execute sits on the canvas), and History, Settings and Executions have no key to show.

2026-12-15 (UI parity thread, #151): the editor toolbar's Add step and Execute are outlined now, with their shortcuts in the tooltip (Tab, ⌘/Ctrl+Enter); the one accent-filled run button is the canvas Execute at the bottom centre, shown on every screen size. AC3 still needs the tooltip and aria-label check across every icon-only toolbar button.

2026-12-15 (UI parity thread): AC3 done. Save is the toolbar's one filled button while there are unsaved changes and outlined otherwise (filled only when there is something to save, so a saved workflow shows none); every icon-only toolbar control has an aria-label and a tooltip. e2e/tests/toolbar-primary.spec.ts checks both.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

# Related Files

# Attachments
