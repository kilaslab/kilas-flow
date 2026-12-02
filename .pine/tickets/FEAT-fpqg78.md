---
id: FEAT-fpqg78
title: Rename the workflow and edit workflow settings (timeout, error workflow, timezone) from inside the editor
status: done
priority: low
labels:
    - editor
    - settings
parent: EPIC-8rbys7
created: "2026-09-23T01:48:15Z"
updated: "2026-12-02T16:39:49Z"
---

# Description

The workflow title isn't editable in the editor, and settings the engine already honours (`executionTimeout`, `errorWorkflow`, timezone) have no UI.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-editor; finding ids: UXE-21). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Click the workflow name in the editor header to rename it inline. "Workflow settings" (timezone, error workflow, save-data options) sits in the header menu.

# Steps to Reproduce

1. Open a workflow. 2. Click or double-click the name "[ux-editor] First flow" in the header.

# Expected

An inline editable title and a settings dialog.

# Actual

The name is a plain `<p>`, and rename exists only in the list's row menu (which works). There is no settings entry anywhere in the editor, and the "Open executions" icon links to the unfiltered /executions (UXD-16).

# Acceptance Criteria
- [x] An inline editable title
- [x] A Workflow settings dialog with execution timeout (seconds, or none), error workflow and timezone, written to `document.settings`
  - Narrowed on 2026-12-02 (owner decision in the backlog sweep): the save-execution options moved to FEAT-5xp08w, because no engine code reads them and a field for them would do nothing. Evidence for the three honoured settings: a browser run against a built binary saved `settings: {"executionTimeout":30,"timezone":"Asia/Jakarta"}`.

# Implementation Plan

Make the header title an inline-edit control that reuses the list's rename call. Add a settings dialog.

# Notes

Related tickets: FEAT-jvembs

Related (from the audit): FEAT-jvembs ("Workflows can't be renamed, and workflow settings … have no UI", listed as Not done)

# Related Files

SD/03-new-canvas.png. routes/(dashboard)/app/workflows/[id]/+page.svelte:495.

# Attachments

## Progress

2026-11-27 (web only, commit 6351b03a and a test follow-up):

- Inline title: the editor header's workflow name (`workflow-title.svelte`) is a button that turns into an input on click. Enter or blur commits, Escape cancels, an empty or over-255-character name is refused with a message. It writes `draft.name`, so a rename is undoable, marks the canvas dirty and saves through the editor's existing save path (no new API call). A locked canvas (read-only, or previewing a revision) renders a plain name.
- Workflow settings dialog (`workflow-settings-dialog.svelte`, toolbar gear, dashboard header only): execution timeout in seconds (empty means the instance default, a "No time limit" box writes -1), error workflow (select of the tenant's other workflows via `listWorkflows`, never the workflow itself), timezone (select from `Intl.supportedValuesOf('timeZone')` plus UTC and the stored zone, empty means the server default). Keys written to `document.settings`: `executionTimeout`, `errorWorkflow`, `timezone`; empty fields remove their key and other keys are kept. Pure logic with tests is in `web/src/lib/workflow-editor/workflow-settings.ts`.
- All three keys are read by the engine: `engine.ExecutionTimeoutSetting` (`internal/engine/service.go` runBudget, negative means no timeout, positive is capped by the instance max), `errorWorkflowSetting` (service.go errorWorkflowID) and the timezone (`internal/workflow/compiler.go` validateDocumentTimezone, `engine/eval.go`, `scheduler`).
- Left out: save-execution options (`saveDataErrorExecution`, `saveDataSuccessExecution`, `saveManualExecutions`, `saveExecutionProgress`). The Go engine reads none of them (no match outside the n8n import), so offering them would write keys that do nothing. The second criterion therefore stays unticked until the engine honours any of them, or the criterion is narrowed.
- Not done: the embed surface (no header) shows neither the title nor the settings entry; the "Open executions" link still goes to the unfiltered /executions (UXD-16, separate finding).
- Verified in a browser against a built binary: the title rename, then the settings dialog (timeout 30, timezone Asia/Jakarta), then Save. The stored document reads `name: "Renamed flow"`, `settings: {executionTimeout: 30, timezone: "Asia/Jakarta"}`.

2026-12-02, re-check of the second criterion:

- Still not met, and left unticked. The dialog writes `executionTimeout`, `errorWorkflow` and `timezone` and nothing else: no save-execution option exists in `workflow-settings-dialog.svelte` or `workflow-settings.ts`.
- Confirmed in a browser against a built binary: timeout 30 and timezone Asia/Jakarta, Apply, Save, then `GET /api/v1/workflows/{id}` returns `settings: {"executionTimeout":30,"timezone":"Asia/Jakarta"}`. The engine side is covered by `internal/engine/service_test.go` (the `executionTimeout` budget cases) and `web/src/lib/workflow-editor/workflow-settings.test.ts`.
- Save-execution options were not added. No Go code reads `saveDataSuccessExecution`, `saveDataErrorExecution`, `saveManualExecutions` or `saveExecutionProgress`, and the n8n importer reports them as dropped settings, so fields for them would do nothing. Honouring them means deleting a finished run and its node records in the engine, which touches everything that reads a run after it ends (`run --wait`, the editor's run view, webhook responses, sub-workflow callers, the error workflow) and removes run history the instance otherwise keeps. That is an engine feature with its own decisions, not a dialog gap. Options for the owner: narrow this criterion to the three settings the engine honours, or open a ticket for per-workflow execution saving in the engine and add the fields with it.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (6):
  - `7bf0de64` — FEAT-fpqg78: record the re-check of the settings dialog criterion
  - `7c9e736c` — FEAT-fpqg78: changelog entry and the browser check
  - `d29d3a70` — merge: inline workflow title and workflow settings dialog (FEAT-fpqg78)
  - `2c6fe9a3` — FEAT-fpqg78: test the title is plain text on a locked canvas, tick the title criterion
  - `6351b03a` — FEAT-fpqg78: rename the workflow inline and edit its settings from the editor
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
 .pine/MEMORY.md                   |    2 +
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
 1725 files changed, 287531 insertions(+), 8313 deletions(-)
```
