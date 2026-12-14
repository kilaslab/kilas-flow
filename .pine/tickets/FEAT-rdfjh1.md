---
id: FEAT-rdfjh1
title: Per-tenant quotas, limit overrides and fair scheduling
status: done
priority: medium
labels:
    - saas
    - tenancy
    - quotas
deps:
    - FEAT-4fp51b
    - FEAT-g33qf6
    - FEAT-2npfgy
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-14T19:20:00Z"
---

# Description

There are no per-tenant quotas (`docs/src/content/docs/concepts/tenancy-and-embedding.md:265-268`), and the worker pool is shared (`execution.max_concurrent`), so one tenant can starve the rest. Data-table limits are deployment-wide, while a SaaS sells plan tiers.

# Acceptance Criteria
- [x] The tenant API accepts `limits { maxConcurrentExecutions, maxActiveWorkflows, maxDatastores, maxRowsPerDatastore, webhookRatePerMinute }`, enforced with named problem codes.
  - PARTIAL (feat/tenant-limits): `limits.maxActiveWorkflows` (refused with 409 `active_workflow_limit_reached`) and `limits.maxConcurrentExecutions` (runs past it stay queued; nothing to refuse) are delivered, operator-only. `webhookRatePerMinute` already exists as `rateLimit.webhookPerMinute` (FEAT-4fp51b). `limits.maxDatastores` and `limits.maxRowsPerDatastore` are delivered too (feat/tenant-datastore-limits): a positive value replaces the deployment's `datastore.max_datastores_per_tenant` / `datastore.max_rows_per_datastore` for that tenant, up or down; absent or 0 keeps the deployment's bound. Read from tenants.settings on every create/insert/upsert-by-id (no cache), so a PATCH holds on the next write.
- [x] Execution claiming is fair across tenants.
  - A tenant at its `maxConcurrentExecutions` is passed over by the claim (its runs stay queued, other tenants' newer runs are claimed), so a capped tenant cannot hog the shared pool.
  - Below the caps (feat/fair-claim, 2026-12-14): `fairClaimTenant` picks the tenant with the fewest top-level runs in progress (ties: oldest queued run), and the claim takes that tenant's oldest queued run; expired-lease reclaims of any tenant stay eligible oldest-first; if the picked tenant's rows are all locked the global oldest-first select runs. Tests: `fair_claim_test.go` (both drivers, mutation-checked). Not weighted by plan: a weight per tenant would be a follow-up if hosts ask for it.
- [x] Per-tenant metrics are exposed.
  - The executions, claim, node and webhook series already carry an opt-in, top-N-bounded `tenant` label (FEAT-2npfgy). feat/tenant-load-gauges (2026-12-14) adds the two the limits and fair claiming needed: `kilasflow_tenant_executions_queued` and `kilasflow_tenant_executions_in_progress`, per tenant, read from the database at scrape time, so an operator sees whose work waits and whose holds the workers. Rendered only with the tenant label on or top; under top the rest fold into `tenant="other"` and still sum to the total.

# Implementation Plan

Delivered on branch feat/tenant-limits (no migration needed; the section lives in the existing tenants.settings document):

- `internal/tenantlimits`: owns the `limits` section (`maxActiveWorkflows` 0..100,000, `maxConcurrentExecutions` 0..10,000; 0 or absent = no limit), registered in cmd/kilasflow/main.go via `tenantsettings.Register`. `FromDocument` reads the stored section leniently (invalid = no limits, matching the registry's read rule). PATCH /tenants/{id} is unchanged and was already operator-only (`operatorOnly`: operator-tenant API key only); tests pin that tenant keys, sessions (tenant and operator-tenant) and embed sessions cannot write limits.
- Enforcement lives in internal/repository/tenant_limits.go and reads the stored section inside the enforcing transaction (not the 5 s cache), so a PATCH applies on every process immediately.
  - Activation (`publish`, i.e. activate + publish-version): before the workflow row lock, read the limit and take a PostgreSQL transaction advisory lock per (prefix, tenant); after the row lock, if the workflow is not active yet, count active workflows and refuse with `ActiveWorkflowLimitError` → handler 409 `active_workflow_limit_reached` (value carries limit, active). Deactivate untouched.
  - Claim (`ClaimNext`): for a queued candidate, read the tenant's limit; if set, take the tenant's claim-class advisory lock and count the tenant's running/cancelling top-level runs (inline sub-workflow children excluded: they run in the parent's goroutine). At the cap the tenant is added to a `tenant_id NOT IN (...)` exclusion and the scan continues (bounded by claimQuotaSkipLimit = 32 tenants). Reclaims of expired leases are exempt (they already hold their slot). Waiting for the lock only happens while holding no other quota lock and having written nothing; otherwise pg_try_advisory_xact_lock, and a busy tenant is skipped for that call — no wait-cycle is possible. SQLite: no lock needed (one connection serialises every transaction). Relies on PostgreSQL READ COMMITTED (each count is a fresh snapshot after the lock).
  - Cost with no limit configured: one primary-key read of tenants.settings per claimed run (and per activation). Running-slot count is phrased so both planners use idx_executions_status_started only.
- Tests: tenantlimits validation; API operator-only + validation + activation refusal/deactivate/lowering; repository claim/reclaim/race and activation race on SQLite and PostgreSQL (eachDriver); engine pool test on SQLite and two services on PostgreSQL.

## Out of scope (still open)

- Webhook rate: already `rateLimit.webhookPerMinute`.
- Per-tenant metrics (FEAT-2npfgy / FEAT-8zgwp6).
- True fair-share claiming below the caps (e.g. oldest queued run among the tenants with the fewest running). Skipped on purpose: it needs a per-tenant aggregate in the claim query and a different index strategy; the cap-based exclusion already stops one tenant from hogging the pool.
- Known cost: when many capped tenants hold large backlogs older than every claimable run, each claim scans past their rows (NOT IN filter on the status index); more than 32 such tenants make a claim return empty until the next poll.

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Stale ref, gap real. The quota line moved to tenancy-and-embedding.md:281-284. Shared pool `execution.max_concurrent` (internal/config/config.go:503); `ClaimNext` is global FIFO (internal/repository/executions.go:528, order ~570); datastore limits deployment-wide (internal/datastore/limits.go:19-40).
- Missing groundwork: `/tenants/{id}` has only GET/DELETE (no update endpoint for `limits`), `tenantModel` has no config columns, only sign-in is throttled (in-memory `LoginLimiter`, internal/api/middleware/loginlimit.go), so `webhookRatePerMinute` needs FEAT-g33qf6, and "per-tenant metrics" needs FEAT-2npfgy. Tenant settings storage and endpoint: FEAT-4fp51b.
- Coordinate with FEAT-mngmn1 (tenant API field) and FEAT-8zgwp6 (per-tenant counters).
- FEAT-4fp51b landed the settings surface: `webhookRatePerMinute` is now `rateLimit.webhookPerMinute` (section owned by internal/ratelimit, read through `tenantsettings.Cache`). Add `limits` as its own section via `tenantsettings.Register` in the package that enforces it; the PATCH endpoint needs no change.

# Related Files

- internal/tenantlimits/limits.go
- internal/repository/tenant_limits.go
- internal/repository/executions.go (ClaimNext)
- internal/repository/workflows.go (publish)
- internal/api/handlers/limits.go
- internal/datastore/limits.go (limitsFor: the tenant's plan over the deployment's bounds)
- docs/src/content/docs/operate/tenants.md

# Attachments
