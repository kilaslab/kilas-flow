---
id: FEAT-12s0e5
title: Bring the MySQL node to n8n's operation set
status: done
priority: high
labels:
    - nodes
    - parity
    - sql
deps:
    - FEAT-n5fdz3
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T08:28:30Z"
updated: "2026-09-05T15:09:36Z"
---

## Scope

`databaseNode()` at `nodes/database.go:38` is one factory producing three definitions that differ in exactly four strings — a node type, an executor id, a display name and a credential type. `postgresNode()`, `mysqlNode()` and `sqliteNode()` (lines 84 to 94) each register `Version: workflow.V(1)` with the same three operations, `query`, `execute` and `transaction`. There is no dialect anywhere in the family: not in the definition, not in `DatabaseExecutor`, and not in `internal/sqlnode`, whose only per-driver code is two DSN builders and the SQLite path guard.

MySQL needs one the moment V2-p4-9's operation set exists, because those operations emit SQL rather than accept it. Identifiers are backtick-quoted, and an embedded backtick is escaped by doubling it. Placeholders are positional `?`, not `$1`. And there is no schema qualifier: MySQL's schema is its database, which is why the `mysql` credential at `internal/credentials/credentials.go:133-144` carries `host`, `port`, `database`, `user`, `password` and `tls` and nothing more, while `postgres` at 121 to 132 carries `sslMode` and would need a schema on top.

The option collection differs too — `connectionLimit`, `decimalNumbers`, `priority`, `selectDistinct` and `detailedOutput` have no Postgres counterpart, and their exact names and defaults must be read out of the reference checkout rather than transcribed. `connectionLimit` contradicts `sqlnode.Open` outright: `db.SetMaxOpenConns(1)` at `internal/sqlnode/sqlnode.go:100` pins every node run to one connection, deliberately.

The version story is smaller than the roadmap implies. n8n serves MySQL at `defaultVersion` 2.5 and Postgres at 2.7 — the numbers V2-p4-12 raises the export pins to — but there is no `defaultVersion` field to add here. `Registry.Resolve` at `internal/node/registry.go:131` already returns the highest registered version at or below the one requested, and the highest of all when a document requests none.

That leaves `kilasflow.sqlite`, which has no parity target because n8n ships no SQLite node, and is nonetheless not idle: `nodes/database_test.go` drives the whole family through `nodes.SQLiteNodeType`, transaction rollback and row truncation included. Whatever is done to the shared factory is done to the substrate the family's tests run on.

This matters because the customers this platform is aimed at run MySQL and MariaDB at least as often as PostgreSQL. A parity programme that reaches six operations on one dialect and leaves the other on hand-written SQL imports half the SQL nodes it advertises, and the half it misses fails at run time rather than at import.

## Acceptance criteria

- [x] `kilasflow.mysql` registers the n8n operation set as a second type version while a document asking for version 1 still resolves to the query/execute/transaction shape, proven by a registry test.
- [x] Every identifier a MySQL builder emits is backtick-quoted with embedded backticks doubled, proven by a fuzz test over adversarial table and column names asserting the emitted text.
- [x] No MySQL builder output contains a `$1`-style placeholder or a qualified `schema.table` name, proven by a test that asserts the SQL text rather than the query result.
- [ ] ~~The MySQL option collection carries n8n's own key set and defaults~~ — **not done, deliberately.** There is no options collection on either database node yet; FEAT-g6wrxm adds the mechanism. Building a MySQL-only one here would mean building it twice and reconciling two shapes later. What this ticket did instead was read n8n's MySQL collection out of the widened checkout and record what it holds, so g6wrxm starts from the transcription rather than the guess.
- [ ] ~~`connectionLimit` either changes the pool or is refused~~ — same reason. The reference settles one open question for g6wrxm: **`connectionLimit` is a node option in n8n's MySQL collection, not a credential field**, so the refusal it needs is a node-level diagnostic naming `SetMaxOpenConns(1)`.
- [x] `kilasflow.sqlite` keeps one registered version and exposes no operation string it has no implementation for, proven by a registry test over the whole database family.
- [x] The existing `nodes/database_test.go` suite passes unchanged against SQLite, showing the dialect extraction altered no behaviour the family already had.
- [x] The MySQL integration run against a disposable MariaDB **and** MySQL 8 is executed by hand and its output recorded below, because this repository has no CI of any kind.

## Outcome

### What the ticket asked for that had already happened

Its central instruction — extract a dialect from `databaseNode()`'s four unrelated strings — is obsolete. The PostgreSQL operation set landed as a standalone `postgresV2Node()` and never touched `databaseNode()`, which is frozen at v1. **The dialect that needed extracting was in `internal/sqlbuild`, not in the node factory**, and refactoring the frozen v1 family to express a difference it does not have would have been churn with the whole family's test substrate at risk.

