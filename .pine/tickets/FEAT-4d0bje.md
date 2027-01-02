---
id: FEAT-4d0bje
title: Apply a network policy and domain scoping to database targets
status: done
priority: high
labels:
    - persistence
    - security
    - tier
parent: EPIC-m42s3g
phase: p6
created: "2026-09-05T08:28:30Z"
updated: "2026-09-06T03:37:32Z"
---

## Scope

`postgresDSN` at `internal/sqlnode/sqlnode.go:129` and `mysqlDSN` at line 150 assemble a DSN out of credential fields and return it. Neither takes the `Guard` argument `sqlitePath` takes — `dataSource` at line 112 hands the guard to the SQLite branch alone — and neither inspects the host; `Open` then calls `sql.Open` and `PingContext` against whatever address came out. A tenant who creates a `postgres` credential with `host: 127.0.0.1`, `port: 5432` and `database: kilasflow` therefore reads `credentials`, `workflows` and every execution payload in the installation, and the same credential reaches `169.254.169.254` or any neighbouring internal service. `internal/safehttp` exists to stop precisely this and governs HTTP only — nothing in `internal/sqlnode` imports it.

`Credential.AllowedDomains` is enforced in exactly one place in the product: `nodes/http.go:322-324`, where the HTTP executor builds a `credentials.Record` and calls `AllowsHost` before applying the credential. `nodes/database.go` never reads the field, although the resolver supplies it at `internal/engine/service.go:352` and `Execute` already holds it. The documentation at `internal/engine/runner.go:52-54` claims that keeping resolution behind `CredentialResolver` "lets the runtime enforce tenant ownership, type, and domain scope in one place" — tenant is enforced there, type is enforced per node, and domain scope is enforced nowhere at all for a database credential.

The gap is advertised to operators rather than hidden from them. The credentials editor renders an "Allowed hosts" input for every type, the database ones included, captioned "Comma separated. Leave empty to allow any host." (`web/src/routes/(dashboard)/credentials/+page.svelte:211-213`), and the API calls it "Hosts this credential may be sent to. Empty means unrestricted." (`internal/api/handlers/credentials.go:57`). An operator who types `db.partner.test` into a PostgreSQL credential has stored a string.

This is a different axis from V2-p6-5, which widens `sqlnode.Guard` so a credential resolving to KilasFlow's own database is refused on every driver. That answers whether one named target is forbidden; this ticket answers which addresses may be dialled at all, and where a credential may be sent. A guard that knows a single forbidden target still permits the metadata service, the host application's database and every neighbour — which is why the HTTP surface carries a policy and not a denylist.

## Acceptance criteria

- [x] A database credential resolving to a loopback, private, link-local, shared-address-space or reserved address is refused before any statement runs, with the reason `safehttp.Policy.CheckAddress` reports, proven by tests per driver.
- [x] The refusal is made against the resolved address at dial time rather than the credential's `host` text, so a hostname resolving to `127.0.0.1` is refused, proven by a test supplying its own resolver.
- [x] `AllowedDomains` is enforced for `postgres` and `mysql` credentials, so a credential scoped to `db.partner.test` cannot open a connection to any other host, proven by a node-level test.
- [x] A `sqlite` credential saved with a non-empty `AllowedDomains` is rejected at save time, because a file path has no host and a silently ignored scope is the defect this ticket exists to remove.
- [x] One configured egress policy governs HTTP and database targets alike, so `allow_private_networks: true` permits a private database and `false` refuses it, proven by a configuration test.
- [x] A MySQL connection failure still redacts the password after the dialler change, proven by a test exercising `sanitize` in `nodes/database.go` rather than only `internal/sqlnode`.
- [x] Every refusal reports `sqlnode.ErrForbiddenTarget` with the address and the reason and never the DSN, proven by tests across all three drivers.
- [x] `make smoke-postgres` is run by hand and its output recorded on this ticket: a workflow whose PostgreSQL credential names a loopback address fails with the policy's message, while the same workflow against the Compose service succeeds.

## Implementation Plan

