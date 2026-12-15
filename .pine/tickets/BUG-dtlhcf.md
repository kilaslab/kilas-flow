---
id: BUG-dtlhcf
title: 'Durable chat memory has no per-tenant bound, and Redis Chat Memory''s raw keys are undocumented for shared Redis'
status: done
priority: high
labels:
    - ai
    - memory
    - multi-tenant
parent: EPIC-8rbys7
created: "2026-12-15T09:56:44Z"
updated: "2026-12-15T09:56:44Z"
---

# Description

Review of #143 (FEAT-mj2nek, durable chat memory) found two multi-tenant gaps:

1. **No per-tenant bound on the database-backed memory.** `chat_memory_messages` (migration 000046) was bounded per session by the node's window and age, and swept, but nothing bounded how many sessions one tenant could open. Session keys usually come from untrusted chat input, so one tenant's end users could grow the shared table without limit. The in-process store already had a per-tenant ceiling (1000 sessions, least recently touched evicted); the database store had none.
2. **Redis Chat Memory writes the session key as the raw Redis key** (n8n compatible). Nothing told an operator that tenants sharing a Redis database could then read, append to or (through the Chat Memory Manager) delete each other's keys, or any key, by choosing the session id. Neither the node nor n8n's has a key-prefix option, so the fix is documentation plus proof that the credential's database and a prefixed Session Key expression reach Redis unchanged; no n8n-incompatible parameter was added.

# Design

- Deployment bound `ai.max_memory_messages_per_tenant` (env `KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT`, default 100,000), validated positive at boot like the `datastore.*` bounds; per-tenant override `limits.maxChatMemoryMessages` (0..100,000,000, 0/absent = deployment bound) in the existing tenant-settings `limits` section, read inside the writing transaction like every other quota.
- Eviction, not refusal: a refusal would let any end user who picks session ids fill the quota and then fail every agent turn of the tenant. A write past the cap evicts the tenant's least recently written conversations (by newest id), whole, down to cap - cap/100 (exact below 100), so the grouping query runs once per hundredth of the cap rather than every turn. The session being written is never evicted for itself; if it alone exceeds the cap, its oldest turns are trimmed.
- Atomicity: the append transaction takes a per-tenant advisory lock (`quotaLockChatMemory`, the existing `lockTenantQuota` helper) on PostgreSQL before inserting, so a tenant's appends are checked one at a time across processes under READ COMMITTED; SQLite runs on one connection, so the transaction already serialises writers.
- No migration: the existing `(tenant_id, workflow_id, session_id, id)` index serves the bounded probe, the count and the grouping.

# Acceptance Criteria
- [x] Exactly at the cap nothing is evicted; one and two messages past it evict the least recently written conversation, whole, never the one being written (`TestChatMemoryTenantCapEvictsTheLeastRecentlyWrittenConversation`).
- [x] A session larger than the cap keeps its newest cap messages (`TestChatMemoryTenantCapTrimsASessionLargerThanTheCap`); a large cap evicts a hundredth below it (`TestChatMemoryTenantCapEvictsAHundredthBelowALargeCap`).
- [x] Two tenants with identical workflow and session ids never count against, read or evict each other (`TestChatMemoryTenantCapIsPerTenant`).
- [x] `limits.maxChatMemoryMessages` raises, lowers and (at 0) defers to the deployment bound, applied on the next write (`TestChatMemoryTenantCapFollowsTheTenantsPlan`, tenantlimits tests).
- [x] Concurrent writers of two tenants on SQLite never observe a tenant over its cap and each ends exactly at it with whole conversations (`TestChatMemoryTenantCapHoldsUnderConcurrentWriters`).
- [x] Config: default 100000, env override, 0/negative refused naming the key, non-numeric refused at load; the boot path wires the configured cap and refuses a non-positive one (`internal/config/ai_test.go`, `cmd/kilasflow/agent_memory_test.go`).
- [x] Redis Chat Memory: the credential's database is selected before any list command and a prefixed Session Key expression is the key written, never the bare chat id (`TestRedisChatMemoryKeysAreTheSessionKeyAsResolved`); node description, safety-boundaries, tenancy, deploy-for-saas and n8n-migration docs state the raw-key behaviour and the per-tenant credential/database/prefix requirement.
- [x] Config reference and node catalogue regenerated; CHANGELOG entry under [Unreleased].

# Not verified here

- The PostgreSQL half of the repository tests (`KILASFLOW_TEST_POSTGRES_DSN`) was not run: no server was available. The advisory-lock reasoning is in the design section above.
