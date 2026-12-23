---
id: FEAT-k7w3sn
title: The first visit to a new server creates its owner account
status: done
priority: high
labels:
    - auth
    - security
created: "2026-12-23T04:49:00Z"
updated: "2026-12-23T06:00:00Z"
---

# Description

A fresh install trusted everyone who could reach its port. Now a new server asks its first visitor to create the owner account and requires a sign-in from then on, with nothing to configure. A server that ran without a sign-in before keeps working and invites its owner.

# Acceptance Criteria
- [x] Migration 000059 tells a used database from a new one inside its own transaction
- [x] The owner is created exactly once, also when two processes race, on SQLite and PostgreSQL
- [x] Until then nothing answers but health, readiness, login and the setup operations
- [x] A visitor from another computer needs the one-time code from the log
- [x] `auth.enabled` true and false mean what they meant; `auto` is the default
- [x] `-create-owner` and `-reset-password` for servers without a browser
- [x] Plain HTTP signs in without `auth.cookie_insecure`; HTTPS keeps the `__Host-` cookie
- [x] Compose publishes a new stack on 127.0.0.1 and leaves an existing one as it was
- [x] Upgrade from v0.1.0 tried on both databases

# Notes
`internal/signin.Gate` answers whether sign-in is on. It says nothing about who is asking, so never grant anything on it alone.

# Related Files
- `internal/signin/`
- `internal/repository/installation.go`
- `internal/api/handlers/setup.go`
- `cmd/kilasflow/owner.go`
- `web/src/routes/setup/+page.svelte`
- `migrations/sqlite/000059_installations.up.sql`
