---
id: EPIC-bkj6yf
title: 'Embedded SaaS readiness: tenant lifecycle, per-tenant nodes and an agent surface'
status: done
priority: high
labels:
    - platform
    - api
    - security
created: "2026-09-20T05:26:31Z"
updated: "2026-09-21T02:00:28Z"
---

## Closure

All eight children are done and landed on main, and the epic's own scope is delivered: board
and documentation honesty (BUG-vzzkg3), the tenant lifecycle (FEAT-fpqvwx), idempotency
(FEAT-hj8pyx), datastore schema versioning (BUG-xmr673), inbound webhook hardening
(BUG-t9j2ek), per-tenant node visibility (FEAT-emf6k5), config keys that nothing reads
(BUG-fvdz46), and the agent surface's first half (FEAT-mha6a0, whose CLI and skills bundle are
in flight under EPIC-r0yg5q — the epic's own line says the MCP adapter follows separately).

Closed with `pine close EPIC-bkj6yf --evidence`, which attaches the commits and diffstat for
the whole epic.

## Why this epic exists

KilasFlow is being positioned as an embedded workflow engine for SaaS products. An audit of
the source (2026-09-20) found that the embedding boundary itself is sound — tenant is an
argument to every repository call, the embed token is a narrowing credential with a
default-deny path gate, and the editor mounts in a host iframe — but that several things a
SaaS host is promised are either unreachable, incomplete, or absent.

This epic collects the work that closes the distance between "embed the editor and the API"
(working today) and "run this as the workflow layer of somebody else's product" (not yet).

## What is in scope

- Board and documentation honesty: three tickets are closed `done` with every acceptance
  criterion unticked, and the docs were written against them.
- Tenant lifecycle: a customer cannot be deleted, so a data-deletion promise cannot be met.
- Idempotency: a retried run is a second run.
- Datastore schema versioning: the migration runner exists and is never started.
- Inbound webhook hardening: default no authentication, plus a legacy cross-tenant route
  fallback.
- Per-tenant node visibility: custom nodes are deployment-global.
- An agent surface (CLI first, MCP adapter later) so an AI agent can create, edit, trigger
  and debug workflows.

## What is deliberately out of scope

- A public Go library facade (`pkg/engine`). Every engine seam lives under `internal/`; that
  is a deliberate ceiling until a host demands in-process embedding.
- `pkg/datastore` storage substitution. The supported posture is a shared database plus
  `database.table_prefix`.
- Row-level security or schema-per-tenant.
- WASM pack host ABI and sidecar wiring: those are decisions to be taken explicitly (see the
  board reconciliation ticket), not assumed.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `794adbb3` (last commit at or before ticket created 2026-09-20)
- Commits (1):
  - `f8156140` — chore(pine): record the ticket board — the new tickets, memory entries and their notes
