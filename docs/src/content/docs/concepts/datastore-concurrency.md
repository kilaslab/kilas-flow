---
title: Writing to one table at once
description: What a data table guarantees when several runs write to the same row at the same moment.
sidebar:
  order: 10
---

Several runs can write to the same data table at the same moment. By default up
to ten run at once (`execution.max_concurrent`), and two of them may want the
same row. You need this when that can happen to a value that matters, such as a
counter or a stock level.

- **One operation is safe.** An insert, an update or an increment is a single
  statement, and the database applies it whole to each row.
- **Reading a value, changing it and writing it back is not.** Another run can
  change the row in between, and one of the two changes is lost. For each such
  case there is a single operation that does the job safely.

## What is atomic

Each of these is one SQL statement on both drivers. Two writers cannot
interleave inside a row: one statement's effect is applied whole, the other's
after it, and the last writer wins.

- **Insert.** `INSERT ... RETURNING` hands back the row the statement wrote,
  with the id and both timestamps set by the database. The engine reads the
  row back through `RETURNING` rather than by re-selecting, so a concurrent
  writer's image can never come back in place of this insert's own.
- **A filtered update or delete.** `UPDATE ... WHERE ...` and
  `DELETE ... WHERE ...` are atomic per row on both engines. No lock is taken
  and none is needed for the write itself.
- **Clear.** One `DELETE` over the table. The identity sequence is not reset,
  so a row inserted after a clear never reuses an id the table held before.
- **Increment.** `UPDATE ... SET col = COALESCE(col, 0) + ?, updatedAt = ...
  WHERE ... RETURNING ...` is one statement, and the rows it returns are that
  statement's own result, not a second read. A NULL cell counts as zero, the
  amount may be negative, and only a number or integer column can be incremented
  (an integer counter refuses a fractional amount). Use this for counters and
  flags instead of reading a value, changing it and writing it back: the
  read-modify-write loses writes by construction as soon as two workers meet,
  and no amount of retrying makes it a counter.
- **An upsert addressed by id.** A filter that is exactly one `id eq N`
  condition, with `1 <= N <= 9007199254740991`, compiles to a single
  `INSERT ... ON CONFLICT (id) DO UPDATE ... RETURNING` on both drivers. It
  never inserts the same id twice; a missing id is created at exactly that id.
  Only the columns the caller supplied are written on conflict, `createdAt` is
  left alone, and `updatedAt` strictly increases.
- **An upsert addressed by a unique column.** A column marked unique carries a
  real unique index, so a filter that is exactly one `eq` condition with a
  non-empty value on it compiles to the same single
  `INSERT ... ON CONFLICT (column) DO UPDATE ... RETURNING`. Ten workers
  upserting `email = ada@example.com` at once make one row between them and
  update it nine times. The row limit is checked inside the statement here
  too.
- **An import.** All its rows are written in one transaction, so another run sees
  every row of the file or none.

## Unique columns

A column is plain by default, like an n8n data table column: it repeats
values freely. Marking it unique, when it is added or later with
`PUT /api/v1/datastores/{id}/columns/{name}/unique`, puts a unique index on it.
That is a storage rule the table owner opts into, not one the engine invents:
the owner is saying the value is a key, and the index is what makes a key safe
under ten writers.

- A write that would repeat a value answers 409, naming the column, and
  writes nothing.
- Empty cells never conflict, so rows that leave the column blank are fine.
- Making a column unique over rows that already repeat a value is refused
  with 409 and changes nothing. Remove the repeats first.
- A boolean column cannot be unique: it would hold at most three rows. A
  json column cannot be unique either: two spellings of one document are not
  told apart.
- Renaming the column keeps the index. Dropping the column drops it.

## What is not atomic

- **An upsert addressed by anything else.** A filter on a plain column, or
  with more than one condition, has nothing to conflict on, so it stays a read
  followed by a write, inside no transaction: two concurrent upserts against
  the same filter may both insert. Address the row by id, or mark the key
  column unique, when the upsert must be safe.
- **The rows a filtered update or delete returns.** The *write* is one
  statement, but the rows that come back are read around it, so under
  contention they can show a neighbour's write rather than this statement's
  own image. Increment returns the statement's own image; a filtered update
  does not.
- **Row-count limits.** `MaxRowsPerDatastore` and the node's per-input-row
  limit are advisory under races: the count is read before the write, so two
  writers can each see room for one more row. The id-addressed and unique-column
  upserts are the exception: their limit check happens inside the statement.
- **Any read-then-write a workflow composes by hand.** Get a row into an item,
  change a field, update the row: nothing in the engine makes that sequence
  atomic, and two runs doing it to one row interleave. This is the shape the
  atomic primitives above exist to replace.

## No row locks

Nothing in the datastore takes a row lock, on either driver, and
`clause.Locking` is barred from every datastore write path. The reason is that
the clause is not portable in the way it reads. On PostgreSQL it emits
`SELECT ... FOR UPDATE`; the SQLite dialector silently discards it, so the
same Go source promises a lock on one driver and gets nothing on the other.
The repository layer already reads that way in several places
(`internal/repository/executions.go`, `workflow_history.go`, `workflows.go`,
`schedules.go` and others); on SQLite they are not weaker locks, they are absent ones.

