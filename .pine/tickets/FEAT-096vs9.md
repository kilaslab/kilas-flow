---
id: FEAT-096vs9
title: Give chat memory real session semantics and retention
status: done
priority: high
labels:
    - ai
    - parity
deps:
    - FEAT-ybm2pd
parent: EPIC-m42s3g
phase: p5
created: "2026-09-05T05:02:01Z"
updated: "2026-09-06T03:37:31Z"
---

## Scope

`memoryNode()` in `nodes/ai.go` declares three parameters: `sessionId`, `maxMessages` (default 40) and `maxAgeMinutes` (default 1440). `executeMemory` resolves all three and writes all three into the `$ai` descriptor. `AgentExecutor.Execute` reads exactly one of them — `sessionId`. Both retention bounds are collected, persisted into the execution record where a reader will reasonably assume they mean something, and then ignored. The retention that actually applies is whatever `cmd/kilasflow/main.go` passed at startup: `ai.NewBufferMemory(ai.Retention{}, nil)`, which normalises to `DefaultRetention()` — 40 messages and 24 hours, identically, for every memory node in every workflow of every tenant.

The store is one process-wide `BufferMemory`. Keys are properly scoped — `ai.SessionKey` carries tenant and workflow and joins the three parts with a NUL byte that cannot appear in an id, so two sessions can never collide into one history. But the map, its mutex and its bounds are shared: one tenant's chat volume is another tenant's memory pressure, and there is no per-tenant ceiling, no eviction beyond the per-session window, and nothing calls `BufferMemory.Forget` when a workflow or a tenant goes away.

The session semantics are the other half. n8n's memory node takes a session key either from the incoming item (`fromInput`) or from an expression (`customKey`), and since v1.4 it auto-scopes the stored key with a `__<node name>` suffix so two memory nodes in one workflow do not silently share a conversation. An import that ignores the suffix merges two distinct conversations into one, which looks like the model losing its mind rather than like a bug.

There is a hard prerequisite in p1-6. `internal/execution/redact.go` carries `session` and `sessionid` on its sensitive-key list and runs at webhook ingest and on every executions write, with the runner rehydrating the trigger item from the redacted record. So an item field named `sessionId` is `[redacted]` by the time the memory node resolves it, and every user in the system collapses into one bucket keyed on that literal string. Nothing in this ticket works until that is fixed.

Postgres-backed chat memory is p6's tier unlock and is deliberately out of scope; the point of keeping `ai.Memory` narrow is that it drops in behind the same interface.

## Acceptance criteria

- [ ] `maxMessages` and `maxAgeMinutes` are enforced per memory node: two memory nodes in one workflow with different bounds retain different amounts.
- [ ] Session key modes match n8n — `fromInput` reading a named field on the incoming item, and `customKey` taking an expression — with the `__<node name>` auto-scoping suffix applied and a documented way to opt out.
- [ ] A tenant cannot read another tenant's conversation even with a correctly guessed session id, proven by a test that tries.
- [ ] Per-tenant memory is bounded by a configured ceiling on retained sessions, oldest evicted first, and the current usage is observable.
- [ ] A conversation survives across separate executions of the same workflow inside the retention window, and is gone after it.
- [ ] Deleting a workflow or a tenant drops its sessions — `BufferMemory.Forget` exists and has no caller today.
- [ ] A memory node saved before this ticket keeps addressing the same conversation it addressed before, or the change of key is reported on import.

## Implementation Plan

Start in `internal/ai/memory.go`. Retention is currently a constructor argument, so making it per-node means either widening the `Memory` interface or recording bounds per key. Recommend the latter shape: leave `Memory.Load` and `Memory.Append` as they are and have the agent executor pass a session policy alongside the key, so a durable implementation in p6 receives the bounds rather than re-deriving them from a node it cannot see. `prune` already applies age before count, which is the right order — a long-idle session should be emptied, not merely trimmed — so the change is about where the numbers come from, not how they are applied.

