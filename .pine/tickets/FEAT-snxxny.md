---
id: FEAT-snxxny
title: Test a database credential before a workflow runs
status: done
priority: high
labels:
    - nodes
    - parity
    - sql
deps:
    - FEAT-2f68r8
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T08:28:30Z"
updated: "2026-09-05T12:56:19Z"
---

## Scope

`handlers.Credentials.Register` mounts six operations — `list-credential-types`, `list-credentials`, `create-credential`, `get-credential`, `update-credential`, `delete-credential` (`internal/api/handlers/credentials.go:96-121`) — and not one of them opens a connection. `internal/credentials` has no such capability either: its exported contract is `Lookup`, `List`, `Validate`, `Redacted` and `Split`, which check the shape of a payload and say nothing about whether the target answers. A `postgres` credential with a wrong host, port, `sslMode` or a revoked password is indistinguishable from a correct one until a workflow runs and a node fails.

The machinery already exists and simply has no caller outside the executor. `sqlnode.Open` builds the DSN from credential fields, applies the SQLite guard, calls `db.PingContext` and closes on failure (`internal/sqlnode/sqlnode.go:89-109`) — a connection test in every respect. n8n ships `postgresConnectionTest` and `mysqlConnectionTest`; the credential types they cover are already defined here, alongside `sqlite`, which has no n8n counterpart (`internal/credentials/credentials.go:121-151`).

Two of the pieces a caller needs are deliberately restricted. `Resolve` is the only source of decrypted fields and its comment is explicit — "Resolve returns the decrypted payload for runtime use only" (`internal/repository/credentials.go:27-28`) — so a test endpoint is the first non-runtime caller and that boundary has to be moved on purpose. Error sanitisation lives in `sanitize` (`nodes/database.go:326`), unexported in package `nodes`, so a handler cannot reuse it, while both drivers echo the DSN — password included — on a connection failure.

The exposure has to be sized before the route is added. `NewServer` mounts `RequestID`, `Recover`, `Logger` and `EmbedAuth` and nothing else (`internal/api/server.go:77-83`), so nothing authenticates this API, and SQL targets get no host validation whatsoever — `safehttp` governs HTTP only. A test endpoint therefore hands anyone who can reach the API a connect-anywhere probe with a timing oracle. Embed sessions are covered by construction: `permits` denies everything it does not enumerate (`internal/api/middleware/embed.go:147-151`).

A credential validated only by running a workflow turns the first five minutes of the product into guesswork, and in a white-label embed — where the host application creates credentials on a user's behalf — there is no workflow to run yet. This endpoint is independently valuable, independently testable, and serves all three database nodes without waiting on the operation set.

## Acceptance criteria

- [x] A stored `postgres`, `mysql` or `sqlite` credential returns a reachable or unreachable verdict from one API call, with no workflow existing, proven by handler tests.
- [x] A failing test returns the driver's reason with no credential material in it, proven by a test that stores a known password and asserts its absence from the response body.
- [x] The endpoint applies the same `sqlnode.Guard` the executors receive, so a SQLite credential naming KilasFlow's own database is refused rather than probed, proven by a test.
- [x] An unsaved edit is testable, with placeholder secrets resolving to their stored values and the response naming which fields came from storage, proven by a host-only edit test.
- [x] An embed session is refused with 403, proven by an embed test so a later change to `permits` cannot open the route by accident.
- [x] A target that accepts a connection and never answers yields a verdict within the configured deadline rather than holding the request open, proven by a test.
- [x] A credential type with no connection test returns a documented "not testable" answer rather than a 500, proven by a handler test over `httpBearerAuth`.
- [x] The generated clients carry the new operation with no drift, verified by hand with `pnpm generate:api:check` and `pnpm generate:types:check` and recorded below.

## Outcome

### What Scope described had partly moved

`POST /credentials/{id}/test` already existed when this ticket opened — FEAT-2f68r8 shipped it with the HTTP probe, moved the `Resolve` boundary deliberately, and left `permits` default-denying it. So this is not a new endpoint; it is the half that was missing.

### The connection test