Correctness is put in single-statement writes and in the compare-and-swap
below instead, so no Datastore write path can be written believing in a lock
it never receives. A test pins the absence from both sides: it asserts that
the SQLite dialector drops `clause.Locking` and that a PostgreSQL dialector
does emit it, so the assertion cannot pass vacuously.

## Optimistic preconditions

`Update rows` and `Delete rows` accept an optional `ifUpdatedAt`: a row's
`updatedAt` exactly as a previous read returned it. When it is present, the
filter must match exactly one row and the write lands only if that row is
still unchanged. A stale stamp answers **409** with a problem+json body whose
`errors[0].location` is `body.ifUpdatedAt` and whose `errors[0].value` is the
row's *current* `updatedAt`. A caller can retry against the new stamp without a
second read, and the row is left exactly as it was.

The precondition is off by default. Making it mandatory would turn an ordinary
"set a flag on this row" into a read followed by a write, which is the race
this whole page is about.

## `updatedAt` is strictly increasing

Every write sets `updatedAt` to the greater of the wall clock and one
millisecond past the row's current stamp, per dialector, so two writes to one
row can never share a stamp. This is what makes the precondition mean
something: a stamp that can repeat cannot tell two writes in the same
millisecond apart, and a compare-and-swap loop built on one would lose
updates. SQLite stores milliseconds and PostgreSQL stores `TIMESTAMPTZ(3)`.

The caveat is the other side of that choice. Under a sustained burst above
roughly a thousand writes per second to a *single* row, `updatedAt` runs ahead
of the wall clock by the length of the burst. The column is an ordering
device, not a clock: do not read it as the time a row was written.

## Explicit ids are bounded

An id-addressed upsert may create a row at a chosen id. The bound is
`1..9007199254740991` (2^53-1, the largest integer a JSON number holds
exactly), and an id outside it is refused before any SQL runs. The bound
protects the table: an id at `MaxInt64` exhausts the identity counter, and after
that every later plain insert fails permanently. SQLite answers
`database or disk is full (13)` and PostgreSQL
`nextval: reached maximum value of sequence`. Without the bound, a workflow
key-value node or an embed session with `datastore:write` could do that to a
datastore.

On PostgreSQL the bigserial is re-synced past an explicit id inside the same
statement, with the maximum computed inside the `setval` call so a racing
plain insert cannot move the sequence backwards. One residual remains and is
inherent to addressing rows by number: a plain insert racing an id-addressed
upsert can still meet that number first, and then the insert is refused on the
duplicate key or the upsert updates the row the insert just made.

## The SQLite pool, and what widening it does

`database.Open` pins SQLite to one connection (`SetMaxOpenConns(1)`), which
serialises every statement in the process and hides interleaving by accident
rather than by design. The datastore does not depend on that accident: its
concurrency suite runs at pool widths 1, 4 and 10 as well as against
PostgreSQL, and every case passes at every width. Widening the pool is a
test-only opt-in (`KILASFLOW_TEST_SQLITE_POOL`), and production pinning is
untouched.

What widening *does* break is the executions repository: with ten workers
claiming from a multi-connection SQLite pool, `ClaimNext`'s read-then-write
transaction fails with `database is locked` (SQLITE_BUSY, and 517 for
`SQLITE_BUSY_SNAPSHOT`) and traces fail to persist. That is queue and
worker-mode work, not a datastore fault, and it is why the SQLite pin stays
until that work lands.

## How this is verified

The row store's guarantees are pinned by tests in `internal/datastore`
(`TestConcurrentIncrementsLoseNoWrites`,
`TestConcurrentIncrementsReturnEachWritersOwnValue`,
`TestUpsertByIDIsOneStatement`,
`TestUpsertOnAnIDFilterTakesTheSingleStatementPath`,
`TestUpsertByIDStatementShape`, `TestConcurrentUpsertByIDInsertsOnce`,
`TestFilterAddressedUpsertStaysReadThenWrite`, `TestUpsertByIDRefusesUnsafeIDs`,
`TestDatastoreWritesTakeNoRowLocks`,
`TestStalePreconditionAfterAnInterleavedWriteIsRefused`,
`TestPreconditionedWritesLoseNoUpdateUnderContention`,
`TestConcurrentUpsertOnAUniqueColumnInsertsOnce`,
`TestUniqueColumnRefusesARepeat`, `TestSetColumnUnique`), the 409 contracts by
`TestStaleIfUpdatedAtIsRefusedWithTheCurrentStamp` and
`TestUniqueColumnsOverHTTP` in `internal/api`, and the
end-to-end claim by `TestTenConcurrentExecutionsIncrementOneDatastoreRow` and
`TestHundredExecutionsIncrementOneDatastoreRowSoak` in `internal/engine`,
which queue real executions and let the shipped worker pool run them at
`execution.max_concurrent`.

Both dialects run in the same test binary: SQLite always, PostgreSQL when
`KILASFLOW_TEST_POSTGRES_DSN` names a live server. `make smoke-postgres`
carries the datastore package and the two execution-level tests into the
Compose stack, so the PostgreSQL half is exercised against a server the
quickstart itself starts.

See the [Datastore API reference](/reference/api/datastores/) for the
request and response shapes, and the
[execution model](/concepts/execution-model/) for what a worker is.