Start with the credential scope, because it needs no driver change and closes the operator-facing lie on its own. `Execute` already holds `resolved.AllowedDomains` at `nodes/database.go:180-186`, and `Record.AllowsHost` at `internal/credentials/credentials.go:48` already implements the matching rules the HTTP node uses, wildcards included. Check the configured host before calling `sqlnode.Open`, exactly as `nodes/http.go` does, and the two surfaces stop disagreeing about what the field means.

**Put the address check in a dialler, not a pre-flight.** Recommend the dialler and reject a pre-flight-only check: `sql.Open` is lazy, the pool reconnects on its own, and a name that resolves to a public address when checked can resolve to a loopback address when dialled — the rebinding case `safehttp.NewClient` already handles at `internal/safehttp/safehttp.go:162-188` by checking every resolved IP immediately before the socket opens. A pre-flight is still worth keeping for its clearer message, but it is not the control.

Both hooks exist in the pinned versions. `github.com/jackc/pgx/v5@v5.10.0` carries `pgconn.Config.DialFunc` (`pgconn/config.go:42`), reachable by replacing `sql.Open("pgx", dsn)` with `pgx.ParseConfig` plus `stdlib.OpenDB` (`stdlib/sql.go:228`). `github.com/go-sql-driver/mysql@v1.9.3` exposes `RegisterDialContext` (`driver.go:49`), a package-global map keyed by network name. SQLite dials nothing, which is why its scope check belongs at credential-save time instead.

The trap is the MySQL network name. `mysqlDSN` emits `@tcp(host:port)`, and `sanitize` at `nodes/database.go:335` finds the password to redact by searching the error text for the literal `@tcp(`. Registering the checked dialler under a fresh network name turns every MySQL connection error into a disclosure of the password the credential store has just decrypted, and nothing fails, because `TestPostgresAndMySQLFailToConnectWithoutLeakingTheirPassword` at `internal/sqlnode/sqlnode_test.go:295` exercises `sqlnode` and never `sanitize`. Keep the network named `tcp` — defensible, since the policy is a process policy and per-credential scope is checked before the dial — or change `sanitize` and its coverage in the same commit.

One correction to record while in this file: `hostPort` at `internal/sqlnode/sqlnode.go:160` silently substitutes the default port when the credential's `port` field does not parse as an integer, so `5432x` connects to 5432. A policy reading credential fields is told the wrong port; one reading the address handed to the dialler is told the truth.

Settle the configuration shape rather than leaving it to whichever ticket lands first. Recommend one policy value for both surfaces: `outbound` becomes the process's egress policy for HTTP and SQL alike, because two switches is how an install ends up with request forgery closed on one surface and open on the other, and that section name is already the single word `envKeyToPath` at `internal/config/config.go:241` requires. What would reopen it is a real deployment that must call a private HTTP service while being denied a private database — or V2-p6-5 landing its own `sqlnode` section first, in which case this ticket adopts that section and defaults it from `outbound`.

## References

- Roadmap plan, p6 section, entry V2-p6-8: `.pine/roadmap.md`.
- `internal/sqlnode/sqlnode.go` — `Open` at line 89, `dataSource` at line 112, `postgresDSN` at line 129, `mysqlDSN` at line 150 and `hostPort` at line 160, none of which take the guard or check a host.
- `internal/safehttp/safehttp.go` — `Policy.CheckAddress` at line 96, `blockedReason` at line 109, and the dial-time check inside `NewClient` at lines 162-188, the control to reuse.
- `nodes/http.go` — lines 322-324, the only place in the product where `AllowedDomains` is enforced.
- `nodes/database.go` — `Execute` at line 172, which holds `resolved.AllowedDomains` and ignores it, and `sanitize` at line 326 with its `@tcp(` match at line 335.
- `internal/credentials/credentials.go` — `Record.AllowsHost` at line 48 and the `postgres`, `mysql` and `sqlite` type definitions at lines 121-151.
- `internal/engine/runner.go` — the `CredentialResolver` documentation at lines 52-54 claiming domain scope is enforced in one place, and `Credential` at line 60.
- `web/src/routes/(dashboard)/credentials/+page.svelte` — lines 211-213, the "Allowed hosts" input rendered for every credential type including the database ones.
- `internal/config/config.go` — `OutboundHTTP` at line 78 and `envKeyToPath` at line 241, whose first-underscore cut forces a one-word section name.
- `internal/sqlnode/sqlnode_test.go` — line 295, the password-redaction test the dialler change must not quietly invalidate.

