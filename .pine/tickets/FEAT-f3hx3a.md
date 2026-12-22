---
id: FEAT-f3hx3a
title: "Dashboard lists and tables: one row and actions pattern, styled selects and file inputs, tabular numbers, consistent empty and loading states"
status: done
priority: medium
labels:
    - frontend
    - dashboard
    - tables
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-22T08:00:00Z"
---

# Description

Four row-action patterns do the same job. Credentials have an 'Edit' button plus an always-red trash icon, datastores have grey pencil and trash icons, workflows repeat an 'Activate' outline button on all 239 rows plus '⋯', and settings uses a red 'Revoke' text button. Filters use native <select> (in 8 files) and native file inputs with OS chrome in dark mode. The list skeleton exists but is nearly invisible (about 1.1:1). This ticket unifies them on the VR-05 ListRow and Table primitives. Feature work stays with FEAT-zn5rqy (executions actions), BUG-605n21 (data table content) and FEAT-0895qc.

# Acceptance Criteria
- [x] Every dashboard list uses one actions pattern: a primary inline action (optional) plus an overflow menu, with icon buttons at 24 px that have tooltips; destructive actions are neutral until hover or focus and turn --kf-danger only inside the menu or confirm. A visual diff covers the 5 lists.
- [x] 0 native <select> and 0 unstyled native file inputs remain in dashboard routes (baseline: native selects in 8 files, file inputs in 2), and all replacements are keyboard-operable (Playwright keyboard test on each filter).
- [x] The workflow active state is a switch or badge in the row, not a repeated 'Activate' button; measure.js counts ≤1 filled or outline button per row.
- [x] Skeleton rows use --kf-skeleton at ≥1.3:1 against the list background, and every empty state uses the shared EmptyState (icon, one line, primary action).
- [x] Numeric columns (duration, rows, columns, revisions) use tabular-nums and right alignment.

# Implementation Plan

Build on FEAT-ptyh9w's list shell. Replace native selects with the existing bits-ui Select. Style the file input via a Dropzone button.

# Notes

## UI round 2 (2026-12-21)

- AC2: option-select.test.ts finds no native <select>; dashboard-styled-controls.spec.ts covers the styled controls by keyboard.
- AC4: light --kf-skeleton moved to L 0.89 (was 1.18:1 on --kf-bg); a page contrast pair now holds ≥1.3:1 in both themes. Every empty list goes through ListStates → EmptyState (#350).
- AC1 open (M): credentials keep an always-red trash icon, data tables a 28px trash button, settings a red Revoke text button; they should move into the overflow menu pattern.
- AC3 open: the Switch is in the row (activation-switch.spec.ts) but '≤1 filled or outline button per row' is not measured.
- AC5 open: the code uses tabular-nums on duration, rows, columns and revisions; right alignment is not tested for duration and revisions.

## Native confirms (2026-12-22)

- Deleting a schedule and the bulk delete of workflows were the last two to use
  the browser's confirm(); both ask in the app's dialog now and place focus with
  RowFocus. The bulk delete goes on past a failure (deleteEach, shared with the
  executions list). bulk-delete.test.ts keeps confirm(), alert() and prompt() out
  of the sources; row-actions.spec.ts covers both dialogs by keyboard.

## Leftovers (2026-12-22)

- AC1, AC3 built, not ticked until CI has run them: the five lists act through one component (row-actions.svelte), an optional inline icon button plus the "⋯" menu, both borderless 24 px with a tooltip that names the row. Credentials keep Edit inline and data tables keep Rename; Delete and Revoke moved into the menu, where they are neutral until focused. Running executions keep Stop inline. row-actions.test.ts holds ≤1 filled or outline button per row in source; row-actions.spec.ts measures it on the rendered lists and deletes a credential and a data table and revokes a key by keyboard. AC1's visual diff needs new baselines: credentials-list and datastores-list are new surfaces, and settings now seeds an API key.
- AC5 done: right alignment and tabular figures are asserted for revisions, duration (with its header) and columns. The data tables list has no row count: the API does not return one.
- Review: schedules, variables and endpoint keys use the same component. Focus used to fall to <body> after a confirmed delete or revoke, because the row's button was gone; it now goes to the next row's menu button, the previous one's, or the section heading (row-focus.svelte.ts, on all eight lists). row-actions.spec.ts and endpoint-keys.spec.ts assert it; not yet run in CI.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

# Related Files

# Attachments

2026-12-22: AC1 and AC3 ticked: the Playwright suite passed on 88c58bf9 (row-actions.spec.ts counts the buttons on every list) and the visual suite now holds all five lists in both themes, credentials and data tables included.
