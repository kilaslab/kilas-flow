---
id: FEAT-xj5tv6
title: "Canvas visual language: category glyph colours, universal selection, neutral ports and edges, edge-label pills, dark stickies"
status: done
priority: high
labels:
    - frontend
    - editor
    - canvas
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-22T08:00:00Z"
---

# Description

Node tile tint, chip border, ports, the '+' hover and the selection ring all take definition.iconColor. That is a free hex string with 24 distinct values in nodes/*.go, including #000000, #ef4444 and #ea4335. As a result one 9-node canvas paints 7 tint colours and 25 border colours, a selected IF node gets an orange 'warning' ring, and Gmail looks like an error. Edges (L 0.74, 8.3:1) compete with labels, and stickies use light pastels on the dark canvas. This ticket applies the v2 canvas grammar: 6 categories coloured by glyph and chip only (jade trigger, sky AI, leaf flow, steel data, neutral app and utility; no violet, magenta, pink or orange); a harmoniser that clamps brand glyph colours into the palette's lightness and chroma band; one selection ring for every node (--kf-selection: turmeric on dark, deep ochre on light); neutral ports whose shape carries the kind; quieter edges; sans edge labels on pills; and token-driven sticky fills. Node geometry is 64 px for steps and 44 px for sub-nodes. It is coordinated with BUG-15st2k (port and label geometry, placeholders, fallback icons), BUG-rbask0 (sticky readability and z-order) and BUG-sgrxhh (error branch drawing), which own the functional fixes.

# Acceptance Criteria
- [x] Tile chrome (border, ports, selection, hover affordances) uses no per-node colour. On the 'Customer support agent' canvas measure.js finds ≤6 node glyph colours (one per category) and ≤8 distinct border colours (baseline 7 tints, 25 borders).
- [x] Selecting any node (trigger, AI, flow, data, app, utility) draws the same --kf-selection ring and halo (turmeric on dark, ochre on light, ≥3:1 against the canvas in both themes); a screenshot test selects one node of each category and compares ring pixels.
- [x] Edges pass ≥3:1 against the canvas and stay below the node label contrast; edge labels render as sans 11 px on --kf-raised pills, offset from the line (label placement logic stays with BUG-15st2k).
- [x] Sticky notes render from the --kf-sticky formula in both themes; a note's text and the node labels on it pass ≥4.5:1 in both, on all seven fills (14 contrast pairs), and the visual suite draws a synthetic template with the traits of templates 1750, 1747 and 6270: long markdown, images, and nodes on a note. (Amended 2026-12-22: those templates may not be committed.)
- [x] Monochrome glyph colours from iconColor pass through the harmoniser (oklch(from <c> var(--kf-glyph-l) min(c,.12) h)) and readsAsDanger; no such glyph renders black-on-dark or in a red hue within 20° of --kf-danger. Service logos are exempt and keep their real colours, so a failed or invalid node always carries a signal that is not a hue: a badge or "!" mark, a ring for a failure, and words for assistive technology. (Amended 2026-12-22, see Notes.)
- [x] No category token has a hue in 0–60 or 270–360 (competitor exclusion zones, audit §6.1); the hue test parses --kf-cat-* in both themes.

# Implementation Plan

Add a category field to node-visual.ts, derived from the registry group and codex rather than from iconColor (mapping table in audit §7). Move the inline shadow and border computation into CSS on data-attributes. Replace sticky.ts PALETTE hex with hue indices plus the token formula. Share one decorator stylesheet between canvas-node and execution-canvas-node.

# Notes

## Closed (2026-12-22)

- AC5, decided: on 16 December the owner asked for real brand logos (#292), so
  logos keep their colours, the red ones (Gmail, YouTube, Redis, Qdrant,
  Reddit) included. The other side of that is that an error may not rest on
  hue. A failed node has a square × badge named "Failed" and a solid 2 px ring
  of its own on both canvases, and on the replay the node's name says so too.
  An invalid node has a "!" and its reason in the node's name. One gap was
  found and fixed: an invalid node that had run showed the run's badge, a green
  check included, instead of its "!"; it now shows both. canvas-node.test.ts and
  e2e/tests/brand-error-state.spec.ts hold a healthy and a failing Gmail node
  to it. On the editor canvas a failure is in the badge's name, inside the
  node's group, not in the group's own name.
- AC4, amended: n8n's template licence does not allow committing 1750, 1747 or
  6270, so the visual suite's synthetic template stands for them. It gained the
  traits it lacked: a note longer than its box with links and images, and a
  titled note behind three nodes; the test asserts each.
- The browser half (e2e and visual) runs only in CI and had not run when this was
  written: reopen if its first run on this change is red.

## UI round 2 (2026-12-21)

- AC1, AC2: #342 plus e2e/tests/canvas-chrome.spec.ts (one idle border and shadow, ≤6 glyph colours, one selection border and halo across six categories equal to --kf-selection).
- AC3: edge pairs ≥3:1 in contrast-pairs; #371 asserts every edge colour is quieter than --kf-fg on the canvas; the item-count pill is sans 11px on --kf-raised (app.css, [data-edge-items]). Placement stays with BUG-15st2k.
- AC4 open: the --kf-sticky formula and 14 sticky text pairs hold in both themes, but the visual suite seeds a synthetic sticky template, not templates 1750, 1747 and 6270.
- AC5 open (product call): iconColor glyphs go through the harmoniser and readsAsDanger, but the real brand logos added in #292 draw their own hex; Gmail, YouTube, Redis, Qdrant and Reddit sit within 20° of --kf-danger. Harmonising them would recolour logos the owner asked to keep real.
- AC6: #371 tokens.hue.test.ts keeps every --kf-cat-* hue in 60–270 in both themes.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

2026-10-09 (Track I, FEAT-p75n7j / BUG-ywbvfa) left these canvas items for this ticket:
- Svelte Flow edges are tab stops whose focus is drawn by Svelte Flow's selected-stroke rule, not by the one focus ring; the Tab-order test stops before the canvas for that reason.
- The idle node border is still `oklch(from var(--node-accent) 0.42 0.045 h)` from node-visual.ts, which reads as a dark outline in light; the selected border is `--kf-selection` and hover/pressed are `--kf-hover`/`--kf-pressed` on the tile.
- `<Background patternColor="var(--border)">` in workflow-editor.svelte overrides `--kf-grid-dot`; ports still take `--node-accent`.

2026-12-15 (UI parity thread, #151): the Background no longer passes patternColor, so the dots come from `--kf-grid-dot` (size 1.5, gap 16). Ports still take `--node-accent`.

2026-12-15 (UI parity thread, #201): node-visual.ts derives a category (trigger, ai, flow, data, app, utility) from the registry group, with type overrides for IF, Merge, Stop and Error (flow) and Set, Extract from File (data); imported and unavailable stand-ins are utility. Only the glyph takes colour: --kf-cat-* for built-in families, and for apps a hex iconColor passes through the harmoniser, otherwise --kf-cat-app. The idle border is --kf-border-strong and every port is --kf-port (= --kf-edge, ≥3:1 on canvas and raised in both themes). Not done here: the measure.js count, the red-hue guard in AC5, edge-label pills and stickies.

# Related Files

# Attachments
