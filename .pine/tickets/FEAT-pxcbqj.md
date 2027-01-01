---
id: FEAT-pxcbqj
title: 'JS Code runtime P4: kilasflow.jsCode node, executor, importer mapping, catalogue availability'
status: done
priority: high
labels:
    - code-node
    - javascript
deps:
    - FEAT-yxhgeh
    - FEAT-zjrw76
parent: EPIC-tjnr1z
phase: p4
created: "2026-09-23T01:33:22Z"
updated: "2026-09-23T07:51:41Z"
---

# Description

Make imported JavaScript Code nodes runnable, while Python stays refused.

Child of EPIC-tjnr1z. The full design, including the code shapes, file layout and rationale, is in the epic's *Plan → Phase 4* section. Read it before starting.

# Acceptance Criteria
- [ ] `n8n-nodes-base.code` with JavaScript (or no language) imports as `kilasflow.jsCode` with no blocking issue, and exports back byte-identical
- [ ] Existing `foreignCode` nodes with `language: javaScript` run without re-import
- [ ] Python is still refused with the same sentence. foreignCode is not stamped `unavailable`, because its JavaScript form now runs (EPIC amendment 13)
- [ ] The analyser refuses `\p{}`, the `v`/`d` flags, async generators, `import`/`export`, unlisted `require` and `this.getCredentials`, at import and at validate, through the `jsrun.Refusal` template
- [ ] `kilasflow.jsCode` is stamped unavailable only when `code.javascript_enabled=false`, and it can be added from the palette

# Implementation Plan

See EPIC-tjnr1z, *Plan → Phase 4*.

# Notes

- **2026-09-23, b527da2.** The node, executor, importer route, WholeBatch and
  server wiring. FEAT-yxhgeh's review fixes rode along: `$runIndex` counts
  executed runs, not skipped deliveries (checkpoints carry the count); each
  retried attempt keeps its own console lines; the constant-fold guard models
  goja's cost instead of counting depth.
- **Worker processes (FEAT-g6k3y9, 7ea2814).** The owner chose process
  isolation over a documented residual risk. The executor runs on a
  `jsrun.Engine`: the server passes a `jsworker.Pool`; tests, the corpus and
  any caller that configures nothing get an in-process `jsrun.Runner`.
- **Binary size (linux, `-trimpath -ldflags='-s -w'`, against main 018af94,
  the same embedded SPA in both):** before the crypto and Intl lanes, amd64
  +6.71 MB and arm64 +6.36 MB; with everything, amd64 **+7.47 MB** and arm64
  **+7.08 MB**, past the epic's +7 MB budget by 0.47 and 0.08 MB. goja is
  1.76 MB of it, and golang.org/x/text/collate 1.24 MB, which goja itself
  imports for localeCompare; the lanes added about 0.76 MB (the Intl tables
  and zone data, crypto, the tighter guards). Compressing the ~312 KB of
  embedded JavaScript would recover about 0.2 MB, not enough on amd64, so
  the overrun is reported to the owner rather than traded for a feature.

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-09-23.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (15):
  - `e03cea3a` — EPIC-tjnr1z: notes: the worker review, and the binary size with every lane in
  - `fc3e48cb` — FEAT-pxcbqj: e2e: crypto, Luxon and Intl in a live run
  - `9d20e7a3` — FEAT-pxcbqj: a Python refusal points at pythonCode, and the heap ceiling is labelled in MiB
  - `6765798d` — FEAT-pxcbqj: per-item Code nodes that continue on failure go on past the failed item, as n8n's do
  - `71b540c7` — merge: FEAT-pxcbqj docs, skills and catalogue lane
  - `33fc5460` — FEAT-pxcbqj: notes: the worker choice and the binary size so far
  - `7464aa19` — FEAT-pxcbqj: docs: nothing still says this server does not run JavaScript
  - `530485fd` — FEAT-pxcbqj: e2e: live workflows wire the Code (JavaScript) node to the rest of the product
  - `68ee6301` — FEAT-pxcbqj: e2e: a Code node that turns one item into several keeps that item as their source
  - `6267e610` — FEAT-pxcbqj: docs: the picker offers Code (JavaScript) and keeps the placeholder out
  - `b97b6b44` — FEAT-pxcbqj: docs: the skills know a JavaScript Code node runs
  - `aa52e0f0` — FEAT-pxcbqj: docs: JavaScript Code nodes run, and where they run
  - `b527da25` — FEAT-pxcbqj: the Code (JavaScript) node runs imported and new JS, and the importer keeps it runnable
  - `653f138c` — FEAT-rkj8ry: the JavaScript runtime gets its licence record, its vendored libraries and its import boundary
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
