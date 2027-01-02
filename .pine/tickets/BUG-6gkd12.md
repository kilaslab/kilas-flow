---
id: BUG-6gkd12
title: 'Round-trip fidelity: node notes, settings, tags dropped; versions shifted (If downgraded); get→validate not symmetric'
status: done
priority: low
labels:
    - importer
    - round-trip
deps:
    - FEAT-e898nz
parent: EPIC-8rbys7
created: "2026-09-23T01:35:50Z"
updated: "2026-10-09T12:14:05Z"
---

# Description

Export must re-open cleanly in n8n, and the CLI's get → edit → validate loop must accept its own output.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: n8n-templates; finding ids: TPL-12, TPL-15). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## TPL-12: The round trip also drops node notes and workflow settings, and shifts node versions (If is downgraded)

*gap · low · importer*

**n8n:** Node `notes`/`notesInFlow`, workflow `settings` (including `executionOrder`) and `typeVersion` are part of the workflow JSON.

**Steps to reproduce:**

`python3 agents/n8n-templates/roundtrip.py 1954 1750 5170 2462 1747 2753`, then diff `roundtrip/<id>.diff.json`.

**Actual:**

- No node or edge was lost, and placeholders and Code nodes came back unchanged. But:
  - All 24 node notes in 5170 are gone.
  - Every credential reference is stripped.
  - Workflow `settings` (`{"executionOrder":"v1"}` in 2753), `meta`, `pinData` and `tags` are not exported.
  - Versions change: Agent 1.7/1.8 → 3.1, Webhook 1 → 2, Merge 2 → 3, Code 1 → 2, Telegram 1.1 → 1.2, and If 2.2/2.3 → 2 (a downgrade).
- Each version change is listed as lossy.

**Expected:**

Notes and settings round-trip, and a node's authored version is kept when the translator can write it.

**Suggested fix:**

Add a notes field to the canonical node (as planned in BUG-gaavr5), export `settings.executionOrder: "v1"`, and pin the If export to the source version when it is ≥ 2.2.

**Evidence:**

`roundtrip/summary.json`, `roundtrip/5170.diff.json`, `roundtrip/2753.diff.json`, `roundtrip/2462.diff.json`, `internal/interop/n8n/n8n.go:1941` (notes dropped)

**Related:**

BUG-gaavr5 (done). "Per-node notes are discarded" is still unchecked and still reproduces.


## TPL-15: `workflow get` returns a document that `workflow validate` refuses ("unexpected property body.id")

*ux · low · onboarding*

**n8n:** Not applicable.

**Steps to reproduce:**

1. `kilasflow workflow get <id> --url …`, then save `.data.latestVersion.document` to `doc.json`.
2. `kilasflow workflow validate --file doc.json --url …`.
3. I reproduced it on the workflows for 2384 and 1750.

**Actual:**

`{"ok":false,"error":{"code":"bad_request","message":"validation failed","status":422,…"errors":[{"message":"unexpected property","location":"body.id",…`

**Expected:**

The document the API returns validates as-is, because get → edit → validate is the agent loop the CLI is built for. Validate could ignore `id`, or `get` could offer a `--document` form without it.

**Suggested fix:**

Accept and ignore `id` in `WorkflowDocumentInput`, or strip it client-side in `workflow validate`.

**Evidence:**

`agents/n8n-templates/doc_2384.json`, `doc_1750.json`; `WorkflowDocumentInput` in `/api/openapi.json` has `additionalProperties: false` and no `id`.

**Related:**

none


# Acceptance Criteria
- [x] Node `notes`/`notesInFlow` are part of the canonical node and round-trip
- [x] Workflow `settings.executionOrder` is exported; tags round-trip (executionOrder: done 2026-10-08; tags: done 2026-10-09 by FEAT-e898nz, `TestAWorkflowsTagsRoundTrip` in internal/interop/n8n/tags_test.go and the API export check in `TestAnImportedN8nWorkflowKeepsItsTagsAndExportsThem`)
- [x] A node's authored `typeVersion` is kept when the translator can write it (If ≥ 2.2 is not downgraded)
- [x] The document returned by `workflow get` passes `workflow validate` unchanged (`id` is accepted and ignored)

# Implementation Plan

See each finding's suggested fix above.

# Notes

Related tickets: BUG-gaavr5

# Related Files

# Attachments

## Progress (2026-10-08)

Done, TPL-15: the CLI's workflow verbs (`workflow validate`, and `create`/`update` from a file) drop a document's top-level `id` before sending it (`readWorkflowDocument` in internal/cli/verbs_workflow.go). The document `workflow get` prints therefore validates and saves unchanged. A document without an id is still sent byte for byte. Test: `TestWorkflowValidateSendsADocumentReadBackFromGetWithoutItsID`, which failed first.

The API still refuses `id` on purpose: `TestWorkflowAPIOpenAPIDocumentsLifecycleResponseStatuses` pins that the write schema never exposes the server-owned id. A first attempt that accepted and ignored `id` server-side broke that guard and was reverted.

Open, TPL-12: node `notes`/`notesInFlow` in the canonical node, export of `settings.executionOrder` and tags, and keeping an authored `typeVersion` (If ≥ 2.2) on export. The status stays todo for these.

