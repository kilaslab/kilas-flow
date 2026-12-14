---
id: FEAT-8zgwp6
title: Usage metering API
status: done
priority: medium
labels:
    - saas
    - tenancy
    - metering
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-14T16:20:00Z"
---

# Description

The host bills its orgs per plan and credits (executions, AI tokens), and KilasFlow exposes no usage data.

# Acceptance Criteria
- [x] `GET /api/v1/tenants/{id}/usage?from&to&granularity` for the operator, and `GET /api/v1/usage` for a tenant.
- [x] Returns execution counts by status and trigger, execution time, node runs, and LLM tokens per model and credential.
- [x] The format is stable and documented.

# Implementation Plan

Done on branch feat/usage-metering (migration 000039_usage_ledger).
- Two rollup tables, `usage_days` (tenant, UTC day, trigger, status → executions, duration_ms, node_runs) and `usage_model_days` (tenant, UTC day, model → calls and tokens). They are written in the same transaction that moves an execution to a terminal status, so retention can delete execution rows without losing billing data, and a run is metered exactly once (the status guard on every terminal write makes a second write a no-op).
- `GET /api/v1/usage` (tenant key, read scope; embed and bound keys refused) and `GET /api/v1/tenants/{id}/usage` (operator only). `from`/`to` are dates, default this month to today UTC, at most 400 days; `granularity` is day, month or total.
- SDK: `getUsage`, `getTenantUsage`. Tenant purge deletes both tables.

Scope cuts, written down so the host knows:
- Tokens are per model, not per credential: the AI call log has no credential, and adding it is a separate change.
- `duration_ms` is wall time from start to finish, waits and queue time included.
- Calls past the AI call-log cap (1000 per execution) are not metered.
- Sub-workflow runs are metered as their own executions.

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid. No `/usage` route. LLM tokens live only in node output JSON (nodes/ai.go:1447) and ephemeral `ai.Event` usage (internal/ai/agent.go:146) — no per-model/credential ledger. Executions have status, trigger, StartedAt, FinishedAt (internal/repository/models.go:313-329).
- `execution.retention` (config.go:511-520) deletes old executions, so usage needs a rollup table, not queries over execution rows.

# Related Files

# Attachments