## Progress (PersistenceTier, 2026-09-06)

Status: doing. Mechanism implemented within Persistence ownership
(`internal/sqlnode`, no config-shape change); caller wiring below is for the
nodes/main owners.

Done in `internal/sqlnode/sqlnode.go`:
- `Guard` gains `Policy safehttp.Policy` (process egress, zero value denies
  private), `AllowedDomains []string` (per-credential scope, empty =
  unrestricted) and `LookupIPAddr` (resolver seam; nil = system).
- `dataSource`/`hostPort` removed; `openDatabase` dispatches to
  `openPostgres`/`openMySQL`/sqlite. Both network drivers run `checkTarget`
  pre-flight (credential scope via `credentials.Record.AllowsHost`, process
  `allowed_hosts` via `Policy.CheckURL` with identical semantics, then every
  resolved IP via `CheckEndpointAddress`) and dial through a guarded dialler.
- Dial-time is the control: pgx via `ParseConfig` + `LookupFunc` (guard
  resolver — pgconn resolves before dialling, found by test) + `DialFunc`
  checking the exact address; mysql via `ParseDSN` + per-connection
  `Config.DialFunc` + `NewConnector` + `sql.OpenDB` — no global
  `RegisterDialContext`, DSN keeps `@tcp(host:port)` so `Sanitize` still
  redacts. Rebinding proven by test (public at check, loopback at dial).
- `hostPort` correction applied: `splitHostPort` refuses an unparsable or
  out-of-range port instead of substituting the default.
- sqlite + non-empty `AllowedDomains` refused in `sqlitePath` (a file has no
  host). Save-time rejection belongs to the credential endpoint (not owned).
- Every refusal is `ErrForbiddenTarget` with host/address + reason, never
  the DSN.

Tests (`internal/sqlnode/policy_test.go`, all passing): loopback refused per
driver; metadata IP refused (link-local); resolved-address via own resolver;
rebind at dial time; `AllowedPrivateEndpoints` admits one loopback dial;
`allow_private_networks: true` dials (and still redacts the password —
restores the driver-echo coverage default-deny bypasses); process
`allowed_hosts` scopes targets; credential `AllowedDomains` (+ wildcard)
scopes targets; sqlite scope refused; bad port refused.

NOT done here — needs owners (do not expand, per batch non-goals):
- `nodes/database.go` (+ `postgres_v2.go`): pass `resolved.AllowedDomains`
  into `Guard` before `sqlnode.Open`; node-level AllowedDomains test. Note
  `TestDatabaseNodeReportsAFailingStatementWithoutLeakingTheCredential`
  still passes (127.0.0.1:1 now refused pre-dial; assertions hold).
- `cmd/kilasflow/main.go` `databaseGuard`: fill `Guard.Policy` from
  `outboundPolicy(cfg.Outbound)` (one policy for HTTP + SQL) and thread to
  the credential test endpoint; sqlite save-time scope rejection in
  `internal/api`/credentials validation.
- `nodes/database.go` `sanitize` coverage for the MySQL dialler change.
- `make smoke-postgres` by hand: not run — no local PG/compose here, and
  reaching loopback services would mean punching the very policy holes this
  ticket closes. Manual step: workflow with loopback PG credential must fail
  with the policy message; Compose-service workflow must succeed.

## Progress (PolicyWiring, 2026-09-06)

Caller wiring done. No mechanism or policy-semantics changes; `internal/sqlnode`
untouched. `go test ./nodes/ ./internal/api/... ./cmd/...` green; gofmt clean
on all touched files.

- `nodes/database.go` `Execute`: copies `executor.guard`, fills
  `AllowedDomains` from `resolved`, and pre-flights `resolved.AllowsHost(host)`
  (same message shape as the AI/HTTP surfaces, wildcards included; sqlite has
  no host and falls through to `sqlnode`, which refuses it). Refusals wrap
  `sqlnode.ErrForbiddenTarget`.
