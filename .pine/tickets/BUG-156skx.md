---
id: BUG-156skx
title: SQL Transaction batching saves part of the batch when the step goes on after an error
status: done
priority: medium
created: "2027-01-01T18:00:11Z"
updated: "2027-01-01T18:00:13Z"
---

## What happens

A PostgreSQL or MySQL step with *Query batching: Transaction* and *On error: continue* saves the
items around the one that fails. With three inserts of which the second is refused, the table holds
two rows, though Transaction promises that one failure takes every item back.

## Cause

A step that goes on after an error gets its items one by one, and each became a transaction of its
own.

## Done when

- [x] One refused item leaves no row, with On error set to stop and to continue, on both databases.
- [x] Each item leaves the step with the failure, since none was saved.

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `7eff8d79` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `7eff8d79` — fix(sql): a transaction holds when the step goes on after an error