Its claim that no dialect exists anywhere is also stale: `Connection.placeholder`, the MySQL branches in `Schemas` and `Columns`, and the SQLite refusal all landed with schema introspection. That was the precedent this followed rather than a greenfield decision.

### One dialect value, not two packages

`sqlbuild.Dialect` is a struct with two package-level instances, passed as each builder's first argument.

Not an interface, because this is the one code path where user input reaches statement text and an interface makes the quoting rule something a caller outside the package can supply — the same argument the closed comparison set already makes. Not two packages either: that copies the builders' *shared* shape — the sorted-key determinism, the refusal of a delete with no condition, the empty-SET refusal — so a later fix to one lands in one copy and the two golden directories then diverge for a reason that is **not** a dialect difference, which is exactly what a golden file exists to make visible.

**The migration proved itself.** `git mv` the goldens into `testdata/postgres/`, thread the dialect through, run the suite *without* `-update-golden`: all nine PostgreSQL statements came back byte-identical, which is the whole proof the refactor changed nothing. Two packages could not have offered that.

### Where MySQL diverges, and what each divergence cost

- **Backticks, doubled**, hand-written rather than pgx's — and correct under both `sql_mode` settings, where a double quote is only an identifier quote when `ANSI_QUOTES` is set.
- **64 characters, not 63 bytes**, and the two limits differ *in kind*: PostgreSQL truncates silently so its refusal prevents two names colliding into one, while MySQL rejects an over-long name itself so its refusal only buys a better message. A 22-character CJK name is 66 bytes — accepted by one, refused by the other, and a test pins exactly that.
- **A trailing space is refused**, because MySQL rejects it in a table name even when quoted.
- **Never qualified.** `` `a`.`b` `` on MySQL names *database* a's table b, so a qualified target would silently address the wrong database on every statement the node builds. A live single-database fixture cannot catch this — against a fixture where `a` *is* the database it runs and passes — so it is asserted on the SQL text.
- **`ON DUPLICATE KEY UPDATE c = VALUES(c)`**, not MySQL 8.0.19's `AS new … new.c` row alias. The alias is unavailable on MySQL 5.7 and on MariaDB entirely, and this credential is documented as serving both — so the alias would break every MariaDB user to silence a deprecation warning. Version sniffing was rejected: a round trip per run and a branch only one server ever exercises.
- **`LOWER(…) LIKE LOWER(…)` for `ilike`**, because MySQL has none. It defeats an index on that column, which is the cost of the operator meaning what it says under a `_bin` or `_cs` collation rather than relying on whichever the table happens to carry.
- **No `RETURNING`**, which is the decision below.

### What an insert returns without RETURNING

Two convenient answers, both rejected:

**Echoing back the values the node wrote** hides column defaults, the auto-increment key, `ON UPDATE CURRENT_TIMESTAMP`, generated columns, triggers, and MySQL's own coercion — a `VARCHAR(10)` given twenty characters comes back as twenty in the echo and is ten in the table.

**`SELECT LAST_INSERT_ID()`** is connection-scoped and **keeps its previous value when a statement generates no key**. The executor runs every item's statement on one pinned connection, so an insert into a table without an auto-increment column would report the *previous item's* id. Plausible, wrong, and silent.

The honest answer is the driver's own `LastInsertId()` for *that statement*, read off the OK packet at no extra round trip: zero rather than stale where none was made. A live test proves exactly that — an auto-increment insert reports a key, and the very next insert into a table without one reports **0**.

MariaDB's `INSERT … RETURNING` was rejected for the same reason as the row alias: using it splits the dialect on a runtime version probe.

### The version flip, worse here than for PostgreSQL

Same guard, sharper problem. Every already-imported MySQL node is sitting in storage as `{"operation": "query"}` **with no statement at all**, because the old importer flattened every operation but `executeQuery` and dropped the SQL with it. Those documents now fail validation loudly, at save and activation, with a message naming both remedies — rather than failing at run time on an unknown operation, or running and doing nothing.

`sqlToKilas` and `sqlToN8N` were the last users of the old flattening and are deleted rather than left unreachable.

### The reference checkout

Widened to carry `packages/nodes-base/nodes/MySql` and `Postgres`, which it did not before — the ticket's closing sentence was a live prerequisite and is now discharged. It confirmed the six operation values are **the same as PostgreSQL's**, so the constants are shared rather than declared twice; that the default is `insert` where PostgreSQL's is `executeQuery`; and that there is no schema field. It stays read-only specification material and no test reads it.

### The evidence

```
$ KILASFLOW_TEST_MYSQL_DSN=... KILASFLOW_TEST_MARIADB_DSN=...     go test ./internal/sqlbuild -run TestMySQLIdentifiersAndUpserts -v
--- PASS: TestMySQLIdentifiersAndUpsertsAgainstALiveServer (0.41s)
    --- PASS: .../mysql (0.34s)
    --- PASS: .../mariadb (0.07s)

$ go test ./internal/sqlbuild -run FuzzIdentifier -fuzz FuzzIdentifier -fuzztime=40s
fuzz: elapsed: 41s, execs: 420690, new interesting: 72 (total: 142)
PASS
```

