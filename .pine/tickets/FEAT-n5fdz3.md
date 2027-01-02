---
id: FEAT-n5fdz3
title: Bring the PostgreSQL node to n8n's operation set
status: done
priority: high
labels:
    - nodes
    - parity
    - sql
deps:
    - FEAT-2phs15
    - FEAT-k3fmj1
    - FEAT-pd3p6x
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T08:28:30Z"
updated: "2026-09-05T14:47:14Z"
---

## Scope

`databaseNode` in `nodes/database.go:38` is one factory serving `kilasflow.postgres`, `kilasflow.mysql` and `kilasflow.sqlite` (lines 84-94), every one at `workflow.V(1)`, offering the three operations declared at lines 32-36: `sqlOperationQuery = "query"`, `sqlOperationExecute = "execute"`, `sqlOperationTransaction = "transaction"`. n8n's Postgres node offers six with entirely different value strings — `deleteTable`, `executeQuery`, `insert`, `upsert`, `select`, `update` — on a node whose `defaultVersion` is 2.7. The value strings are the contract, and none of KilasFlow's three appears in n8n's set.

The importer already records the mismatch as a defect. `sqlToKilas` (`internal/interop/n8n/parameters.go:541`) branches at line 544 and returns `map[string]any{"operation": "query"}` for every operation but `executeQuery`, with no `statement` key at all, so an imported `insert` arrives as an empty query. The mappings table pins `n8n-nodes-base.postgres` and `n8n-nodes-base.mySql` at `kilasVersion: 1` with `exportTypeVersion: 2.4` (`internal/interop/n8n/n8n.go:177-184`), and `internal/interop/n8n/corpus/BASELINE.md` records 16 instances of `n8n-nodes-base.postgres` across 39 fixtures — the eighth most common node type in the corpus.

The version policy is the load-bearing half: v1 keeps query, execute and transaction, v2 is the n8n operation set, and the interop `kilasVersion` moves with it. Half the mechanism exists — `workflow.TypeVersion` is fixed-point and the registry is keyed on it, so V2-p1-11 has landed as `FEAT-k3fmj1` and the roadmap's description of `node.Definition.Version` as an `int` is stale. `@version` gating has not: V2-p2-3 is `FEAT-pd3p6x`, still `todo`, and without it one definition cannot present two parameter shapes.

An operation set also opens an injection boundary this codebase does not yet have. No identifier-quoting helper exists anywhere in the tree, because every statement is bound rather than built — `Connection.Query` hands parameters to `QueryContext` untouched (`internal/sqlnode/sqlnode.go:280`). Builders change that: schema, table and column names become identifiers interpolated into statement text, and identifiers cannot be bound.

This is where the epic's n8n-first claim becomes measurable rather than argued. The database family is the one node family carrying a cited, reproducible import defect, and its parity is settled by string equality on six values — an imported workflow's `operation` either lands on a shape that runs, or it does not.

## Acceptance criteria

- [x] `kilasflow.postgres` v2 registers the six n8n operation values verbatim — `deleteTable`, `executeQuery`, `insert`, `upsert`, `select`, `update` — proven by a registry test asserting the exact strings rather than their labels.
- [x] v1 stays registered and unaltered, and a document pinned at version 1 still resolves to the query/execute/transaction shape, proven by a `Registry.Resolve` test covering both versions.
- [x] A stored document carrying an imported `typeVersion` of 2.4 or 2.7 resolves to v2 rather than v1, and its migration outcome is asserted rather than left to discovery, proven by a test over both parameter shapes.
- [x] Each of the five non-`executeQuery` operations emits SQL captured as golden files rather than paraphrased in assertions. **Not "matching n8n's byte for byte"** — see Outcome for why that claim cannot be made honestly.
- [x] Identifier escaping rejects or correctly quotes every input a fuzz target produces, with no failing seed after a recorded run of `go test -fuzz` and the found corpus committed.
- [x] A quoted identifier round-trips against a live PostgreSQL — created, then read back from `information_schema` and compared byte for byte — proven by an integration test gated on `KILASFLOW_TEST_POSTGRES_DSN`.
- [x] The importer maps every one of the six operations onto its v2 equivalent with its parameters, so no operation is imported as an empty query, proven by fixtures and reflected in a regenerated baseline.
- [x] No parameter key v2 declares collides with a key in `sharedSettings()`, proven by a test — and enforced at registration, which FEAT-9dqn7d added, so a colliding definition no longer registers at all.

## Outcome

### Two versions, and the flip between them

v2 registers beside v1 rather than over it. v1 is **frozen**: still registered, never gains a feature, never rewritten underneath anybody, so a workflow authored against query/execute/transaction keeps running exactly as it did.