`sqlnode.Test` opens and closes. That is the whole of it, and deliberately: `Open` already builds the DSN from credential fields, applies the SQLite guard and pings, so a credential that gets through it is one a node could use. **Nothing is read and no statement is run** — a probe that could run SQL would be a query endpoint under another name.

`sqlnode.DriverForCredential` holds the credential-type-to-driver map, so the API package never assembles a DSN and never imports `nodes`, which would drag the AI runtime, the code compiler and the HTTP policy behind it.

### A latent hang the move exposed

`sanitize` moved from `nodes` into `sqlnode` as `Sanitize`, as planned, and writing its first direct test found **an infinite loop that had been there all along**. `redactURLCredentials` rewrote the message in place and looped from the start; the replacement contains no space and is still followed by the same `@`, so the next pass matched it again and produced the identical string forever.

It never fired in the node package because pgx does not echo a URL-form DSN — its error names `user=` and `database=` instead — so the scheme was never found and the loop returned on its first pass. Moving the function onto a path where an API endpoint reports a driver's message to a browser is exactly where a spinning core and a hung request would have shown up for the first time. It is now a forward walk that never rescans what it has redacted, with a table covering every DSN form the two drivers emit, including a bare `postgres://` in prose that must not eat the rest of the sentence.

The node-level test that proved the whole path still redacts stays where it is; the unit table is additional rather than a move, because the two prove different things.

### The redaction placeholder

Merged field by field, the way `Update` already merges. **A redacted field with no `credentialId` is refused**, rather than sent as eight bullet characters and blamed on the password — and rather than the mirror-image mistake of falling back to the whole stored record, which reports success for an edit nobody tested. A `credentialId` naming a credential of a different type is refused too.

The verdict carries `resolvedFromStorage`. Without it "it works" is ambiguous in the one case that matters: an edit that changed the host and left the password alone was tested against a value the user cannot see and did not send.

### Untestable is not failed

`untestable` is its own field beside `ok`. "We cannot check this" and "we checked and it is broken" are different answers, and a client drawing a red cross for both would be lying about one of them. It covers a type with no probe (`httpBearerAuth`) and a stored record whose type this server no longer registers.

An unreachable target answers **200 with a negative verdict**: the request succeeded and the target did not. 422 is kept for a payload the catalogue rejects, 404 for a missing credential, 409 for a concurrent test.

### Bounding it

Its own deadline in a one-word `credential` config section, defaulting to ten seconds — short because a person is watching this one, and a probe that takes half a minute to say "unreachable" has already been given up on. The test drives it with a listener that completes the handshake and then says nothing, which is the shape that holds a request open: nothing fails, and the driver waits for a greeting that never comes. It returns in 0.31s against a 300ms deadline.

One in-flight test per credential, 409 otherwise. Not a rate limit — sequential tests are how a credential gets fixed — but without it a few hundred concurrent requests turn one stored credential into a port scanner with the verdict as its oracle. A brand-new payload has no identity yet so it is claimed by type, which means two people in one tenant creating two PostgreSQL credentials at the same moment will make each other wait. That is the deliberate trade: the unsaved route is the one where the caller supplies the host.

**No host allowlist here.** That is V2-p6-5's work, it has to cover the executors too, and half of it landing in the API package is how it ends up applied in one place only.

### A gap the wiring had

`routes.go` handed the credential probe `safehttp.DefaultPolicy()` rather than the instance's own, so a self-hosted install that had opted into private networks still had its probe refuse them — a credential that works would test as unreachable. The policy and the guard now come through `Deps` from the composition root, so testing a credential and using it reach the same set of hosts.

### Clients

```
$ cd web && pnpm generate:api:check   # clean
$ cd sdk && pnpm generate:types:check # clean
```

Both regenerated and re-checked: `test-credential-payload` and the two new models, `resolvedFromStorage` and `untestable` added to the existing verdict as optional fields, so no client breaks. `pnpm check` 1310 files 0 errors, web vitest 113 passing, sdk vitest 23 passing.

**No editor UI consumes this yet** — FEAT-2f68r8 left it that way and this ticket does not change it. The credential form's Test button belongs to whichever ticket owns that form; the endpoint and its clients are ready for it.

