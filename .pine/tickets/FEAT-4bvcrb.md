---
id: FEAT-4bvcrb
title: Run-state visual language shared by the editor canvas and execution replay (running, success, warning, error, waiting, disabled, pinned)
status: done
priority: high
labels:
    - frontend
    - editor
    - canvas
    - execution
    - visual-revamp
parent: EPIC-3en6xr
created: "2026-09-23T03:05:16Z"
updated: "2026-12-02T16:58:30Z"
---

# Description

Execution replay marks success by turning the node's border, ports and badge brand-teal, which is the same colour as the brand, and the editor has no run states at all. Disabled nodes look active (FEAT-ez6xtm) and pinned data has no visual. This ticket defines the visuals only, as one component both canvases use. The data flow and SSE subscription stay with FEAT-ktasef, the toggles with FEAT-ez6xtm, and pinning with FEAT-70j6dn. Each state is carried by shape plus colour, per audit §6: running is an info ring with a marching edge; success a check badge; warning a tangerine (h 60) triangle badge; error a danger border plus × badge; waiting a dashed info ring with a clock; disabled 45% opacity, dashed and struck through; pinned a pin badge in --kf-accent-text (turmeric on dark, ochre on light).

# Acceptance Criteria
- [x] A single <RunStateDecoration state=…> (or CSS on data-run-status) is used by both canvas-node.svelte and execution-canvas-node.svelte; replay no longer recolours ports or edges with the brand accent.
- [x] With a greyscale filter applied (test harness), each of the 7 states is still distinguishable in a snapshot of a fixture canvas showing one node per state.
- [x] Badges are ≥14 px with ≥3:1 badge-to-canvas contrast, and any text in them (item counts) is ≥11 px at ≥4.5:1.
- [x] Run animations use only the motion tokens (--kf-march for running, --kf-dur-emphasis for the settle) and fall back to static rings and dashed edges under prefers-reduced-motion.
- [x] The succeeded replay screenshot (execution 'a HTTP 500 chain') shows the success, error and not-reached nodes in three distinct treatments, none of them in the turmeric accent hue (h 90–100).

# Implementation Plan

Ship the decorations with a story/fixture page first so FEAT-ktasef can wire live state into them. Item-count edge labels reuse the VR-06 pill.

# Notes

Source: the 2026-09-23 frontend visual audit. The owner chose direction A, "Kunyit", after rejecting "Nila" for resembling qonflo.ai. The full audit and draft tokens are attached to the parent epic.

**2026-12-02: implemented.** One decoration draws the language on both canvases: `run-state-decoration.svelte` (the badges) plus the `data-run-state` rules in `app.css` (border, ring, wire), read by `canvas-node.svelte` and `execution-canvas-node.svelte` from one run overlay (`run-overlay.svelte.ts`). The replay also draws its wires with the editor's `canvas-edge.svelte` now.

How each state is drawn, so none travels on hue alone:

- running: solid info ring standing 3 px off the tile, a spinner disc, and a marching dash on the wires leaving the node (`--kf-march`).
- success: success border and a check pill carrying the item count.
- warning: tangerine border and a filled triangle badge (cancelled, or succeeded with a tolerated failure or no output).
- error: thick danger outline flush with the tile and a square × badge.
- waiting: dashed info ring and dashed border, a clock disc, and "Resumes at …" under the name for a timer wait.
- disabled: 45% opacity, dashed border, name struck through (now on the replay too).
- pinned: a pin disc in `--kf-accent-text`, in the opposite (top-left) corner.
- not reached (replay only): the tile at 60% opacity with no badge.

Decisions and things worth knowing:

- No token was added: `--kf-march`, `--kf-dur-emphasis` and the `--kf-run-*` set already existed. The rules use local custom properties (`--run-border`, `--run-ring-reach`, `--run-badge`), named without the `--kf-` prefix because the token lint only allows tokens on `:root` and the theme blocks.
- Badge fills are the `--kf-run-*` hues with the glyph and count cut out in `--kf-canvas`. `--kf-warning-fill` was not usable for a badge on the light canvas (about 1.9:1), so the *-fill pairs are not used here. The new pairs are held at 4.5:1 in both themes by `RUN_STATE_PAIRS` in `contrast-pairs.ts`.
- The edge label pill went from 10 px to `--kf-text-2xs` (11 px) to meet the text minimum.
- Run chrome left `nodeChromeBorder`/`nodeChromeShadow` (node-visual.ts): they now only yield to `--run-border` and widen the selection halo past a run ring. `statusAccent` had no caller left and was removed.
- The fixture is `/design/states?section=run-state` (dev and harness builds only): one node per state on the editor node and on the replay node, plus the not-reached node.
- Tests: `e2e/visual/state-matrix.spec.ts` (shape signature per state with hue ignored, badge and text sizes, accessible names, plain and greyscale screenshots, motion tokens and the reduced-motion fallback), `e2e/tests/node-states.spec.ts` (a failed replay: three treatments, no accent hue, ports not repainted), `tokens.contrast.test.ts`, `execution.test.ts`, `node-visual.test.ts`. darwin screenshot baselines stay gitignored; no linux baselines are committed, so CI skips the screenshots and gates on the assertions.

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (3):
  - `81de717c` — merge: run-state visual language and live run status on the editor canvas (FEAT-4bvcrb, FEAT-ktasef)
  - `95ab4275` — FEAT-4bvcrb: one run-state visual language for the editor canvas and the replay
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    3 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    6 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1735 files changed, 292714 insertions(+), 8461 deletions(-)
```
