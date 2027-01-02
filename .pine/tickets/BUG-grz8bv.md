---
id: BUG-grz8bv
title: Execute query says it changed no row when it did
status: done
priority: medium
created: "2027-01-01T18:15:16Z"
updated: "2027-01-01T18:15:17Z"
---

## What happens

*Execute query* of PostgreSQL and MySQL answers `{"rowsAffected": 0}` for an `UPDATE`, `INSERT` or
`DELETE` without `RETURNING`, however many rows it changed. The transactions guide tells to check
that number for stock that may be gone: every order was then refused, after the stock was taken.

## Cause

The query is sent for its rows, and the database driver says nothing of changed rows there.

## Done when

- [x] The number is right in each batching mode, with and without parameters, on both databases.
- [x] A `SELECT` without a row in a step with that output, and a `CREATE TABLE`, say 0.
- [x] Steps saved before 0.2.0 still get 0 until *Results as before 0.2.0* is off.

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `a331c334` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `a331c334` — fix(sql): Execute query says how many rows it changed
