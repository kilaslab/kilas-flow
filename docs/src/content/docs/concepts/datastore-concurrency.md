---
title: Writing to one table at once
description: Which writes to a data table are safe when several runs touch the same row, and how to make the others safe.
sidebar:
  order: 10
---

Several runs can write to the same [data table](/guides/data-tables/) at the same moment. By
default up to ten run at once (`execution.max_concurrent`). One operation on a row is safe. Reading
a value, changing it and writing it back is not: another run can change the row in between, and one
of the two changes is lost.

| You want to | Do this |
| --- | --- |
| Count, or change a stock level | Use **Increment**. Don't read and write back. |
| Add a row, or update the one that is there | **Upsert** by `id` or by a [unique column](#unique-columns) |
| Change a row only if nobody else did | Send [`ifUpdatedAt`](#update-only-if-unchanged) |

## What is safe

Each of these is one step in the database, on SQLite and on PostgreSQL. When two runs meet, one is
applied whole after the other, and the last one wins.

- **Insert** returns the row it wrote.
- **Update** and **Delete** apply whole to each row.
- **Increment** adds an amount, which may be negative, to a number or integer column. An empty cell
  counts as zero. An integer column refuses a fraction. It returns the value it wrote.
- **Upsert** by one `id`, or by one non-empty value of a unique column. Ten runs that upsert the same
  email make one row and update it nine times.
- **Import** writes all rows of the file or none.
- **Clear** removes every row. New rows don't reuse the old ids.

## What is not safe

- **An upsert by anything else.** With a plain column or several conditions it reads first and then
  writes. Two runs can both insert. Use the `id`, or make the column unique.
- **The rows an Update or Delete returns.** They can already show another run's write. Increment's
  can't.
- **Row limits.** Two runs can each see room for one more row, so a table can end up slightly over
  [its limit](/guides/data-tables/). The two safe upserts can't.
- **Steps you put together**, such as Get, then Set, then Update. [Transactions](/guides/transactions/)
  don't cover data tables.

## Unique columns

Make a column unique when you add it, or later with
`PUT /api/v1/datastores/{id}/columns/{name}/unique`.

- A write that repeats a value answers `409`, names the column and writes nothing.
- Empty cells never conflict.
- A column that already repeats a value can't become unique. The answer is `409`. Remove the repeats
  first.
- Columns of type `boolean`, `json` and `file` can't be unique.

## Update only if unchanged

Update and Delete over the API take an optional `ifUpdatedAt`: the row's `updatedAt`, exactly as you
read it. The filter must then match one row, and the write happens only if that row is unchanged.

If it changed, the answer is `409`. `errors[0].location` is `body.ifUpdatedAt`, and
`errors[0].value` is the row's current `updatedAt`. Decide whether your change still holds, and send
it again with that value.

`updatedAt` grows with every write, by at least a millisecond. With more than about a thousand writes a
second to one row it runs ahead of the clock. Use it to compare, not to tell the time.

## Rows with an id you choose

An upsert by `id` creates a missing row with that id. It has to be from 1 to 9007199254740991, and any
other is refused. An ordinary insert at the same moment can take the same number. One of the two is then
refused, or the upsert updates the row the insert just made.
