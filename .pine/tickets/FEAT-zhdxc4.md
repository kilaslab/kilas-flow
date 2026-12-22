---
id: FEAT-zhdxc4
title: "Motion system and smoothness: tokens, panel choreography, animated viewport actions, skeletons, a real reduced-motion path"
status: done
priority: high
labels:
    - frontend
    - motion
    - performance
    - accessibility
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-21T22:30:42Z"
---

# Description

Performance is fine (p95 17 ms per frame at 265 nodes, CLS ≤ 0.0007), but motion is either absent or ad hoc. The inspector appears in one frame (the pane jumps 1232→912 px). The picker pops in. Fit view and the zoom buttons jump. Ctrl+wheel zooms ×4 per notch. The editor loads behind a text line. Timing comes from four sources (Tailwind 150 ms, ports 120 ms ease, dialogs 100 ms, sheet 200 ms ease-in-out). prefers-reduced-motion is a global 0.01ms !important kill that also removes useful colour feedback. This ticket implements the motion spec in audit §8. The functional run animations stay with FEAT-ktasef and consume these tokens.

# Acceptance Criteria
- [x] Every transition and animation in web/src uses --kf-dur-* and --kf-ease-* tokens: lint:tokens reports 0 raw duration-N classes or ms literals outside app.css (baseline: 63 default transitions, 6 duration-100, 1 duration-200, 120 ms ports, 200 ms sheet).
- [x] The inspector opens and closes with a translate plus opacity over 220/140 ms. The canvas pane resizes once, and the viewport pans so the selected node stays visible. A Playwright trace on the 300-node fixture shows ≤2 frames over 33 ms during open.
- [x] Fit view, zoom-to-node, the zoom buttons and the +/−/0/1 keys animate the viewport over --kf-dur-canvas, and Ctrl+wheel zoom is clamped to ≤×1.25 per 100 px wheel delta (baseline ×4).
- [x] The editor, execution detail and inspector loading states render token-driven skeletons instead of 'Loading…' text, and CLS from skeleton to content is ≤0.01.
- [x] Under prefers-reduced-motion: no transform or keyframe animation runs (checked with getAnimations()), colour and opacity feedback stays at ≤120 ms, and running edges and rings render static.

# Implementation Plan

Tokens first, then a small motion util (enter/exit classes on data-state) shared by Sheet, Dialog, Popover, the picker and the inspector. Use Svelte Flow's fitView({duration}) and zoomIn({duration}). Replace the reduced-motion block in app.css with token overrides.

# Notes

## Frame budgets and the last browser checks (2026-12-22)

- The meter was wrong first. Playwright's trace (`retain-on-failure`) walks the
  whole page for a snapshot on every action, on the page's main thread: a CPU
  profile of the picker opening put 126 ms there and 28 ms in the editor. The
  frame tests now live in e2e/tests/motion-frames.spec.ts with trace, video and
  screenshot off. They measure three cold opens and count a frame of over 34 ms
  (was 33.4): a frame that missed one 60 Hz refresh lasts 33.3 ms plus or minus
  0.1 of jitter, so 33.4 counted it by chance; the next length is 50 ms.
- AC2: the inspector's column, the canvas's resize and the reveal land in the
  first frame and the fields in the next (afterNextPaint, motion.ts). The test
  holds the median at 1 long frame and every open at 2 (was one open at 6).
  Delaying the reveal a frame as well was tried and is worse, 83 to 133 ms: the
  narrower canvas has dropped the tiles at its right edge by then and mounts
  them again. What remains in the one long frame is the click itself: about
  30 ms of script (selection, tiles leaving the view) plus style and paint.
- AC3: one test walks fit view (button and 1), the zoom buttons, + - and 0,
  each with its trail and its time; another the pan to a node. Ctrl + wheel's
  ×1.25 per 100 px was already held.
- AC4: a webhook's address is the inspector's one loading state. Its skeleton
  was one line per row where the address and its note take two at 360 px, 30 px
  short in all; it now holds as much text. CLS 0.0000,
  the card's height equal before and after, at 360 and 560 px.
- AC5: a live run is read with getAnimations() under reduced motion (no
  keyframes, nothing moving, the dash and badge still drawn, hover feedback at
  120 ms or less), with a positive control that the ring spins and the wire
  marches when motion is allowed.

## UI round 2 (2026-12-21)

- AC1: motion-lint.test.ts.
- AC2 open: the 300-node inspector test allows 6 long frames (LONG_FRAME_BOUND in motion.spec.ts), not ≤2; needs the #330 perf work first.
- AC3 open (S): fit view and the +/−/0/1 keys are animated in code; only the zoom buttons and Ctrl+wheel have a trail test.
- AC4 open (S): CLS ≤0.01 is tested for the editor and execution detail skeletons; the inspector's loading state has an SSR test only.
- AC5 open (S): running edges and rings are checked in CSS only, not with getAnimations() on a live run.

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

# Related Files

# Attachments
