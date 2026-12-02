---
id: FEAT-ktasef
title: 'Editor canvas: live per-node run status, item counts, error badges, and actionable run errors'
status: done
priority: high
labels:
    - editor
    - debugging
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:25:27Z"
updated: "2026-12-02T16:58:30Z"
---

# Description

After Execute, the editor shows only a banner. When a run is refused, the chat panel shows a bare "workflow validation failed" with no node or reason. In n8n, the canvas itself is the debugger.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: lead, ux-debug; finding ids: UXD-1, LEAD-2). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## UXD-1: Running from the editor gives no per-node status, item counts or error badge on the canvas, only a banner

*gap · high · editor-canvas*

**n8n:** While the run is in progress each node shows a spinner, then a green check with the item count or a red error triangle. Edges show "N items", and the failing node is outlined in red. Opening any node shows its input and output from that run straight away.

**Steps to reproduce:**

1. Open `[ux-debug] a HTTP 500 chain` in the editor. 2. Click **Execute**. 3. Also try `[ux-debug] e loop with wait` and watch the canvas while it runs.

**Actual:**

The canvas does not change. A strip reads `Run failed: execute node "call-api": node "Call API": request failed with status 500  View execution`, and while a run is going it reads `Run waiting… View execution`. No node is marked, no edge shows a count, and clicking a node opens only the Parameters/Settings panel. The editor polls `GET /executions/{id}` for the overall status and never reads the node runs.

**Expected:**

Live node states and item counts on the editor canvas (the SSE feed `/executions/{id}/events` already carries them), a red badge on the failing node, and the node's run data available from the editor.

**Suggested fix:**

Subscribe the editor to the execution's event stream, as the execution page already does with `applyEvents`, and render status and count overlays with the same canvas-node decorations `execution-canvas-node.svelte` uses.

**Evidence:**

`$SP/agents/ux-debug/a-02-after-execute.png`, `e-01-running-canvas.png`, `a-04-node-click.png`. web/src/routes/(dashboard)/app/workflows/[id]/+page.svelte:430-482 (the run polls status only), web/src/lib/components/workflow-editor/workflow-editor.svelte:1113-1124 (banner and link).

**Related:**

BUG-f9frth (done; its finding "After Execute the editor shows only a banner" still reproduces), FEAT-56nep4 (done)


## LEAD-2: Chat panel shows a bare "workflow validation failed" with no node or reason

*ux · high · debugging / editor-chat*

**n8n:** n8n refuses to run a workflow with issues and lists each node and issue ("Workflow has issues…"), and highlights the nodes on the canvas.

**Steps to reproduce:**

1. Import a workflow where a node not on the executed path, e.g. a Telegram node on an IF branch, lacks its credential. 2. Open Chat on the canvas and send a message.

**Actual:**

The chat bubble says only `workflow validation failed`. The API knows the reason: `workflow validate` returns `node "a8" requires a telegramApi credential` with nodeId and field.

**Expected:**

The chat panel, and the Execute button path, show the blocking diagnostics with node names, and clicking one opens that node.

**Suggested fix:**

Surface the problem+json `errors[]` / diagnostics in the chat panel and the run toast; badge the offending nodes.

**Evidence:**

scratchpad readme/snap3.yml; `kilasflow workflow validate` output


# Acceptance Criteria
- [x] While a run executes, each node shows running, success with item count, or an error badge, and edges show item counts (from the SSE feed already used by the execution page)
- [x] Clicking a node after a run shows its input and output from that run
- [x] A run refused by validation shows each blocking diagnostic, with the node name and the reason, in the banner, the chat panel and the run toast; clicking one opens the node
- [x] The offending nodes are badged on the canvas
- [x] n8n-like run animation, the same on the editor canvas and on the execution replay: a running node shows a spinner or pulsing border; edges carrying data animate while their source node runs (`animated` is hard-coded `false` in `execution-canvas.svelte:64` today); success is a green check with the item count; failure is a red outline with an error triangle; a node that finished with issues (continue-on-fail, partial error output, "no output data") gets a yellow warning state
- [x] Loops: a node inside a loop shows a run counter ("3 runs") that updates live, and edges show cumulative item counts (see BUG-0xv7bg for the run selector)
- [x] Waiting: a node suspended in a Wait shows a distinct waiting state; a timer wait shows "resumes at…" (see BUG-x6gyc1)
- [x] The animation respects `prefers-reduced-motion` (a static state indicator instead of motion)