MySQL 8.4.11 and MariaDB 11.8.9. Both servers, because they differ on precisely the two decisions this ticket makes. The fuzz target loops both dialects rather than splitting in two, which keeps the committed corpus live; it now holds 123 entries. `KILASFLOW_TEST_MARIADB_DSN` is new and recorded in `.pine/memory/live-databases.md`.

Live upsert numbers, asserted rather than assumed: **1** for an insert, **2** for an update, **0** when the row existed and nothing changed. Passing that through as a row count would mislead, which is why the node names it separately.

### The corpus

Unchanged: 13/39 activatable, 3/39 runnable, identical diagnostic counts. The MySQL nodes in the corpus sit in workflows blocked on credentials. What changed is that an imported MySQL insert is now an insert rather than an empty query.

## Implementation Plan

Extract the dialect before writing a single operation. Every later decision here — quoting, placeholders, qualifier policy, the option collection, the version to register — hangs off which database is being addressed, and `databaseNode()` currently encodes that as four unrelated strings passed by three call sites. Turning those four into one dialect value is what makes the rest expressible, and it is a pure refactor with an existing suite standing behind it.

Recommend a `dialect` value carrying a quoting function, a placeholder function, a qualifier policy and the option collection, passed once into both the definition factory and the SQL builders. Reject a `switch driver` inside each builder: the Postgres and MySQL difference would then live in a dozen places, and the next dialect — or the Datastore DDL in p9 — would have to find all of them. One value, constructed once, is also the only shape a fuzz test can be written against.

The trap is the schema qualifier. MySQL reads `` `a`.`b` `` as *database* dot table, not schema dot table, so a shared builder that emits a qualified name for MySQL does not fail — it silently addresses a different database on the same server, one the credential very often can reach. Nothing errors, the row count is plausible, and the wrong table is read or written. Hence the criterion asserting emitted SQL text: a result-based test against a single-database fixture cannot see this defect at all.

`?` binds need no such guard. `go-sql-driver/mysql` rejects `$1` outright, so a placeholder mistake is loud on the first run; the qualifier is the only dialect difference that fails quietly.

Leave the DSN alone. `mysqlDSN` at `internal/sqlnode/sqlnode.go:150` writes `?parseTime=true` plus an optional `tls`, and neither `multiStatements` nor `interpolateParams` belongs in this ticket — batching is V2-p4-11's, and both flags change the binding contract the package comment at `internal/sqlnode/sqlnode.go:1-7` exists to hold. Note too that MySQL's `LAST_INSERT_ID()` and `ROW_COUNT()` are connection-scoped and are correct today only because the pool is pinned at line 100; an operation that reads them must record that dependency where the pool is configured, not where the SQL is built.

**The SQLite fork.** Recommend keeping `kilasflow.sqlite` on the shared factory at version 1 and never registering a version 2 for it. There is no parity target, no corpus fixture and no import path that produces one, so a locally invented SQLite operation set would be six SQL builders nothing measures — while the node's real job, being the family's test substrate, wants it identical to what the other two were before the split. Reject a hand-written `nodes/database/sqlite.go` definition: it duplicates three properties and a validator to express a difference that does not exist. What would reopen it is the p9 Datastore work choosing SQLite as a first-class runtime-DDL target, at which point SQLite acquires a parity target of its own and the fork earns its cost.

## References

- Roadmap plan, p4 section, entry V2-p4-10: `.pine/roadmap.md`.
- `nodes/database.go` — `databaseNode` at line 38, the three constructors at 84 to 94, and `DatabaseCredentialType`.
- `internal/sqlnode/sqlnode.go` — the package comment's binding contract, `mysqlDSN` at line 150, `dataSource` at 112, and the pinned pool at line 100.
- `internal/credentials/credentials.go` — the `mysql` fields at 133 to 144, which carry no schema because MySQL has none, against `postgres` at 121 to 132.
- `internal/node/registry.go` — `Resolve` at line 131, which is what this codebase has instead of n8n's `defaultVersion`.
- `nodes/database_test.go` — the whole family's tests, every one of which opens a SQLite file through `nodes.SQLiteNodeType`.
- n8n 2.34.0 reference checkout (read-only, outside this repo): `packages/nodes-base/nodes/MySql/` for the option collection and the node's `defaultVersion`. The checkout is sparse and currently holds only `HttpRequest`, `If`, `Schedule` and `Set`, and V2-p0-1's widening list does not add the database nodes, so `packages/nodes-base/nodes/{Postgres,MySql}` must join the sparse-checkout before this ticket starts.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `4816f2ed` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `cf72f8d0` — chore(pine): open phase p9 for the Datastore and route database parity to p4
