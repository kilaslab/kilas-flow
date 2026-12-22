---
id: FEAT-npc3ge
title: "Density and layout rhythm: 24/28/32 controls, 40 px rows, one content width, one page header, editor chrome sizes"
status: done
priority: high
labels:
    - frontend
    - layout
    - density
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-22T06:00:00Z"
---

# Description

KilasFlow is already denser than n8n, but it is irregular. Five lists use five row heights (39, 44, 45, 49 and 50 px), and the editor has up to 17 distinct control heights on one screen (20–40 px). Pages use three content widths (896 px, 1024 px and full), every dashboard page repeats its title in the top bar and the H1, dialog inputs are 32 px while list inputs are 28 px, and the inspector is a fixed 320 px. This pass applies the v2 density spec (audit §9) without loosening the density.

# Acceptance Criteria
- [x] measure.js reports ≤3 distinct interactive control heights per page, all in {24, 28, 32}, with 32 only under pointer: coarse (baseline: up to 17 on the editor).
- [x] All five dashboard lists (workflows, executions, credentials, datastores, API keys) use 40 px single-line or 52 px two-line rows, and dense tables (executions, datastore grid) use 36 px. Verified by a row-height assertion in test:design-budget.
- [x] Every dashboard list page uses one max content width (70rem) and one page-header pattern, with the H1 in the content and the top bar showing only the breadcrumb (no duplicated title text).
- [x] The inspector opens at 360 px, can be resized between 320 and 560 px, and remembers its width; the version panel and node picker use the same right rail width. Chrome collisions stay with BUG-bcahaj.
- [x] The spacing lint (part of lint:tokens) reports 0 arbitrary px spacing classes; all gaps and paddings are on the 4 px grid.

# Implementation Plan

Create ListRow and PageHeader primitives (extending the FEAT-ptyh9w list shell). Set the default button size to 28 and remove the size=sm 12.8 px variant. Coordinate the sidebar auto-collapse and inspector overlap with BUG-bcahaj.

# Notes

## UI round 2 (2026-12-21)

- The status read done with every criterion unticked; checked each against main.
- AC1: design-budget.test.ts holds 24/28 (32 only under a coarse pointer) in source; the visual suite asserts ≤3 control heights on 24/28/32 per surface at runtime (#389).
- AC2: design-budget.test.ts 'the five dashboard lists ride the row tokens' (40/52/36 px in app.css).
- AC3: 'one content width' plus the new 'one page header' test (workflows, executions, credentials, datastores and settings render PageHeader, draw no H1 of their own; the top bar has none).
- AC4 open: rail-width.test.ts covers clamp 320–560, persistence and blocked storage. It found a bug: a first visit opens at 320, because nothing stored reads as 0. The one-line fix made node-states.spec.ts's context-menu test (Delete on node 'off') time out in CI twice, cause not found by the Dec 22 deadline, so the fix was pulled from PR #394; the 360 test is an it.todo.
- AC5: spacing-lint.test.ts.

## Leftovers (2026-12-22)

- AC4 done: a first visit opens at 360 (rail-width.test.ts). The CI timeout was a product bug the narrower canvas exposed, not the test. Right-clicking a node selects it, which opens the inspector and pans the canvas when the node no longer fits with 16 px to spare; any canvas move closes the node menu, so the editor's own pan closed the menu it had just opened. At 1280 px (48 px sidebar, 1232 px canvas) node 'off' sits at 822..890: inside 912 − 16 = 896 with the old 320 rail, outside 872 − 16 = 856 with 360. "Fit View" first did not help because it puts the node back at 822..890. Users who had widened the rail already had the bug. The pan now waits until the menu closes (reveal-gate.ts); node-states.spec.ts covers it. Review: the pan was lost when the menu was left for the inspector, or replaced by a second right click on the same node; both now pay it. The menu was also placed for the canvas's width before the inspector took its column.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

# Related Files

# Attachments

# Progress

Implemented 2026-10-26 (orchestrator-verified): density/layout rhythm per spec — 24/28/32 control sizes, 40px rows, one content width, one page header across the editor surfaces; spacing-lint + design-budget lints enforce the rhythm. Node picker stays a centered modal at the shared rail width (literal right-sheet docking would be an interaction change beyond this ticket). Gates as FEAT-r8ph93. FEAT-a3dwj2 (light toggle) and FEAT-pqnxx4 (type scale) remain owners of their areas.
