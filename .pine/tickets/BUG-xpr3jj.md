---
id: BUG-xpr3jj
title: SQLite credentials open any path on the server, and a locked file hangs the test and the node run past every deadline
status: done
priority: medium
labels:
    - security
    - credentials
    - sqlite
    - tenancy
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:36:32Z"
---

# Description

`sqlitePath` (internal/sqlnode/sqlnode.go:699-754) refuses only KilasFlow's own database files. Any other absolute or relative path is opened, and created if missing. On a multi-tenant install, a tenant can therefore:
- read or write other tenants' SQLite files;
- create database files anywhere the process can write.

Live evidence from 2026-09-25:
- A credential with the path `<scratch>/created-by-tenant.db` tested ok and created the file.
- `../../../../etc/hosts` tested ok.
- `/etc/passwd` hung. `db.PingContext` ignores its deadline, because the driver blocks while opening a file another process has locked, and only statements are interruptible. The test's in-flight claim was never released, so every later test answered 409 "already running" permanently, and each attempt leaked a goroutine.
- A SQLite node run on such a path would hold a worker the same way.

# Acceptance Criteria
- [x] SQLite credential paths are confined to a configured root, one directory per tenant. Absolute paths and escapes out of that directory (via `..` or a symlink) are refused, and only regular files are accepted.
- [x] An operator setting controls the root, and the type can be disabled. The default is safe for a multi-tenant install, and there is a documented escape hatch for single-tenant installs. e2e specs that use a SQLite credential are updated.
- [x] Opening and pinging a SQLite file is bounded: a test or node run returns at its deadline, and the claim is released.
- [x] Tests cover confinement, symlink escape, a non-regular file, and the deadline.

## Fix (2026-09-25)

Merged in 19e1223 (branch commit 66b8fe6). `sql.sqlite_root` (default `./data/sqlite`; empty disables the type; `sql.sqlite_unconfined` escape hatch logs WARN at every boot) confines a SQLite credential to `<root>/<tenant>/` (0700, created on first use); absolute paths, `..`, any symlink below the tenant dir, non-regular files and bad tenant ids are refused; the internal-database guard still applies in both modes. `Guard.ForTenant()` is applied at every SQLite open (node runs, v2 SQL nodes, loadoptions, both credential test routes, pgvector). `internal/sqlnode/sqlite.go` bounds open+ping at the caller's deadline (30s when none), refuses a new open of a file whose earlier open is stuck, and caps stuck opens at 8; the credential test answers by its deadline and its claim release is idempotent and cannot free a newer claim. Breaking change for absolute-path SQLite credentials is in the CHANGELOG with the migration. e2e helper sets the root; node-coverage/n8n-compare use relative paths (both pass).

Note from the implementer: the exact lock-held hang did not reproduce outside `/etc/passwd`'s slow first open on this machine; the deadline is proven with a never-returning driver stand-in (fails without the fix) plus a real second-process lock. Review: clean (confinement, sqlguard ATTACH/VACUUM INTO, tenant wiring, deadline and claim all verified).

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (3):
  - `19e1223b` — merge: SQLite credentials stay inside their tenant's directory and open within the caller's deadline (BUG-xpr3jj)
  - `66b8fe6e` — BUG-xpr3jj: a SQLite credential opens only a regular file inside its tenant's directory, and its open returns at the deadline
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
