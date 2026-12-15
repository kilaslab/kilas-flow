---
id: BUG-k4ttef
title: 'e2e flake: a manual run on a PostgreSQL test server ended "cancelled" because parallel test servers shared one database'
status: done
priority: medium
labels:
    - e2e
    - postgres
    - flaky-test
created: "2026-12-15T11:11:19Z"
updated: "2026-12-15T11:11:19Z"
---

# Description

CI's Playwright job failed once on `e2e/tests/datastore-pg.spec.ts` "rename-table holds on postgres via API and node" with `expect(record.status).toBe('succeeded')` receiving `cancelled`, and passed on retry, on a branch that did not touch the area.

Cause (harness, not product): `startPostgresServer` (e2e/fixtures/datastore.ts) booted every PostgreSQL-backed test server against the DSN's one database, believing "each instance is its own default tenant". They were one install: auth off means every instance writes tenant `default`; the execution queue is shared across processes by design (`ClaimNext`, internal/repository/executions.go:728, claims any tenant's queued row); and on PostgreSQL every enqueue is a `pg_notify` on one channel (internal/repository/wake.go:86) that wakes every instance's workers. With `fullyParallel` and two CI workers, servers from other tests (datastore-pg's other tests, epic-acceptance proof 3) executed this test's run. When such a server's test ended, `pg.close()` sent SIGTERM; the worker context is the signal context (cmd/kilasflow/main.go:189, 936), the run's context derives from it (internal/engine/service.go:406), the node returns `context.Canceled`, and runOnce settles the run as `cancelled` (service.go:497-503, status set at 502) — the documented, tested graceful-shutdown behaviour (Drain, service.go:941-968; internal/engine/multiprocess_test.go:384-393).

Evidence:
- A two-server reproduction (one database, a slow HTTP node, the second server SIGTERMed 0.8 s after six runs were queued on the first): 4 of 6 runs queued on server A ended `cancelled` with `execution.cancelled` / "terminated signal received", each in server B's log.
- The real spec, 40 repeats of the tenant and rename tests with 2 workers on the old harness: 11 of 40 rename runs were executed by a *tenant-A* server (a test that queues no run), 13 of 40 rename servers ran none of their own. With the fix: 0 and 0.

A table prefix (`KILASFLOW_DATABASE_TABLE_PREFIX`) cannot separate instances: `schema_migrations` is unprefixed, so the second prefixed install refuses to boot ("database has schema version history but no tables under table_prefix"), and any bare install in the database refuses every prefixed one.

Fix: each PostgreSQL-backed test server gets a database of its own (`kf_e2e_<12 hex>`), created before boot and dropped (WITH FORCE) after stop by `e2e/fixtures/pg-database-driver.go` (`go run`, build-ignored, pgx; the DSN travels in `KILASFLOW_E2E_PG_ADMIN_DSN` so it never appears in a command line). It copies the DSN database's encoding and locale over template0. The DSN's role needs CREATEDB.

Not changed, worth a product ticket: SIGTERM cancels in-flight runs immediately (rather than letting them finish inside the shutdown window), so in a multi-process deployment a rolling restart marks runs other processes queued as `cancelled`. And wake.go / tenant_limits.go describe "two prefixed installs sharing a database" while the unprefixed `schema_migrations` makes that refuse to boot.

# Acceptance Criteria
- [x] Every PostgreSQL-backed e2e server runs against its own database, created before boot and dropped after stop; nothing is left in the DSN's database or on the server.
- [x] On the old harness, cross-server execution is shown from the server logs (11/40 rename runs run by another test's server); on the new one, none (0/40).
- [x] `datastore-pg.spec.ts` (tenant and rename tests) and epic-acceptance proof 3 on postgres pass with 2 workers, repeated (80/80 and 30/30), against an SQL_ASCII and a UTF8 base database.
- [x] No assertion loosened, no retry added.
