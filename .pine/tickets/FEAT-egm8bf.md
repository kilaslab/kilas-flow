---
id: FEAT-egm8bf
title: "Visual regression harness (Playwright screenshots, both themes, two viewports) and a token lint with value budgets"
status: done
priority: high
labels:
    - frontend
    - testing
    - ci
    - design-system
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:15Z"
updated: "2026-12-21T19:40:10Z"
---

# Description

Nothing currently stops a hard-coded colour, an arbitrary text size or a new radius from landing. The audit found 15 hex literals, 10 oklch/color-mix literals in TS/Svelte, 18 raw palette classes, 142 arbitrary text sizes and at least 6 arbitrary radii. A revamp of this size also needs before/after evidence. This ticket lands first, so the baseline is captured before VR-01 swaps the tokens.

# Acceptance Criteria
- [x] `pnpm test:visual` captures these 12 surfaces × 2 themes × 2 viewports (1440×900, 1280×800) against a seeded fixture workspace: workflows list, editor with a 9-node agent workflow, editor with an imported sticky-heavy template, inspector open, node picker, version panel, chat panel, executions list, failed execution replay, credentials with dialog open, datastore detail, settings. It fails on a pixel diff above threshold and uploads diffs as CI artefacts.
- [x] `pnpm lint:tokens` fails on hex, rgb(), hsl() or oklch() literals outside app.css, on raw Tailwind palette classes, on arbitrary text-[…], rounded-[…] and duration-[…] classes, and on duration-N values outside the motion token set. It starts in report mode with the audited baseline counts and is flipped to blocking once VR-01/02/04 land.
- [x] `pnpm test:design-budget` runs measure.js (from the audit) on the same surfaces and asserts per page: ≤6 font sizes, ≤3 font weights, ≤4 radii, ≤3 control heights among {24, 28, 32}, 0 text contrast failures, and ≤12 distinct background colours on editor pages.
- [x] The harness disables animations and waits for fonts and network idle, so reruns on an unchanged build produce 0 diffs (flake check: 3 consecutive runs).

# Implementation Plan

Reuse the existing browser e2e harness (FEAT-cx3hq1). Seed a deterministic workspace via the API (no reliance on other agents' data). Store baselines per theme and viewport.

# Notes

## UI round 2 (2026-12-21)

- AC1: #374 adds e2e/visual/surfaces.spec.ts (12 surfaces × dark/light × 1440/1280, seeded worker workspace, fixed clock and timestamps) and commits 75 baselines; CI's make test-visual compares them on every PR. Re-record with the Visual baselines workflow (#340) and scripts/pull-visual-baselines.sh.
- AC2: #341 colour-literal lint; text-[…] budget 0 (#348); rounded-[…] budget 3 (#371), all three geometry (trigger half-pill ×2, scroll-area inherit); palette and duration rules in palette-lint and motion-lint, all run by pnpm lint:tokens.
- AC3: the budget runs inside `pnpm test:visual` on the same 12 surfaces (the measure.js logic lives in surfaces.spec.ts measureDesign, logged as DESIGN-BUDGET; `pnpm test:design-budget` stays the row-height unit test). Every surface × theme × size asserts 0 contrast failures, ≤6 sizes (none under 11px), ≤3 weights, ≤4 box radii (#390: 4/6/10), ≤3 control heights on 24/28/32 (#389), and editor pages ≤12 backgrounds (10–11 measured; a sticky note's fill is content and not counted). All 48 pass.
- AC4: the baselines workflow's flake check ran the suite 3× with 0 diffs (225/225).

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

2026-10-09 (Track I, BUG-ywbvfa) landed the first slice of VR-03: `e2e/playwright.visual.config.ts` (projects `dark-1440`, `light-1440`), `e2e/visual/fixtures.ts` (theme forced before hydration, fonts checked, motion frozen), `e2e/visual/force-state.ts` (DevTools-protocol pseudo states from `data-force`), the `/design/states` harness route (dev and `KILASFLOW_DESIGN_HARNESS=1` builds only; release bundles drop it), `make test-visual` and a CI step. This ticket adds the `*-1280` projects and the 12 product surfaces. linux baselines: commit them from the first CI run's `visual-regression` artefact; the CI step is `continue-on-error` until `e2e/visual/__screenshots__/linux/` exists.

# Related Files

# Attachments