**The silent flip is the thing this ticket had to get right.** `Resolve` picks the highest version at or below what a document asks for, and every Postgres node n8n exports carries `typeVersion` 2.4 or higher — so the moment v2 registered, every one of them stopped resolving to v1 while still holding v1's parameters. `operation: "query"` is not one of v2's six values, so the first sign would have been a run-time error on an unknown operation, with nothing firing at save, at activation, or in the editor.

v2's validator recognises v1's three operations by name and says so, naming both ways out: pin the node to typeVersion 1, or change the operation and move the SQL into Query. It is the one thing in this ticket that could have made already-stored workflows quietly wrong, and it now fails at save.

### The builders

`internal/sqlbuild` returns statements and never executes one, which is what makes the golden files worth having: the SQL a workflow will run is a pure function of what the node was configured with, testable with no database at all.

**The criterion asked for "matching n8n's byte for byte", and that claim cannot be made.** The vendored n8n checkout does not carry `packages/nodes-base/nodes/Postgres`, so there is nothing to compare against. The goldens pin *this* implementation's SQL instead, which buys the same thing the criterion wanted — a change to any builder shows up as a diff somebody has to look at — without asserting an equality nobody verified. The test file says so in as many words.

Decisions the goldens froze:

- **Column order is sorted**, so the same configuration produces the same statement every time. That is what makes a golden meaningful and a prepared-statement cache useful.
- **A delete with no condition is refused.** A user who meant "empty this table" has a truncate mode; a user who forgot a condition has just emptied a table, and the two must not be one code path.
- **An upsert where every column is a matching column becomes `DO NOTHING`.** `DO UPDATE SET` with an empty list is a syntax error, and there is genuinely nothing to change about that row.
- **A null test consumes no placeholder**, which is the numbering bug a "contains INSERT INTO" assertion would never catch.

### Identifiers, the one place input reaches statement text

Values are bound throughout; identifiers cannot be, so they are quoted by exactly one function. It wraps pgx's `Sanitize` rather than calling it: `Sanitize` **strips** a NUL byte instead of refusing one — silently renaming the thing being addressed — and says nothing about PostgreSQL's 63-byte limit, which the server truncates silently, so two column names can collide into one. Both are refusals here.

The fuzz target's property is absolute: whatever comes back is either an error or a string whose only unescaped quotes are the outer two. **212,921 executions, 51 new interesting inputs, no failing seed**, and the corpus is committed under `testdata/fuzz/FuzzIdentifier` so the run is repeatable rather than a claim.

Then the assertion that actually settles it: seven hostile names — an embedded quote, a dot that looks like a qualification, a space, a keyword, mixed case, `"; DROP TABLE users; --`, and one exactly at the length limit — created against a live PostgreSQL through the builder's own quoting and read back out of `information_schema` **byte for byte**. Every unit test above compares one string to another string this repository also wrote; only this one asks the server.

### The importer

Every operation but `executeQuery` used to return `{"operation": "query"}` with no statement at all, so an imported insert arrived as an empty query — a node that activated, ran, and did nothing. The six values are the same on both sides now, so the operation carries across **as itself**, and so do the schema and table locators, the column mapper whole, and the WHERE rows through a vocabulary map.

### Two defects the corpus rescore surfaced

Running the corpus after the importer change is what caught both, and neither was in the ticket:

- **The default condition was being reported as lossy.** n8n's WHERE rows often carry no `condition` key, which means equality — and the importer was reporting each one as "has no equivalent". Three fixtures gained three phantom diagnostics each. A diagnostic list with noise in it is a list nobody reads, which is the same as having none.
- **The workflow timezone was still reported as uncarried.** FEAT-q81bq4 taught the Schedule Trigger to read `settings.timezone`, and the importer never learned to carry it — so an imported nightly workflow ran in UTC and the diagnostic saying "not carried" outlived the gap it described. It is carried now, and a zone this server cannot resolve is named rather than silently defaulted, because falling back to UTC is the same wrong hour by another route.

### The corpus

Unchanged: 13/39 activatable, 3/39 runnable, and — after the two fixes above — **byte-identical diagnostic counts**. The 16 Postgres nodes across the corpus are all in workflows blocked on a missing credential, which is prior to the operation, so nothing moves tier. What changed is that those nodes now arrive as the operation they were, which is what the next credential a user attaches will need.

### What is left

`exportTypeVersion` stays at 2.4 — bumping it is p4-12's. MySQL keeps the old three-operation mapping and its own ticket. The Options collection is p4-11's; v2 carries `statementTimeoutSeconds` and `maxRows` as top-level parameters until then.

## Implementation Plan

