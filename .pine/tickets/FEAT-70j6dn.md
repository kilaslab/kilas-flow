---
id: FEAT-70j6dn
title: Execute step, partial execution, and pinned data (imported pinData is dropped today)
status: done
priority: high
labels:
    - editor
    - debugging
    - pinned-data
parent: EPIC-8rbys7
created: "2026-09-23T01:25:27Z"
updated: "2026-12-02T18:01:34Z"
---

# Description

Pinned data and Execute step are how n8n users build and debug without re-hitting real services. Imported `pinData` is dropped, the run API has no destination node, and Execute is disabled until the draft is saved.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-debug; finding ids: UXD-3). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** "Execute step" on a node runs it and the nodes before it, reusing earlier nodes' last run data, or pinned data where it exists. Pinned output (P key, or the pin icon; editable) persists with the workflow and is used on later manual runs instead of calling the real service. The unsaved canvas can be executed.

# Steps to Reproduce

1. Import `wf/a.json` with `pinData: {"Call API":[{"json":{"ok":true,"pinned":"yes"}}]}` (workflow `[ux-debug] p pinned import`). 2. Run it. 3. Look for a pin or Execute step control on the canvas node toolbar or in the node panel. 4. Check `POST /api/v1/workflows/{id}/run`.

# Expected

Pin, edit and unpin output per node, stored in the document and honoured by manual runs. Execute step and "execute previous nodes" backed by a partial-run API that reuses the last run's outputs. Execute works on the unsaved draft.

# Actual

The import report says `{"severity":"dropped","field":"pinData","reason":"pinned test data is an n8n editor feature with no KilasFlow equivalent; it was not carried, so the nodes that had it pinned will run for real"}`, and the run calls the real endpoint and fails with a 500. The node toolbar has only rename and delete, and there are no P or D shortcuts (shortcuts.ts). The run body accepts only `input`, `triggerNodeId` and `workflowVersionId`, so there is no destination node, no start node and no pin data. The Execute button is `disabled={dirty || running || previewing}`, so every tweak must be saved as a new revision before it can be tested.

# Acceptance Criteria
- [x] `pinData` is part of the canonical document, the importer carries it, and the exporter writes it back
- [x] Manual runs substitute pinned outputs; the node toolbar has pin/unpin/edit (P shortcut)
- [x] The run API accepts `destinationNodeId` and reuses the last run's data for Execute step and "execute previous nodes"
- [x] Execute works on the unsaved draft (runs the in-memory document without creating a revision)

# Implementation Plan

Add `pinData` to the canonical document and the importer, and have the runner substitute pinned outputs in manual mode. Add `destinationNodeId`/`startNodeId` plus `runData` reuse to the run API, and put Execute step and pin buttons on the node toolbar.

# Notes

Related tickets: FEAT-56nep4, FEAT-nbqye0

Related (from the audit): FEAT-56nep4 (done, item unchecked), FEAT-nbqye0

# Related Files

`$SP/agents/ux-debug/cli/run_p.json`, `a-04-node-click.png` (toolbar). OpenAPI RunWorkflowInputBody (`$SP/agents/ux-debug/openapi.json`). web/src/lib/workflow-editor/shortcuts.ts:84-110. workflow-editor.svelte:1036 and :1262.

# Attachments

## Note from the 2026-12-02 UI review (tactile-design, ux-heuristics)

"Pin data" (P key and the node context menu) pins an empty output on a node that has not produced data, so a later run replays nothing for it and the label does not warn about that (error prevention, severity 2). When this ticket adds view/edit for pinned items, either disable Pin on a node with no run data and say why, or open the pinned-data editor straight away.

## Progress, 2026-12-03 (branch `work-pinned-data`)

All four criteria are implemented and tested. Status is left for the owner.