# Implementation Plan

See each finding's suggested fix above.

# Notes

**2026-09-23: progress on criterion 3.** The canvas chat panel now shows every blocking diagnostic with its node name, and clicking one opens the node (FEAT-edzr73). The banner's issue links now work too: Svelte Flow's stale selection report used to undo the programmatic selection, fixed with `pendingSelection`. The run-status animation criteria are still open.

**2026-12-02: implemented, on the decorations of FEAT-4bvcrb.**

- **Live state.** The editor wraps the host's `onRun` (`trackedRun` in `workflow-editor.svelte`) and collects the events the host already streams through `watchExecutionEvents`, the same `/executions/{id}/events` feed the execution page reads. No second protocol and no backend change: `node.completed` already carries the sequence, the status and the projected output, and `execution.waiting` carries the node, the mode and the deadline. One fold, `runOverlayViews` (event-stream.svelte.ts), turns trace plus feed into a view per node and per connection for both canvases. When the run ends, the fetched trace replaces the feed.
- **Counts.** A node's badge shows the items it put out, summed over its ports and runs; a wire shows the items it carried, summed over the source's runs; a node that ran more than once says "3 runs" under its name.
- **Run data.** Selecting a node after a run shows a "Last run" section under its parameters, with the execution page's own data view (`node-run-data.svelte`, extracted from that page) and its run selector (`run-selector.svelte`). It is in the desktop inspector rail only; the narrow-screen properties dialog does not show it yet. The full three-pane view stays with FEAT-eqzpzq.
- **Refused run.** Execute now answers a refusal with a toast (`run-issues-toast.svelte`, the first use of the existing sonner wrapper) listing each blocking diagnostic by node name and reason; a click opens the node. The list under the toolbar already did this (2026-09-23) and still does; the strip that repeated a bare "workflow validation failed" under it is no longer shown when the list explains the refusal. A chat run keeps its answer in the conversation and gets no toast. Offending nodes carry the existing invalid badge and danger border.
- **Warning state.** A node that succeeded only by continuing past a failure (`onError` continue, or legacy `continueOnFail`, with error items in its output), or that put out no items at all, reads as a warning, with the reason under its name. A cancelled node is a warning too.
- **Waiting.** A suspended node gets the dashed ring and clock; a timer wait (interval, until) says "Resumes at …" under its name, an approval or webhook wait does not.

Things that differ from the wording above, for the owner to overrule if wanted:

- Criterion 5 says failure is "a red outline with an error triangle". FEAT-4bvcrb, which defines the language, gives the triangle to warning and a × to error, so the error badge is a square ×. Following this criterion literally would have made error and warning share a glyph.
- The item count on a node with several outputs is the total across them (a Loop of 5 items in batches reads 10). The per-port numbers are on the wires.
- The canvas keeps the last run's state until the next run or a revision preview, also while the graph is edited, as n8n does.
- The embed host (`lib/embed/embed-editor.svelte`) polls and does not stream, so an embedded canvas shows the finished run's states and counts but not the live ones. Wiring its stream is embed work.
- The run selector counts a loop body's pruned bookkeeping row, as the execution page does ("Run 3 of 4" beside "3 runs").

Performance: tiles and wires read their own key from a reactive map in context (`run-overlay.svelte.ts`); the fold runs once per animation frame and `syncRunViews` writes only the keys whose view changed, so Svelte Flow's node array is never replaced by a run. Checked by `e2e/tests/node-states.spec.ts` ("a run on a 200-node canvas…"), which counts per node the frames in which its DOM was touched during a real run: at most 6 for the busiest node, against roughly 400 events.

Tests: `e2e/tests/node-states.spec.ts` (live run, run data, running and waiting, loop, refusal, 200 nodes), `event-stream.test.ts` (`runOverlayViews`, `syncRunViews`), `execution.test.ts` (run views, labels, captions), and the reduced-motion and motion-token checks in `e2e/visual/state-matrix.spec.ts`.

Related tickets: BUG-f9frth, FEAT-56nep4

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `81de717c` — merge: run-state visual language and live run status on the editor canvas (FEAT-4bvcrb, FEAT-ktasef)
  - `6cfb5663` — FEAT-ktasef: the editor canvas shows a run as it happens, and answers a refused one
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
 1735 files changed, 292780 insertions(+), 8461 deletions(-)
```
