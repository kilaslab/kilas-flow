---
id: FEAT-p1k6ve
title: 'Run status follow-ups: multi-output counts, no-output warning rule, narrow and embedded views, stale badges'
status: done
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T16:58:50Z"
updated: "2026-12-16T02:10:00Z"
---

# Description

Left over from FEAT-ktasef and FEAT-4bvcrb (merged 2026-12-02). Each item was a deliberate stop, not a bug in what shipped.

# Acceptance Criteria
- [x] A node with several outputs shows a count a user can trust: a Loop over 5 items reads 10 today because the badge totals every port and run
- [x] "No output data" is not raised as a warning on nodes where zero items is a normal result (Filter, IF branches); decide the rule and test it
- [x] The run selector does not count a loop body's pruned bookkeeping row ("Run 3 of 4" beside "3 runs")
- [x] The "Last run" input/output section is reachable under 1024 px (the properties dialog has none)
- [x] The embedded editor shows live run state (it polls today and shows only the finished run)
- [x] The canvas marks the last run's badges as stale once the graph is edited, or clears them
- [ ] Linux visual baselines for the run-state fixture are committed so CI compares screenshots

# Notes

2026-12-14 (four of seven criteria):
- Loop count: a loop entry counts what left on `done` once it finished, and what it dispatched on `loop` until then (`loopEntryItems` in web/src/lib/workflow-editor/execution.ts). IF and Switch keep the sum over ports, since their branches partition the items.
- No-output rule: the warning is not raised for a node that received no items, for Filter and Remove Duplicates (selecting nodes), or for a node with more than one main output (IF, Switch, Loop). A run with no recorded input keeps the warning. Tested in execution.test.ts.
- Run selector: `selectableNodeRuns` drops the pruned `skipped` row when the node ran, in both the editor's Last run section and the execution page.
- Stale badges: `staleRunNodes` (web/src/lib/workflow-editor/stale-run.ts) marks nodes whose type, parameters, settings, credentials, disabled flag, pin or incoming wires changed since the run, plus everything downstream. Their badges, captions and outgoing wire counts fade and the badge's name says "from before your last edit". Moving or renaming a node does not count; undoing an edit clears the mark.
- Still open: Linux visual baselines.

2026-12-14 (six of seven):
- Live run state in the embed (#103): the embedded editor reads the run's event stream with its embed headers through a fetch-based SSE reader (web/src/lib/api/sse.ts), since EventSource cannot send headers; the poll stays the source of truth and the stream only makes the badges move while the run is in flight. The smoke e2e asserts the stream request carries the embed header and answers 200.
- Last run under 1024 px (#105): the narrow properties dialog renders the same Last run section, compact. node-states.spec.ts checks it at 900 px.
- Linux visual baselines need a browser to render them; they were not generated in this pass.

## Closed (2026-12-16)

Six of seven criteria shipped. The seventh, committed Linux visual baselines for the run-state fixture, is the same work FEAT-egm8bf (visual regression harness, part of the visual revamp epic) already plans: baselines are committed from the first CI run's visual-regression artefact once the revamp settles the tokens. Taking them now would only capture a UI that is still changing, so it stays with FEAT-egm8bf.