## Implementation Plan

Decide first where the test itself lives, because everything else follows. Put it in `internal/sqlnode` as an exported function over a driver, the field map and the guard, not in `internal/api/handlers`: the handler package must never learn to assemble a DSN, and the endpoint and the executor must not be able to disagree about what "reachable" means. Deciding it first also forces the sanitiser question before a handler is built around a copy of it.

Promote `sanitize` out of package `nodes` into `sqlnode` and have `DatabaseExecutor` call the promoted version. Reject copying it into the handler: the redaction has already been tuned once for the schemeless MySQL `user:password@tcp(…)` form (`nodes/database.go:334-341`), and a second copy guarantees the next tuning lands in one of them only. The coverage at `nodes/database_test.go:238` moves with it.

For the route, recommend a stored-credential test at `POST /credentials/{id}/test` and an unsaved-payload test at `POST /credential-types/{type}/test`, split because they take different inputs and different authority. Reject `GET /credentials/{id}/test`: a GET that opens an outbound connection is prefetchable and cacheable, and it is not a read of anything.

The trap is the redaction placeholder. The editor sends `••••••••` back for every stored secret (`internal/credentials/credentials.go:25`) and `Validate` accepts it as a non-empty string, so a handler passing the submitted body straight to `sqlnode.Open` authenticates with eight bullet characters and reports a password failure for a credential that is perfectly good. The mirror-image mistake is worse: falling back to the stored record whenever a field is redacted reports success for an edit never actually tested. Merge field by field as `GORMCredentialStore.Update` already does (`internal/repository/credentials.go:102-110`), and name the fields that came from storage.

Bound the endpoint before shipping it: its own short deadline in configuration rather than the server's, and one in-flight test per credential so a loop cannot turn the instance into a port scanner. Reject building a host allowlist here — that is V2-p6-5's work, it has to cover the executors as well, and half of it landing in the API package is how it ends up applied in one place only.

Answer an unreachable target with 200 and a structured negative verdict rather than an error status: the request succeeded and the target did not, while a 502 says the API failed. Reserve 422 for a payload the catalogue rejects and 404 for a missing credential, as `handler.problem` already does (`internal/api/handlers/credentials.go:208-215`).

**Where the driver mapping lives.** `DatabaseCredentialType` maps node type to credential type (`nodes/database.go:98-109`) and nothing maps credential type to `sqlnode.Driver`. Recommend adding that map in `internal/sqlnode` beside `Driver`, so the API package never imports `nodes` — which would drag `ai`, `runcode` and `safehttp` behind it (`nodes/executors.go:9-14`). This reopens if V2-p4-10 forks `kilasflow.sqlite` off the shared factory, since the credential-type list would then stop being a property of the driver alone.

## References

- Roadmap plan, p4 section, entry V2-p4-7: `.pine/roadmap.md`.
- `internal/api/handlers/credentials.go` — the six registered operations, none of which opens a connection, and `problem`'s status mapping.
- `internal/credentials/credentials.go` — the `postgres`, `mysql` and `sqlite` definitions, `Validate`, and `RedactedValue`.
- `internal/sqlnode/sqlnode.go` — `Open`, `dataSource` and `sqlitePath`: the connection test that exists already and lacks only a caller.
- `internal/repository/credentials.go` — `Resolve`, restricted to runtime use, and `Update`'s field-by-field placeholder merge.
- `nodes/database.go` — `sanitize` and `DatabaseCredentialType`.
- `internal/api/middleware/embed.go` — `permits`, whose default-deny branch already refuses the new route.
- `internal/api/server.go` — the middleware stack, which carries no authentication in front of this API.
- `.pine/tickets/FEAT-a94c8y.md` — V2-p6-5, the guard and host-allowlist work this endpoint must not pre-empt.
- `internal/interop/n8n/corpus/corpus.go` — `SyncCommand`, for reading n8n's own `postgresConnectionTest` from a reference checkout.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `4816f2ed` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `cf72f8d0` — chore(pine): open phase p9 for the Datastore and route database parity to p4
