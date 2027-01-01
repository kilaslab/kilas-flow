---
id: BUG-txafja
title: Pasting n8n JSON onto the canvas bypasses the importer (placeholders, JS silently lost, '=' expressions literal)
status: done
priority: high
labels:
    - editor
    - importer
    - clipboard
parent: EPIC-8rbys7
created: "2026-09-23T01:48:14Z"
updated: "2026-09-25T12:06:06Z"
---

# Description

n8n users copy nodes between editors constantly. A paste should produce exactly what "Import n8n" would; today it matches types by suffix on the client.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-editor; finding ids: UXE-3). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Copying nodes in n8n and pasting them into another n8n canvas reproduces them exactly, expressions included. KilasFlow advertises the same paste (the "Pasted 3 nodes" status).

# Steps to Reproduce

1. Copy SD/n8n-snippet.json (Manual Trigger → Edit Fields (Set 3.4) → HTTP Request with url `=https://example.com/{{ $json.city }}`) to the clipboard. 2. Click the canvas and press Cmd+V. 3. Open each pasted node. 4. Repeat with an n8n Code (jsCode) node and an IF v2 node (SD/paste-code.js).

# Expected

A paste produces the same nodes and parameters as "Import n8n" would.

# Actual

Status "Pasted 3 nodes · 1 placeholder to replace · 1 connection not placed". `n8n-nodes-base.manualTrigger` becomes an **Unsupported** placeholder drawn with a dozen AI ports, so its connection is dropped. The HTTP URL stays in **fixed** mode as the literal `=https://example.com/{{ $json.city }}`. The n8n JS Code node becomes the **Go** `kilasflow.code` node with its default `return items, nil`, and the JavaScript is not shown anywhere. The IF left value is the literal `={{ $json.x }}`. The server importer handles all of these correctly: manualTrigger→kilasflow.manual (n8n.go:226), code→foreignCode (n8n.go:342), and "=" expressions (parameters.go:53).

# Acceptance Criteria
- [x] Pasted n8n JSON goes through the server importer (or a shared translator) and yields the same nodes and parameters as Import
- [x] A Manual Trigger pastes as a manual trigger; a JS Code node becomes foreignCode (or jsCode once the runtime exists), never a Go Code node with the source lost
- [x] `=`-prefixed values become expressions
- [x] Paste shows the same import diagnostics

# Implementation Plan

Send pasted n8n payloads through the server importer (a "convert fragment" endpoint that reuses internal/interop/n8n and returns canonical nodes plus diagnostics), and show its report the way import does.

# Notes

Related tickets: FEAT-0556ck, FEAT-jvembs

Related (from the audit): FEAT-jvembs (done; claimed n8n paste), FEAT-0556ck. Placeholder rendering is TPL-5.

## Fix (2026-09-25)

- `n8n.ImportFragment` (internal/interop/n8n/n8n.go) is `Import` with the document-level report entries a paste has no use for left out (instance `meta`, `settings`, `staticData`); pinned data stays reported. One translator, so a paste cannot drift from an import.
- `POST /api/v1/workflows/convert` (`convert-workflow-fragment`, internal/api/handlers/interop.go) answers `{nodes, connections, unsupported}` against the tenant's catalogue and saves nothing. Scope arm in internal/api/middleware/scope.go: `workflow:read`, matched before the `/workflows/{id}` prefix arm, like `/workflows/validate`. Documented in the contract page, the generated reference (whose embed verdicts for convert, validate and duplicate were corrected) and the n8n migration guide.
- Web: `clipboard.ts` keeps no n8n translator. `readClipboard` only classifies (own fragment or KilasFlow document vs n8n JSON); `convertN8n` calls the endpoint; `pasteInto` rewrites the report to the ids and names the nodes landed with (by id, or by payload name for connection entries that carry none). The editor's paste is async with a sequence ticket, so a slower answer never overwrites a newer paste and a paste that lands while locked is dropped; the status line summarises the report and "View paste report" opens it in the import report's own component (moved to `$lib/components/workflow-editor/` with `diagnostics-section.svelte`). A refused paste names the importer's reason and changes nothing.
- Tests: `fragment_import_test.go` (parity with Import, the three client-side failures, metadata vs pinData, refusals), `internal/api/convert_fragment_test.go`, scope cases, `clipboard.test.ts`, e2e `n8n-paste.spec.ts` (the ticket's reproduction, saved document asserted; refused paste).
- Reviewed in two rounds; round 1 found the rename gap for connection entries and the wrong embed verdict, both fixed in 61d446d; round 2 clean.

# Related Files

SD/37-paste-n8n.png, SD/38-pasted-http.png, SD/77-paste-n8n-code-if.png. Code: web/src/lib/workflow-editor/clipboard.ts:151-200 `convertNode` copies parameters verbatim, and `matchDefinition` matches by type-name suffix (`.code` → kilasflow.code, `.manualTrigger` → nothing).

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `61d446d3` — BUG-txafja: the paste report names a connection's node as it landed, and the reference states convert's embed scope
  - `5a435f78` — BUG-txafja: n8n nodes pasted onto the canvas go through the importer and arrive with its report
  - `47f3ddb7` — chore(pine): BUG-ngt25j closes with its evidence
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