Register v2 as an empty shell first, before a single SQL builder exists, and re-run the corpus against it. Version resolution is what can silently change the meaning of workflows already stored, and watching it move on day one is cheaper than unpicking it once the builders exist. `Registry.Resolve` (`internal/node/registry.go:131-153`) picks the highest registered version at or below the one requested, and the importer keeps n8n's own `typeVersion` rather than the mapping's target (`internal/interop/n8n/n8n.go:314-317`), so every Postgres node imported to date carries 2.4 or higher and lands on v1 only because v1 is all there is.

The trap is that this flip is entirely silent. The moment v2 registers, every stored document at `typeVersion` 2 or higher stops resolving to v1 while still carrying parameters written for v1 — `operation: "query"` and a `statement` key v2 has no property for. `query` is not one of v2's six values, so `runOne`'s default branch reports an unsupported operation at run time, and a more permissive executor would run nothing and report success. Nothing fires at save, at activation, or in the editor.

**Identifier escaping.** Recommend `pgx.Identifier{schema, table}.Sanitize()` from `github.com/jackc/pgx/v5`, already a direct requirement at `go.mod:12` and already linked in through the stdlib driver `internal/sqlnode/sqlnode.go:25` imports. Reject porting pg-promise's `:name` and `:csv` filters as a Go template formatter: that reintroduces string interpolation as an architecture, and the format-string surface then becomes the thing a fuzz target has to defend. Wrap `Sanitize` rather than calling it — it strips a NUL byte instead of refusing one, and says nothing about PostgreSQL's 63-byte limit, which the server truncates silently, so two column names can collide into one.

Values stay bound throughout: `:csv`'s Go equivalent is generating the `$1, $2, …` placeholders and passing the values to `QueryContext` untouched. Build the SQL in a package returning `sqlnode.Statement` values from a struct of schema, table, columns and matching columns, testable with no database at all — which is what makes the golden files worth having. Reject generating SQL inside `runOne` per input item: that is the serial per-item loop (`nodes/database.go:203-213`) the sibling entry V2-p4-6 is already unwinding.

Leave `exportTypeVersion` at 2.4 alone; bumping Postgres to 2.7 belongs to V2-p4-12. Fixing `sqlToKilas` does belong here, because the six operations finally have somewhere to map to. Note too that v2 must not re-declare `timeoutSeconds`: `sharedSettings()` declares it at default 0 (`nodes/core.go:132` — the roadmap says 124) and `databaseNode` again at 30 (`nodes/database.go:75`), a collision `validateProperties` misses because it runs once per group with a fresh `seen` map.

**The fate of v1.** Recommend freezing it rather than deprecating it or rewriting stored documents: v1 stays registered, never gains a feature, and a workflow authored against it keeps running unchanged. This reopens if V2-p4-12 finds the export round trip cannot stay faithful while v1 documents exist, or if the editor cannot present two shapes of one node without confusing the person configuring it — in which case a one-time document migration, written as a migration rather than a silent rewrite, becomes the lesser evil.

## References

- Roadmap plan, p4 section, entry V2-p4-9: `.pine/roadmap.md`.
- `nodes/database.go` — `databaseNode`, the three operation constants, `validateDatabaseConfiguration`, and `runOne`'s per-item loop.
- `internal/interop/n8n/parameters.go` — `sqlToKilas` at line 541 and its empty-query branch at 544-548, and `sqlToN8N`.
- `internal/interop/n8n/n8n.go` — the mappings table's `postgres` and `mySql` entries, and lines 314-317 where the importer keeps n8n's own typeVersion instead of the mapping's.
- `internal/node/registry.go` — `Registry.Resolve` and its documented downward rule, and `validateProperties`, which runs once per property group.
- `internal/sqlnode/sqlnode.go` — `Connection.Query`, `Statement`, and the binding contract the builders must not break.
- `internal/interop/n8n/corpus/BASELINE.md` — the node type inventory, and the activatable score this ticket should move.
- `.pine/tickets/FEAT-k3fmj1.md` — V2-p1-11, done: `workflow.TypeVersion` is the fixed-point key v2 depends on.
- `.pine/tickets/FEAT-pd3p6x.md` — V2-p2-3, still todo: `@version` gating, without which one definition cannot serve both shapes.
- `github.com/jackc/pgx/v5@v5.10.0/conn.go` — `Identifier.Sanitize`, including the NUL-stripping behaviour a wrapper must refuse instead.
- Local n8n UI reference: `design-refs/n8n-v2/INDEX.md` entries 33-35 — the six operations with their exact labels (Delete table or rows, Execute a SQL query, Insert rows in a table, Insert or update rows in a table, Select rows from a table, Update rows in a table), and Schema and Table as resource locators above the credential picker. Captured from a live local n8n 2.x instance; gitignored, never vendored.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `4816f2ed` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `cf72f8d0` — chore(pine): open phase p9 for the Datastore and route database parity to p4
