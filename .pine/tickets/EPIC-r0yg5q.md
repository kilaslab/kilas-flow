---
id: EPIC-r0yg5q
title: 'Agent surface implementation: CLI, skills bundle, scoped tokens, debug primitives, MCP adapter'
status: done
priority: medium
labels:
    - agent
    - api
    - sdk
created: "2026-09-20T07:46:51Z"
updated: "2026-09-21T03:42:59Z"
---

## Closure

All four phases are landed and all eight children are done: the CLI command tree
with the `api` escape hatch and the output/exit-code contract (FEAT-bp59m4), the
skills bundle and its gates (FEAT-x5qqpm, FEAT-4jns31, FEAT-c72set, FEAT-bb4s6e),
scoped agent tokens with the enforcement arm, guarded verbs and audit columns
(FEAT-m4d2y1), the debug primitives (FEAT-ew46cb) and the MCP adapter over the
settled verbs (FEAT-yxwyav).

What the epic's own out-of-scope list named is still out of scope: no agent verb
publishes or deletes without a human's `--yes` and a tenant-wide key, no token
escapes its tenant, and there is no Go library facade.

Closed with `pine close EPIC-r0yg5q --evidence`, which attaches the commits and
the diffstat for the whole epic.

## Objective

Implement the design in `docs/superpowers/specs/2026-09-20-agent-surface-design.md` (cut from FEAT-mha6a0): an AI agent can create, edit, trigger and debug KilasFlow workflows through one API, one token model, a CLI as the primary surface and an MCP server as a thin adapter over the same operations — with an embedded, CI-gated agent skills bundle so the knowledge cannot drift from the product.

## Phasing (design §7)

1. CLI command tree, `api` escape hatch, skills bundle v1 and its gates — works today with tenant API keys.
2. Scoped agent tokens, guarded verbs, audit columns (blocked by FEAT-hj8pyx).
3. Debug primitives (validate, run a pinned revision, duplicate, retry, eval).
4. MCP adapter.

## Out of scope

Giving an agent the ability to publish or delete anything, any token that is not tenant-bound, a Go library facade, a GUI or daemon. See design §2.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `b3c9f3f9` (last commit at or before ticket created 2026-09-20)
- Commits (2):
  - `8e278639` — FEAT-bp59m4: add `kilasflow <verb>`, the agent CLI, as a one-verb-per-operation client of /api/v1
  - `aa307d46` — FEAT-mha6a0: cut the agent-surface implementation tickets from the design
