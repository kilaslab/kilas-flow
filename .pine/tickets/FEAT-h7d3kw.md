---
id: FEAT-h7d3kw
title: 'Drop the indexes of the run history that nothing reads'
status: done
priority: medium
labels:
    - database
    - performance
created: "2026-12-23T05:20:00Z"
updated: "2026-12-23T05:20:00Z"
---

# Description

Every stored run wrote `idx_executions_lease_owner` and `idx_executions_cancellation_requested_at`, and every node of it `idx_node_runs_tenant_execution`. Lease owner and cancellation time are only read off a row found by its id, and a node run is found by its execution, which begins both unique indexes of the table. `idx_executions_lease_expires_at` held every run to find the few with a lease.

# Acceptance Criteria
- [x] Migration 000060 drops the three and makes the lease index partial, on SQLite and PostgreSQL, with a way back
- [x] Deleting a tenant finds its node runs through its runs; a plan test holds that it does not read the whole table
- [x] PostgreSQL: 10 to 12% less database CPU per run (4 rounds, 32 callers); SQLite: 3 to 6% more requests, near the noise (5 rounds)
