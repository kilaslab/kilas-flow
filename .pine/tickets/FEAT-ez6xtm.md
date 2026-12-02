---
id: FEAT-ez6xtm
title: 'Node states & actions: disabled nodes look active and can''t be re-enabled; no context menu, notes or pin'
status: done
priority: high
labels:
    - editor
    - canvas
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:48:14Z"
updated: "2026-12-02T16:18:50Z"
---

# Description

The runner passes items through a disabled node, but the canvas draws it as active and offers no way to toggle it, so the user sees a node that "does nothing".

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-editor; finding ids: UXE-4). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** `D` deactivates a node, which is then greyed out and struck through. `P` pins data. Right-click opens a context menu (open, execute step, rename, deactivate, pin, copy, duplicate, tidy up, delete). Settings has Notes and "Display note in flow".

# Steps to Reproduce

1. POST SD/n8n-disabled.json to /api/v1/workflows/import (it has `"disabled": true` on "Disabled Set" plus a note). This created wf_01a0cbed-d122-75eb-8aa3-d4075c3db9bf. 2. Open it. 3. Select "Disabled Set": press D, right-click it, and open its Settings tab. 4. `kilasflow run <id> --wait`.

# Expected

Disabled nodes are visibly dimmed, with a toggle (D, node toolbar, context menu). Pinning and notes are available too.

# Actual

The document has `disabled: true` and the runner honours it (the Set passes `{}` through unchanged), but the tile is drawn at full opacity with no marker. Settings shows only Continue on Fail / Retry / Timeout / Always Output Data, so nothing can re-enable the node without editing JSON. D, P and right-click do nothing, and there is no context menu on nodes or the pane. The node's note was dropped. A user sees a Set node that "does nothing".

# Acceptance Criteria
- [x] Disabled nodes are visibly dimmed or struck through
- [x] Disable/enable is available with D, from the node toolbar and from the context menu
- [x] A right-click context menu offers open, rename, duplicate, disable, pin, copy and delete
- [x] Node notes can be edited and shown on the canvas (with notes round-trip, see the round-trip ticket)

# Implementation Plan

Render `node.disabled` (opacity plus strike-through), add a toggle in the node toolbar and the Settings tab and bind `D`, and add a node/pane context menu that reuses the existing actions.

# Notes

Related tickets: FEAT-56nep4, FEAT-jvembs

Related (from the audit): FEAT-jvembs and FEAT-56nep4 (both done, with these items unchecked or listed as "Not done"). Pin data: UXD-3.

# Related Files

SD/78-imported-disabled-node.png, SD/disabled.js, SD/ctxmenu.js (`{"nodeContextMenu":[],"paneContextMenu":[]}`). web/src/lib/components/workflow-editor/canvas-node.svelte has no `disabled` handling. shortcuts.ts has no d/p.

# Attachments

## Progress

2026-11-27, on the integration tip af29d911. The ticket text predates part of this: D, P, `toggleNodesDisabled`, the pinned marker and an `opacity-45 grayscale` dim on disabled tiles were already on the branch, so only the missing parts were built.

Done (all verified in a real browser through `e2e/tests/node-states.spec.ts`, 7 tests, and by `pnpm check` + `pnpm vitest run`):

1. Disabled look: the name is now struck through (`line-through`), the tile has a tooltip and the name a screen-reader "(disabled)" cue, on top of the existing dim.
2. Disable/enable: D (already bound), a new button in the node toolbar (Power / PowerOff, label flips between Disable and Enable), the context menu, and a Disabled checkbox in the Settings tab (a "Node state" group, hidden for sticky notes and read-only canvases). The flag is dropped, not written `false`, when enabling.
3. Context menu (`node-context-menu.svelte`, rules in `node-menu.ts`): right click, or Shift+F10 / the context-menu key on a focused node. `role="menu"` with `menuitem` rows: Open, Rename, Duplicate, Disable or Enable, Copy, Delete, each running the editor's existing action. A node inside the selection acts on the whole selection; one outside it is selected first. Read-only canvases get only Open and Copy. Arrow keys wrap, Home/End jump, Escape and Tab close it and return focus to the node, an outside press closes it without taking focus, and it keeps the canvas shortcuts off while open.
4. Notes: the document already carries them. The n8n importer/exporter keeps `notes` and `notesInFlow` in the node's `settings` (`withNotes`/`applyNotes` in `internal/interop/n8n/n8n.go`, covered by n8n_test.go), and the canonical `Node` has no field of its own for them. The editor reads and writes those same two keys (`node-state.ts`): Notes textarea and "Display note in flow" checkbox in Settings, and the note is drawn under the node on the canvas (plain text, clamped to three lines) when the flag is on and the note is not blank. Clearing the note and unsetting the flag removes the keys, and `settings` itself when it empties. Nothing changed on the Go side or in the API models.

