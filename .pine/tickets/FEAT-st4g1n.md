---
id: FEAT-st4g1n
title: Staging and production for API workflows
status: testing
priority: high
created: "2027-01-01T08:10:00Z"
updated: "2027-01-01T09:30:00Z"
---

# Description

An API workflow can be tried over HTTP before its callers get the change: one
revision on a staging address with test credentials and data, the published one
in production, promote and roll back.

# Design

- Staging is a shadow row of `workflows` (`<id>~staging`, `staging_of`), with its own
  revisions, runs, static data, idempotency keys and bindings. Migration 000074.
- `Document.Staging` maps each credential, data table, called workflow and vector
  collection to a stand-in, or to itself when shared on purpose. Anything not in the
  map is refused while the run asks for it; files, commands and the workspace need an
  explicit allow.
- Staging changes only when somebody stages. Promoting publishes the revision that was
  staged. Rolling back publishes what ran before the active revision was first published.
- Only what the API endpoints lead to runs on staging.
- The address is `/endpoints/staging-<code>/v1/…`, on the instance, the API host and a
  workspace's own domain. An endpoint key opens one side.

# Acceptance Criteria

- [x] A staging run never reaches production's credentials, tables, static data or idempotency keys unless shared on purpose
- [x] A missing stand-in stops with what is missing, before anything is staged
- [x] The editor, the API page, Executions, the API, the CLI, MCP and the SDK say which side is which
- [x] A server killed while promoting comes back with one whole revision on each side
- [x] Workflows saved before keep working, and nothing changes without staging
- [x] SaaS workspaces, scoped keys and embed sessions keep their boundaries

# Evidence

- `cmd/kilasflow/staging_boot_test.go`: the real server on SQLite and PostgreSQL.
- `internal/repository/staging_test.go`, `internal/api/staging_test.go`, `nodes/staging_test.go`.
- `e2e/tests/staging.spec.ts`: the whole path in the browser.

# Not in this version

Variables of its own, other triggers on staging, staging from an embed session or a
scoped key, a reference page for the staging side.
