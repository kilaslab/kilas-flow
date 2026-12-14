---
id: FEAT-7t0xks
title: Host metadata on workflows, and a workspace-scoped session
status: doing
priority: low
labels:
    - saas
    - embedding
    - workflows
deps:
    - FEAT-mccadj
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-14T17:17:06Z"
---

# Description

A host needs to tag workflows with its own keys (an external reference, a flag such as "this workflow takes over the reply", a folder) and to embed a list and create surface instead of rebuilding one.

# Acceptance Criteria
- [x] A `metadata` map on workflows, set with the tenant key, filterable in `listWorkflows`, and returned by FEAT-mccadj's `/events` fan-out.
- [ ] Optional workspace sessions, scoped to a metadata folder, that can list, create and duplicate within it.

# Implementation Plan

AC1 (done on branch `feat/workflow-metadata`):
- Storage: side table `workflow_metadata(tenant_id, workflow_id, meta_key, meta_value)` (migration 000040, both drivers), indexed on (tenant_id, meta_key, meta_value). The same SQL runs on SQLite and PostgreSQL, so there is no JSON-path fork. It sits outside the document and its revisions: a save leaves it, restore doesn't roll it back, and setting it appends no revision. It is covered by tenant purge, deleted with the workflow, and copied by duplicate. n8n import and export don't carry it.
- API: optional `metadata` on `POST /workflows` (body schema `WorkflowCreateInput`), new `PUT /workflows/{id}/metadata` (`set-workflow-metadata`, whole-map replace, `{}` clears), `metadata` on every WorkflowResource / WorkflowSummary, `GET /workflows?metadata=key=value|key` (repeatable, AND, exact), and `metadata` on each `/events` matched and filtered entry.
- Limits: 32 keys, key 1-64 of `[A-Za-z0-9_.:-]`, value 512 bytes, 8 KiB total. A breach is 422 at `body.metadata.<key>` / `body.metadata` / `query.metadata[i]`.
- Authority: only the tenant key or the dashboard writes it. Embed sessions and every scoped key get 403 (scope.go arm plus a handler check for the create body). Scoped keys read it. Embed sessions never see it (stripped from every WorkflowResource).
- AC2 should build on it: a workspace session's folder is a metadata key=value, and the indexed filter is what its list arm would use.

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid. The AC's "G2's fan-out" was a label from the source review (in this repo G2 is FEAT-bb4s6e's docs gate); corrected in place to FEAT-mccadj.
- No metadata on workflows; `listWorkflowsInput` (workflows.go:284-287) takes only limit/cursor.
- A workspace session needs new arms in scope.go: listing is refused to every embed and bound key (:208-210), duplicate at :232-240.

# Related Files

internal/workflow/metadata.go, internal/repository/workflow_metadata.go, internal/api/handlers/workflow_metadata.go, internal/api/middleware/scope.go, internal/hostevents/service.go, migrations/*/000040_workflow_metadata.*, internal/api/workflow_metadata_test.go, docs/src/content/docs/guides/embedding.md (Host metadata).

# Attachments