Not done:

- Pin in the context menu (criterion 3 lists it). Left out on purpose: `P` already toggles a pin, but it pins an empty output, and a menu item that silently makes a run replay nothing for the node belongs with FEAT-70j6dn's pin UI (view, edit, unpin). That is why criterion 3 stays unticked; the rest of it is done.
- A pane context menu (the ticket's plan mentions one; no criterion needs it).
- The replay canvas (`execution-canvas-node.svelte`) does not draw the disabled look.

Not exercised by any test: the menu's behaviour on a touch screen and on a narrow layout, where selecting the node also opens the inspector as a modal.

Also learned: a `line-clamp` element with its own padding shows the top of the line it cut, so the note's padding is on a box around the clamped text.

2026-12-02, on main 4657adcb. Criterion 3 is now complete.

- Pin: the menu has "Pin data" / "Unpin data" between Disable and Copy, with the P hint. It runs the editor's existing `toggleSelectionPinned` (the P key's action), so nothing about pinned data was built here. It follows P's rule: it unpins only when every step in the selection is already pinned, is left out for sticky notes, and is hidden on a read-only canvas. This reverses the earlier note's choice to leave Pin out. The limit named there still holds and belongs to FEAT-70j6dn: pinning a node that has no pinned data pins an empty output (an existing pin, for example an imported one, is kept as it is), and there is still no UI to view or edit pinned items.
- The menu now closes when a pan or zoom of the canvas starts (`onmovestart` on the flow), so it cannot be left floating away from its node. It is placed in the canvas region and clamped to it, as before.

Verified: `pnpm check` (0 errors), `pnpm test` in web/ (92 files, 1320 tests), and `pnpm exec playwright test tests/node-states.spec.ts` in e2e/ (7 passed; the menu tests were extended for Pin, Unpin and close-on-pan). The item rules are in `node-menu.test.ts`, the markup in `node-context-menu.test.ts`.

Still not done, and not asked for by a criterion: a pane context menu, the disabled look on the replay canvas, and tests for touch screens and the narrow layout. Closing on pinch-zoom was not exercised by a test, only wheel panning.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (11):
  - `5e4dc3ca` — merge: node context menu gains Pin and closes on canvas move (FEAT-ez6xtm)
  - `5c86de9f` — FEAT-ez6xtm: Pin data in the node context menu, and the menu closes on pan or zoom
  - `f861f3ba` — close the delivered tickets with their work evidence
  - `e783de22` — merge: editor node states, context menu and notes (FEAT-ez6xtm)
  - `c37718cb` — FEAT-ez6xtm: record what the node states work covers and what it leaves
  - `565d5023` — FEAT-ez6xtm: keep a clamped node note clean, and cover node states in the browser
  - `bb2f9e28` — FEAT-ez6xtm: toggle disabled from the toolbar, a node context menu, and notes in Settings
  - `962c2e7b` — FEAT-ez6xtm: pure rules for the node context menu
  - `2ec8eb65` — FEAT-ez6xtm: node state reducers for the disabled flag and the node note
  - `5fc21a3c` — FEAT-ez6xtm: dim and strike through disabled nodes
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .env.example                      |    8 +-
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  108 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |    4 +
 .pine/MEMORY.md                   |    2 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    3 +
 .pine/memory/licensing.md         |   15 +-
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
 .pine/tickets/BUG-9296bf.md       |  532 +++++++++++++++++
 .pine/tickets/BUG-9dw5me.md       |   66 +++
 ...
 1691 files changed, 281413 insertions(+), 8158 deletions(-)
```