- Same gate in `nodes/postgres_v2.go` `Execute` (before statement building) and
  the scoped guard passed to its `sqlnode.Open`.
- Chain fix found while testing: `sqlnode.Sanitize` flattens errors to a
  string, dropping `ErrForbiddenTarget` at the node boundary. Both executors
  now pass refusals through unwrapped (refusals never carry the DSN, proven by
  the mechanism's `assertForbidden`) and sanitize everything else.
- `cmd/kilasflow/main.go`: `sqlGuard.Policy = outboundPolicy(cfg.Outbound)`
  right after `databaseGuard` — one process egress policy for HTTP + SQL.
  Nothing else in `main.go` touched. The credential test endpoint already
  receives this guard via `Deps.DatabaseGuard`.
- `internal/api/handlers/credentials.go`: `Create`/`Update` reject a sqlite
  credential with a non-empty scope (422; `Update` resolves the stored type
  when the body omits it, since the type is immutable). `probe` narrows a copy
  of the guard to `record.AllowedDomains`, so a test verdict can no longer
  report reachable for a target a node refuses.
- Tests: `TestDatabaseExecutorsEnforceTheCredentialDomainScope` (v1,
  postgres+mysql, out-of-scope refused with host named + `ErrForbiddenTarget`
  + no password, in-scope falls through to the policy refusal),
  `TestV2DatabaseExecutorsEnforceTheCredentialDomainScope`,
  `TestDatabaseNodeRedactsAMySQLPasswordOnConnectionFailure` (permissive guard
  so the driver actually dials and echoes; node error carries no password and
  is not a policy refusal), `TestASQLiteCredentialCannotBeSavedWithAllowedDomains`
  (create 422, typeless update 422, postgres-with-scope 201),
  `TestOneEgressPolicyGovernsDatabaseTargets` (allow_private_networks true
  dials / false refuses with `ErrForbiddenTarget`, built exactly as `run()`
  builds it).
- Incidental: `TestOnlyOneTestOfACredentialRunsAtATime` was already broken by
  the mechanism change (default-deny refuses the loopback pre-dial, so the
  first probe never hangs and no 409 follows). Fixed by giving that test a
  guard admitting `127.0.0.1:<listener-port>` — test-only change.
- `hostPort`: verified, no fix needed — `splitHostPort` refuses unparsable
  ports (`TestAnUnparsablePortIsRefused` passes).

## Smoke (PolicyWiring, 2026-09-06) — criterion recorded

PG was reachable (docker daemon up, `postgres:17-alpine` present), so this ran
for real: PG container with `127.0.0.1:5433:5432`, stock binary from this tree
on sqlite storage, `KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=127.0.0.1:5433`.
Two manual workflows, each manual -> postgres-v1 `SELECT 1 AS one`:

- Loopback credential (`127.0.0.1:5432`): execution **failed** with the
  policy's message —
  `node "Postgres": postgres connection failed: database target is not
  allowed: postgres host "127.0.0.1" resolved to 127.0.0.1: request target is
  not allowed: loopback address 127.0.0.1`.
- Compose-PG credential (`127.0.0.1:5433`, the admitted endpoint): execution
  **succeeded**, output `{"one": 1}`, `error: null`.

Topology note: the app ran on the host rather than inside the Compose network
(stock `make smoke-postgres` proves the image, not the policy), so the "Compose
service" leg is the published PG port admitted as the single private endpoint —
the exact `AllowedPrivateEndpoints` shape the ticket recommends over
`allow_private_networks: true`. First attempt used a nonexistent `ada` user and
proved the dial was admitted (SASL failure, no policy refusal); reran with the
`kilasflow` superuser for the success leg.

Every acceptance criterion above now has a proof cited here. Status stays
`doing` for the main agent to flip after project-wide validation.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-06.

- Base: `4816f2ed` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `cf72f8d0` — chore(pine): open phase p9 for the Datastore and route database parity to p4