**n8n behaviour this follows (read from n8n's docs and source as a reference, written here in our own words, no code or strings copied).**

- Pinned data is a development aid. n8n hands a workflow's pinned data to the engine only for a run a person starts from the editor (and for its evaluation runs). A run started by a webhook, a trigger, a schedule, a retry, a chat or a parent workflow gets no pinned data and executes every node. Its docs say data pinning is not available for production executions.
- A workflow called as a sub-workflow does not replay its own pins.
- Binary output cannot be pinned, only nodes with one main output can be pinned, and editing a node's output in the editor saves the edit as a pin.
- "Execute step" runs up to one node and reuses the data of earlier nodes from the previous run. A change to a node marks its data and everything after it as stale, so those run again.

**What we do.**

- Pins apply only when the execution's trigger is `manual`. Every other trigger, and the retry of such a run, compiles the document without pins (`workflow.CompileUnpinned`). Activation compiles the same way, so a pinned node is validated as a node that will run.
- Not carried over: n8n has a narrow rule for a manual run whose last node is pinned inside a sub-workflow call. We ignore pins in every sub-workflow run.
- A partial run names `destinationNodeId` (and `destinationMode: exclusive` for "Execute previous nodes"). The engine narrows the graph to the destination and its ancestors. A node whose output is known (pinned, or reused) is a starting point and nothing above it runs.
- Reuse comes from the workflow's most recent finished manual run in the same tenant, chosen when the run is queued (`reusedExecutionId`). A node is reused only if it ran once and succeeded there, and the node, its incoming connections and all its ancestors are unchanged between the document that ran and the one running now. Never reused: datastore nodes, output with a redacted value, output with a binary attachment, disabled nodes. A trigger is reused when the new run names no input or the same one. Reused nodes are recorded with the node-run status `reused`.
- A draft run is `POST /workflows/{id}/run-draft`. It needs `workflow:run` and `workflow:write`, runs the embed confinement check, draft validation and a compile under the tenant's catalogue on the submitted document, and forces the document id to the path's workflow. No revision is created. The draft is stored in `execution_plans` (migration 000036) and deleted with the execution by retention and by tenant deletion. A retry of a draft run runs the same draft.
- Review note resolved: pinning (P, context menu, toolbar) pins the node's output from the last run on the canvas. With no output, a single node opens the pinned-data editor with the reason, and in a larger selection the node is skipped with a notice. Nothing pins an empty output silently.
- Pinned-data editor: JSON through the existing CodeMirror wrapper, 256 KB limit per node, clear errors for invalid JSON, a non-object item, binary data and size.

**Left as is, on purpose.**

- The embed `run` host command still saves before running, because `save-failed` is part of its documented answers. Only the toolbar's Execute runs a draft.
- The chat panel still saves before sending.
- No CLI flag for the destination: the generic `api` verb reaches both new operations.
- Pinning from a run takes the node's first output only, as n8n pins single-output nodes.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (9):
  - `45f6cdf7` — merge: pinned data on manual runs, Execute step, and running an unsaved draft (FEAT-70j6dn)
  - `2a74b612` — FEAT-70j6dn: docs, changelog and ticket say how pins and partial runs behave
  - `616491f6` — FEAT-70j6dn: pin a node's last output, edit pinned data, and run one step or the unsaved canvas
  - `0e7b3817` — FEAT-70j6dn: the run API takes a destination node and runs an unsaved draft
  - `aaaa67b5` — FEAT-70j6dn: only a manual run replays pinned data, and a run can stop at one node
  - `dc701315` — FEAT-70j6dn: the round-trip test covers the ticket's pinned HTTP Request import
  - `6e545957` — pine: close FEAT-ez6xtm and FEAT-fs3pjr, note the empty-pin gap on FEAT-70j6dn
  - `bb2f9e28` — FEAT-ez6xtm: toggle disabled from the toolbar, a node context menu, and notes in Settings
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
 .pine/MEMORY.md                   |    5 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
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
 1799 files changed, 307149 insertions(+), 9009 deletions(-)
```
