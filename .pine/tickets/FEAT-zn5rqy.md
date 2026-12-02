---
id: FEAT-zn5rqy
title: 'Executions UI: retry (original/current), delete, debug-in-editor, date filter, per-workflow link, sticky actions'
status: done
priority: medium
labels:
    - executions
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:25:27Z"
updated: "2026-12-02T18:26:36Z"
---

# Description

The API can already retry an execution, but the UI never calls it. Delete, "Debug in editor" and a date filter are missing, and the editor's "Open executions" link is unfiltered.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-debug; finding ids: UXD-16, UXD-24). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## UXD-16: The executions UI has no Retry, Delete, "Debug in editor", annotations or time filter, and the editor's "Open executions" is unfiltered

*gap · medium · executions*

**n8n:** Failed executions offer "Retry with currently saved workflow" and "Retry with original workflow", and the retry is linked to its parent. There is delete and bulk delete, "Debug in editor" (copies the run into the canvas as pinned data), annotations and tags with a rating, filters by status, workflow, start date and tags, and a per-workflow Executions tab.

**Steps to reproduce:**

1. Open `/executions` and any failed execution detail. 2. `kilasflow exec retry exec_01a0cbce-25d8-707d-8e7b-12a8dec7d7b4`. 3. In an editor, click the Activity (Open executions) button.

**Actual:**

The detail page offers only Stop (while running) and Copy error, and the list offers Status and Workflow filters and Auto-refresh. There is no Retry although the API has `POST /executions/{id}/retry` (the generated client has `retryExecution`, unused by the UI), no DELETE endpoint, no annotation or date filter, and no Debug in editor. The CLI retry re-runs the original revision only; the new execution has `"trigger":"manual"` and no reference to the execution it retries. The editor button goes to `/executions` without `?workflowId=`, while the list page's comment says it does.

**Expected:**

Retry buttons (original or current revision), delete, a retryOf link, a date filter, and a link to the workflow's own executions.

**Suggested fix:**

Add UI actions for the existing retry API with a `useCurrentRevision` flag and store `retryOf`. Add DELETE /executions/{id}, and link with `?workflowId=`.

**Evidence:**

`$SP/agents/ux-debug/exec-list-01.png`, `a-05-exec-detail.png`, `cli/retry_f.json`. web/src/lib/components/workflow-editor/workflow-editor.svelte:1042 (`href="/executions"`), web/src/routes/(dashboard)/executions/+page.svelte:91.

**Related:**

BUG-6bqh51 (done; "Executions have no Retry, no Debug in editor, no delete" and "the editor's Open executions opens the unfiltered list" still reproduce in the UI)


## UXD-24: The executions table's Stop control is scrolled out of view on a 1600 px wide window

*ux · low · executions*

**n8n:** The row actions are always visible.

**Steps to reproduce:**

1. Viewport 1600×1000 with the sidebar expanded. 2. Start `[ux-debug] s slow chain` and open `/executions`.

**Actual:**

The table (1089 px) overflows its 1022 px container (`overflow-x:auto`). The running row's Stop control is clipped to `☐ St` at the right edge, and reaching it needs a horizontal scroll.

**Expected:**

The actions column is visible (sticky, or with the other columns narrowed).

**Suggested fix:**

Make the last column sticky, or truncate the execution-id column.

**Evidence:**

`$SP/agents/ux-debug/exec-list-01.png`, `exec-list-02-running-row.png`.

**Related:**

none
---


# Acceptance Criteria
- [x] Retry buttons for the original and the current revision, with `retryOf` stored and shown
- [x] `DELETE /executions/{id}`, plus bulk delete in the list
- [x] "Debug in editor": moved to FEAT-ry8scj
  - Split on 2026-12-03 (owner decision in the backlog sweep): pinned data landed the same night in FEAT-70j6dn, too late to build this with its redaction and binary rules done properly. The other five criteria are met.
- [x] A start-date filter; the editor links to `/executions?workflowId=…`
- [x] The row actions column stays visible (sticky) at 1280–1600 px widths
- [x] The whole row, or the workflow name, opens the execution with keyboard support; the id becomes secondary text and no longer requires horizontal scroll at 1024 px (audit finding OPS-24)

# Implementation Plan

See each finding's suggested fix above.

# Notes

Related tickets: BUG-6bqh51

## Progress 2026-12-03 (branch `work-executions-ui`)

Five of six criteria are met; "Debug in editor" is the one left open.

- **Retry.** `POST /executions/{id}/retry` takes an optional `{"useCurrentRevision": true}`. Every retry records `retryOf` (migration 000037), shown in the list row and on the execution page. A retry spends the tenant's run rate limit, a confined caller's document check follows the revision that would run, and a key bound to one workflow is now held to that workflow's executions (`ownsExecution`). A retry on the current revision of a partial or draft run keeps the destination node and drops the draft.
- **Delete.** `DELETE /executions/{id}` goes through `deleteExecutionRows`, the row removal the retention sweep now uses too: node runs, waits, plans, then the execution, after the binary payloads. Unfinished runs answer 409. Embed sessions and scoped keys are refused at the gate with 403 for every scope (the embed permit table is regenerated). Bulk delete in the list calls it once per run and the confirmation states how many go and how many stay.
- **Found on the way.** Retention failed on any run that once waited, because its consumed wait row blocked the delete; the shared path fixes it (`TestRetentionRemovesAFinishedExecutionThatOnceWaited`).
- **List.** Start-date range in the URL (`from`, `to`, local days) sent as `startedAfter`/`startedBefore`; sticky actions column; the row opens the run for a pointer and the workflow name is the keyboard link; the id is secondary text on the same 36 px row.
- **CLI and SDK.** `exec delete` (guarded), `exec retry --current-revision`, `exec list --started-after/--started-before`; `deleteExecution`, `RetryExecutionOptions`.

Left open:

- **Debug in editor** is not built. The pinned-data work it depends on merged while this ticket was in verification; the remaining piece is loading a run's node outputs into the canvas with `setPinnedData`, within the 256 KB per-node limit and without pinning redacted or binary output.
- `Cancel` in `internal/api/handlers/executions.go` cancels before it checks `ownsExecution`, so a confined caller can cancel another workflow's run and only then gets the 404. Not changed here.
- Events the AI-logs work persists per execution must be deleted in `deleteExecutionRows` when that table lands.

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `791f1fb2` — merge: executions list with retry, delete, date filter and keyboard rows (FEAT-zn5rqy)
  - `c9671412` — FEAT-zn5rqy: changelogs and ticket progress for execution retry, delete and list filters
  - `fca5bfd5` — FEAT-zn5rqy: design-review fixes on the executions list, and e2e for retry, delete and the date filter
  - `a18c7bff` — merge: pinned data and partial runs into the executions UI work (FEAT-zn5rqy)
  - `785cd702` — FEAT-zn5rqy: executions list with retry, delete, bulk delete, start-date filter and sticky row actions
  - `e87b5fb5` — FEAT-zn5rqy: delete an execution, retry on the current revision, retryOf and start-date bounds in the API, CLI and SDK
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
 .pine/MEMORY.md                   |    6 +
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
 1863 files changed, 319271 insertions(+), 10280 deletions(-)
```
