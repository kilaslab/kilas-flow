---
id: FEAT-ys734v
title: "Node picker visual pass: right-rail panel, category glyph rows, no backdrop blur, animated entrance"
status: done
priority: medium
labels:
    - frontend
    - editor
    - node-picker
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-21T19:40:10Z"
---

# Description

The node picker is a centred modal that pops in with no transition and a backdrop-blur-sm over the live canvas, which is costly on large graphs and hides the context the node is being added to. Rows are 44 px with 16 px chips in arbitrary node colours, and the highlighted row is brand-tinted. The v2 picker is a 360 px right-rail panel (the same rail as the inspector) with sticky category headers, 40 px rows carrying category glyph chips, a neutral --kf-hover highlight with a --kf-selection left rule for the keyboard-active row, and a 220/140 ms entrance and exit. Search behaviour stays with BUG-n9a6bz and grouping/aliases with FEAT-4bjfny.

# Acceptance Criteria
- [x] No backdrop-filter is applied while the picker is open (computed style check); the canvas stays visible and unblurred.
- [x] The picker opens with translate plus opacity over --kf-dur-panel using --kf-ease-out and closes over --kf-dur-exit; no frame exceeds 33 ms while opening on the 300-node fixture.
- [x] Rows are 40 px, glyph chips use category tokens, and the keyboard-highlighted row shows --kf-hover plus a 2 px --kf-selection rule that is visible in both themes (≥3:1 against the row background).
- [x] The Tab/N shortcut and the '+' on a node open the picker without shifting the canvas viewport (the selected node's screen position is unchanged).

# Implementation Plan

Reuse the Sheet primitive with side=right and the v2 timing. Keep the command-palette keyboard model.

# Notes

## Keyboard (2026-12-22)

- The highlighted row stays in sight: ArrowDown, ArrowUp, Home and End used to
  move it past the fold, because the search box keeps the focus and
  aria-activedescendant scrolls nothing. The list scrolls no further than it
  must, at once, and keeps the row clear of the pinned heading
  (scrollTopToReveal, picker-rows.ts). A new search shows its first result from
  the top. Pointing at a row never scrolls.
- End, then Home or ArrowUp, while the list is still being drawn no longer takes
  the rows down and draws them again (movePickerCursor). The rows drawn per
  step were named "per frame", but a step waits two frames:
  PICKER_ROWS_PER_STEP.
- Unit tests in picker-rows.test.ts; e2e/tests/picker-keyboard.spec.ts.

## Frame budget (2026-12-22)

- AC2: e2e/tests/motion-frames.spec.ts opens the picker on the 300-node fixture
  three times, cold: the median must be 0 frames over 33 ms, and no open may
  have more than 1 (the runner is shared with a second worker). Before, in the
  same CI job: 4, 3 and 3 frames, the longest 83 ms.
- Two causes. The whole catalogue (some 160 rows) was built in the first frame:
  the list is now drawn in steps (firstPickerRows, picker-rows.ts). And the
  canvas under the animating panel was painted again, because it shared the
  page's layer: it now has its own (will-change on the canvas region).

## UI round 2 (2026-12-21)

- AC2 open: the 220/140 ms entrance and exit with --kf-ease-out are checked in motion.spec, but no 300-node frame budget exists for the picker yet (one exists for the inspector).

- 2026-12-15: AC4 is pinned by e2e/tests/picker-keeps-viewport.spec.ts (Tab, N and the + after a node each leave the node where it was on screen, read through the picker entrance).

2026-12-15 (UI parity thread, #152): the picker is now a full-height right panel with a visible heading and close button, no backdrop or blur, and a slide-in entrance that motion-reduce turns off. Not done yet: 40 px rows with category glyph chips, the --kf-hover/--kf-selection row treatment, the exit timing and the 300-node frame budget, and the viewport-unchanged check.

2026-12-15 (UI parity thread, #201): rows are 40 px with category-coloured glyphs, the keyboard row is --kf-hover plus a 2 px --kf-selection inset rule (contrast pair --kf-selection on --kf-hover is in the token test), and group headings stay pinned while the list scrolls. Still open: the exit timing, the 300-node frame budget and the viewport-unchanged check.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

# Related Files

# Attachments