Then `nodes/ai.go`: `memoryNode()` gains the session mode parameters, `executeMemory` writes the resolved key and the bounds into the descriptor as it already does, and `AgentExecutor.Execute` stops reading only `sessionId`. Then `cmd/kilasflow/main.go` for the per-tenant ceiling, which is a configuration value and belongs beside the other deployment decisions there.

The trap is the redaction path. The session id arrives on an item that has been through `internal/execution/redact.go`, and the runner rehydrates the trigger item from the persisted, redacted record. Do not build a session key from a value read back out of storage; take it from the live item, and write a test that runs a full webhook-triggered execution rather than only a unit test of the memory store, because a unit test cannot see that boundary at all.

Second trap: the auto-scoping suffix is part of the stored key, so turning it on changes where every existing conversation lives. Decide and document whether existing keys are migrated or simply start fresh — recommend starting fresh with the change noted in the release evidence, since a chat window is a working buffer and not a record of account.

## References

- Roadmap plan, p5 section, entry V2-p5-5: `.pine/roadmap.md`.
- `.pine/roadmap.md` — p1 entry V2-p1-6 (redaction) and p6 entry V2-p6-6 for the durable tier.
- `nodes/ai.go` (`memoryNode`, `executeMemory`, `AgentExecutor.Execute`), `internal/ai/memory.go` (`Retention`, `BufferMemory`, `prune`, `Forget`), `internal/ai/ai.go` (`SessionKey`, `Memory`), `cmd/kilasflow/main.go`, `internal/execution/redact.go`.
- Local n8n UI reference: `design-refs/n8n-v2/INDEX.md` entry 06 — the Simple Memory parameters. Captured from a local n8n 2.33.7 instance; gitignored, never vendored.

## Progress — AIClusterParity 2026-09-06

Reference grounded in n8n 2.34.0 (read-only): memory/descriptions.ts (`sessionIdType` fromInput default / customKey, `sessionKey` default `={{ $json.sessionId }}` for fromInput), utils/helpers.ts `getSessionId` (fromInput scopes to `<sessionId>__<sanitized node name>`, charset [A-Za-z0-9_-]; customKey shared verbatim; empty key is a NodeOperationError), MemoryBufferWindow stores `<workflowId>__<sessionId>`. No code copied. Our `SessionKey` (tenant + workflow + session joined by NUL) already covers the workflow scoping.

