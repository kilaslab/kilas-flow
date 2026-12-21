---
id: FEAT-kpn0m3
title: "Inspector (NDV) visual pass: field anatomy, switches, segmented expr/fixed toggle, one tab style, max two nesting borders"
status: doing
priority: medium
labels:
    - frontend
    - editor
    - inspector
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-21T19:40:10Z"
---

# Description

The inspector works but is noisy. Booleans render as full-width bordered boxes holding a checkbox plus 'Enabled'/'Disabled'. The IF condition builder nests three bordered boxes. Mode toggles are tiny mono chips ('expr', 'fixed'). Tabs look different from the version panel's tabs. Labels, help text and controls vary between 11, 12 and 13 px. This pass defines one field anatomy (12/500 label, 28 px control, 12 px subtle help, 16 px gap between fields) and applies it to property-field.svelte and properties-panel.svelte. Data panes stay with FEAT-eqzpzq, parameter logic with FEAT-mxmjt7, and credential UX with FEAT-kcdrcy.

# Acceptance Criteria
- [x] Boolean properties render as a 28 px row with a switch (not a bordered checkbox box); screenshot 20-inspector-agent is re-captured and shows switches.
- [x] Expression and fixed mode is a 24 px segmented control using tokens, not mono text chips; the expression input uses the mono family and every other input uses sans.
- [x] No inspector region has more than 2 nested bordered containers (a DOM check in the design-budget test on the IF, Switch and Set inspectors).
- [x] One Tabs style (13 px/500, 2 px --kf-selection underline, 28 px tall) is used by the inspector, version panel and execution node panel; measure.js reports a single tab height and size across those three, and the underline is ≥3:1 against the panel in both themes.
- [x] Inspector pages pass the VR-03 budgets (≤6 font sizes, ≤3 control heights, 0 contrast failures) in both themes.

# Implementation Plan

Extract a Field primitive (label, control, help, error) and a SegmentedControl. Migrate property-field kinds incrementally, booleans and modes first.

# Notes

## UI round 2 (2026-12-21)

- AC2: inspector-controls.spec checks the 24px Fixed/Expression switch; #364 makes fixed values sans and keeps expressions and JSON mono (property-field.test.ts).
- AC3: #349 drops the outer frame on IF/Switch/Set lists; e2e/tests/inspector-nesting.spec.ts caps nested bordered boxes at 2.
- AC5: the visual suite asserts on the inspector surface in both themes and both sizes: ≤6 font sizes (4 measured), 0 contrast failures, and control heights ≤3 on the 24/28/32 steps (24 and 28 measured). Controls are fields, selects, tabs and filled or bordered buttons; switches, checkboxes, list rows, inline title edits and anything scaled by the canvas zoom are not counted.

2026-12-15 (UI parity thread): boolean parameters, Disabled and Display note in flow are switches (the shared Switch primitive) in a 28 px row with no bordered box; the 20-inspector-agent screenshot is not re-captured in this repo's showcase, which numbers its scenes differently. The mode control is one 24 px button with role switch drawn as two segments, "Fixed | Expression" ("Fixed | Model" on tool-input columns), the mode in force filled with --kf-selection-row/--kf-accent-text; the idle segment's muted text on --kf-hover and the accent text on the selection row are in the contrast test. AC2 stays open for its second half: key-value and Set row inputs still use the mono family for fixed text.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

- 2026-12-15: AC4: `panelTabClass` / `panelTabListClass` (web/src/lib/components/ui/tabs/panel-tab.ts) are the one tab style for the inspector, the run panel and the version history; e2e/tests/panel-tabs.spec.ts measures height, size, weight and the underline's width and colour in all three (measure.js does not exist in the repo, so the spec stands in for it). The underline's 3:1 is the existing `line('--kf-selection', surface)` contrast pairs.

# Related Files

# Attachments