## Progress (2026-10-08, TPL-12 part)

Done:

- Every n8n export now writes `settings.executionOrder: "v1"`, because that is the order KilasFlow runs every workflow in. Without the key, n8n opens the file as a legacy workflow and runs it in its v0 order. The settings the import carries (the timezone, `executionTimeout` and `errorWorkflow`) still go back out beside it. See `exportSettings` in internal/interop/n8n/n8n.go. On import, `executionOrder` is still reported as an uncarried setting, which is what `TestAnImportedWorkflowKeepsItsTimezone` pins.
- An If node now goes back at its authored version for 2, 2.1, 2.2 and 2.3. The If mapping now has `publishedVersions`, the mechanism the exporter's `pinnedVersion` already used for other nodes. Every 2.x version reads the filter shape the translator writes, and the filter's own `options` (version and typeValidation) were already carried. v1 is a different shape that the import rewrites, so it still goes back at 2. No lossy `typeVersion` entry is reported for 2.x any more.
- Tests: `TestAnExportedWorkflowDeclaresTheExecutionOrderItRunsIn` and `TestAnIfNodeGoesBackAtTheVersionItWasAuthoredAt` in internal/interop/n8n/roundtrip_fidelity_test.go. Both failed before the fix.

Left:

- Tags. `workflow.Document` has no field for tags, and the importer's n8n `Document` does not read `tags` at all, so there is nothing to export. Carrying tags needs a canonical field, which is a schema change.
- Node `notes`/`notesInFlow`. `workflow.Node` has no field for them, and adding one is a schema change (schemas/workflow-v1.schema.json, SDK and web models) that did not fit this time box. The import still reports `notes` as dropped.
- The other version shifts the audit listed (Agent 1.7/1.8 → 3.1, Webhook 1 → 2, Merge 2 → 3, Code 1 → 2, Telegram 1.1 → 1.2) are a different case. Those translators write the newer version's parameter shape, so the change is reported as lossy, and that is correct. Keeping them would take a translator per older shape.

Notes (2026-10-08): a node's `notes` and `notesInFlow` are carried in the canonical node's `settings` (`withNotes` on import, `applyNotes` on export, internal/interop/n8n/n8n.go), beside its error policy. This needs no schema change, and the editor keeps unknown setting keys when it saves. The import no longer reports the note as dropped. `TestANodesNoteRoundTrips` failed first. `TestImportReportsEveryDroppedElement` now names `webhookId` as its node-level dropped element. Still open: tags (the canonical document has no field for them) and keeping the authored versions of the other nodes the audit lists.

Tags (2026-10-08, 23:58): the repository, workflow and API layers have no tags field anywhere, so n8n `tags` have nowhere to be carried. That needs a stored workflow field first, which is FEAT-e898nz; this ticket now depends on it.


## Progress (2026-10-09)

Done, the last open criterion (tags round-trip): the canonical document now has a `tags` field (FEAT-e898nz), the importer reads each n8n `tags` entry's `name` in file order (the id and timestamps are instance-local and are ignored), and the exporter writes `"tags":[{"name":...}]` in document order with no invented ids, leaving the key out when there are none. `TestAWorkflowsTagsRoundTrip` imports a file whose tags carry ids and timestamps, exports it, and imports the export again; the names, order and case come back unchanged and nothing is reported about tags. Every criterion of this ticket is now ticked; it can move to done once FEAT-e898nz does.

What was checked about n8n's side (behaviour only, in my own words, recorded in full on FEAT-e898nz): a tag entry with only a name, no id, imports cleanly, because n8n matches or creates tags by name and generates the id itself; and a tag name is limited to 24 characters, counted in UTF-16 code units.

## Work Evidence

Closed by `pine close --evidence` on 2026-10-09.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (10):
  - `54f82333` — merge: a workflow carries tags that the list shows and filters, the CLI and MCP filter by, and n8n import and export round-trip (FEAT-e898nz, BUG-6gkd12)
  - `3c1645e2` — chore(pine): FEAT-e898nz and BUG-6gkd12 record what tags did, the n8n facts checked and the verification run
  - `ce0645fb` — chore(pine): the 2026-10-09 parallel wave moves its tickets to doing
  - `f0a3f9eb` — chore(pine): BUG-6gkd12's tags wait on a workflow tags field, ticketed as its own feature
  - `2d74f979` — BUG-6gkd12: a node's n8n note round-trips, carried in its settings, instead of being dropped on import
  - `ea0f1c4e` — merge: an n8n export declares executionOrder v1 and keeps an If node's authored 2.x version (BUG-6gkd12 partial)
  - `271aac73` — BUG-6gkd12: an n8n export declares executionOrder v1, and an If node goes back at its authored 2.x version instead of being downgraded to 2
  - `5f2cb87a` — BUG-6gkd12: the CLI's workflow verbs drop a document's server-owned id, so what workflow get prints validates and saves unchanged
  - `c3c870a4` — BUG-6gkd12: the document workflow get returns validates and saves unchanged; its id is accepted and ignored
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
