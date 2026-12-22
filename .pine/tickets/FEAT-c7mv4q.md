---
id: FEAT-c7mv4q
title: "Every feature an agent uses has its own CLI verb and MCP tool"
status: done
priority: high
labels:
    - cli
    - mcp
    - agents
created: "2026-12-22T00:25:00Z"
updated: "2026-12-22T00:35:00Z"
---

# Description

The MCP tools are generated from the CLI's command tree, and 65 of the server's 115 operations had no verb: an agent reached them only through the generic `api` verb, whose arguments are untyped. Among them were the ones an agent needs most — saving an edited workflow, writing rows and setting a schedule. `update-workflow` also refused the document `workflow get` had just printed, because it carries an `id`.

# Acceptance Criteria

Workflows, rows and schedules:

- [x] `workflow update` takes back what `workflow get` prints (document, revision, workflow or envelope) and refuses a stale edit with exit 5; `workflow restore`, `publish` and `webhooks` exist.
- [x] `datastore rows get|count|insert|update|upsert|increment|delete|import|import-status` exist, a write with no condition is refused before it is sent, and `datastore rows` filters, sorts and selects.
- [x] `schedule create|update|delete|preview|timezones` exist; the three writes are guarded, and an update keeps what the caller leaves out.
- [x] `run`, `rows insert` and `rows upsert` take an idempotency key.
- [x] A guarded verb the server lets a scoped token do (`rows delete`) asks for consent and not for a tenant-wide key.

The rest of the surface:

- [x] Workflow drafts, contract, metadata and fragments, execution documents, binaries and chat replies, node schema, icon and grammar, credential types and unsaved tests, data-table files, unique columns and endpoint workflows, events, overview and usage have verbs.
- [x] Variables, API endpoints and their keys, API keys, tenants and tenant users, and embed sessions have verbs; every one that mints a credential is guarded.
- [x] The operations that stay without a verb are named in the CLI reference with the reason.

# Notes

- `pack install` stays out: no server operation is behind it, and installing code on a multi-tenant server is a design of its own. Done since as a local operator command: FEAT-pk7n3s.