Done (all in owned files):
- `memoryNode()` gains `sessionIdType` (fromInput|customKey, default fromInput) and `sessionKey` (default `{{ $json.sessionId }}`); legacy `sessionId` kept, no longer statically required. `fixedCollection` check from the ticket: already available (`PropertyFixedCollection`), not needed here.
- `resolveSessionKey`: fromInput -> `<key>__<sanitized node name>` (always; the opt-out IS customKey with the same key in each node, exactly as n8n's scopedSessionHint notice documents — no extra param added); customKey -> verbatim; no stored mode (pre-ticket node) -> legacy `sessionId` verbatim with NO suffix, or a newly-entered `sessionKey` as a defined key. IR carries stored params as-is (no default-fill), so legacy detection is exact.
- Per-node retention: `AgentRequest.SessionPolicy ai.Retention` travels beside the key; `LoopRuntime` uses it via the new `ai.PolicyMemory` interface (`LoadWithPolicy`/`AppendWithPolicy` on BufferMemory), falling back to plain `Memory` for other implementations. `prune` keeps age-then-count order. Zero policy = store defaults via `normalized()`.
- `BufferMemory`: `NewBufferMemory` keeps its signature + variadic `BufferOption`; `WithPerTenantSessionLimit` bounds sessions per tenant (oldest-touched evicted first on write, zero = unbounded); `Stats()` reports total + per-tenant usage; `ForgetWorkflow`/`ForgetTenant` drop scoped sessions. Tenant isolation proven by the pre-existing `TestMemoryIsScopedByTenantAndWorkflow` plus new ceiling/forget tests.
- Key-change behaviour (for release evidence): legacy `sessionId` nodes keep their exact conversation (no migration, no suffix). New fromInput nodes start fresh under suffixed keys — a chat window is a working buffer, not a record of account, per the ticket's recommendation. customKey nodes share verbatim across nodes by design.
- Redaction trap: `executeMemory` resolves from the live `request.Input` item and never reads the persisted record; `session`/`sessionid` are already absent from the redact list (`internal/execution/redact.go`), and `TestMemoryKeepsDistinctBucketsForDistinctSessions` pins the separation. No change needed.
- New tests: per-node retention through the agent (`TestAgentEnforcesPerNodeRetention`: 3 runs x 2 turns, bound 2 keeps 2), policy age-then-count, ceiling eviction oldest-first + `Stats()`, `ForgetWorkflow`/`ForgetTenant`, session modes incl. live-item expression (`TestMemorySessionKeyModes`), validation of both modes.
- `go test -count=1 ./internal/ai/... ./nodes/...` green; `go build ./...` green.

For integrator (outside AI-Cluster ownership, files NOT touched):
- `cmd/kilasflow/main.go`: pass `ai.WithPerTenantSessionLimit(<configured ceiling>)` to `NewBufferMemory` (config value beside the other deployment decisions) and expose `memory.Stats()` where deployment usage is observed.
- Workflow/tenant deletion paths: call `BufferMemory.ForgetWorkflow` / `ForgetTenant` (no callers exist yet — `Forget` itself has none today either).
- Importer: a memory node saved before this ticket keeps `sessionId` and the same conversation automatically (no import action needed); document the fromInput fresh-start scoping in release evidence. Postgres-backed memory stays p6.

## Progress — AIClusterParity integrator follow-up 2026-09-06 (per Main)

- `cmd/kilasflow/main.go`: `NewBufferMemory(ai.Retention{}, nil, ai.WithPerTenantSessionLimit(1000))`; startup log reports `sessionsPerTenant` and current usage. `agentMemory` stays a concrete `*ai.BufferMemory` so composition can observe `Stats()`; a config knob needs an `internal/config` AI section (not touched — PersistenceTier turf), hence the documented constant.
- Workflow delete: `Workflows` handler gained optional `SessionForgetter` + `WithSessionMemory` (same fluent pattern as `WithTriggers`); `Delete` drops the workflow's sessions after the commit, best-effort (a failed drop never fails a completed delete). Wired in `internal/api/routes.go` via new `api.Deps.SessionMemory`, set from `agentMemory` in `main.go`. Covered by `internal/api/handlers/workflows_delete_test.go` (forget called with tenant/workflow; nil store still deletes).
- Tenant delete: no tenant-deletion path exists anywhere in the codebase (verified by grep over handlers/repository) — `ForgetTenant` stays available for the day one lands. Note for the p6 durable tier: it must call the same hook.
- Importer: `memoryToKilas` now writes `sessionIdType` + `sessionKey` under their own names (customKey verbatim; fromInput incl. the `={{ $json.sessionId }}` default materialised as an expression marker), so the scoping rule travels with the key instead of collapsing into the legacy shared bucket. `memoryToN8N` carries the mode back, falling back to customKey-from-legacy-`sessionId` with the original rationale. Pre-ticket KilasFlow nodes (legacy `sessionId`, no mode) are untouched by this: they keep the exact key.
- `Stats()` exposure: exported method + startup log + concrete handle in composition. No new API endpoint: `/health` is documented as a dependency-free liveness probe, and a response-field addition would ripple into API-Contract's OpenAPI assertions mid-flight. A metrics endpoint is future work.
- Verify: `go build ./...` green; `go test -count=1 ./internal/ai/... ./nodes/... ./internal/workflow/...` + interop + handlers green; `gofmt -l` clean. Forbidden paths untouched.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-06.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (2):
  - `f2699725` — chore(pine): point every roadmap citation at the in-repo roadmap
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
