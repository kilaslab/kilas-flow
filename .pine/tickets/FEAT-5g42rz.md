---
id: FEAT-5g42rz
title: Data table querying
status: doing
priority: low
labels:
    - saas
    - datastore
deps:
    - FEAT-z90r5a
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-14T21:00:00Z"
---

# Description

Rows are returned in id order only (`docs/src/content/docs/reference/api/datastores.md:237`), and filters are flat any/all.

# Acceptance Criteria
- [ ] Multi-key `sort`, nested AND/OR groups with a depth cap, `select`, and `offset` or `count`.
- [ ] One model shared by the API, SDK, Data table node and datastore tool.

# Implementation Plan

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid; ref datastores.md:237 accurate. `ORDER BY id` hard-coded at internal/datastore/rows.go:561/587/612; the keyset cursor is id-based (filter.go ~338), so `sort` needs a new cursor format; `Filter` is flat (filter.go:46-56).
- GET list-rows takes filters as positional repeated query params (internal/api/handlers/datastores.go:151-159) — nested groups need a POST query endpoint or JSON param.
- Keep in step: nodes/datastore.go and the datastore tool (nodes/ai.go:1048, :2124).

## Progress 2026-12-14 (multi-key sort landed)

- `sort` is done in the engine (internal/datastore/sort.go), `GET /datastores/{id}/rows`, the SDK and the data table page. Up to five keys, id as the final tiebreaker, NULL smallest on both drivers (PostgreSQL spells NULLS FIRST/LAST). Dates on SQLite order through strftime because the stored text varies by writer.
- Cursor v2 (`row-v2`) carries the sorted values and the sort signature; a cursor replayed under another sort is a 400. Unsorted listings keep the v1 cursor.
- Found on the way: the repeated filter triples were read comma-separated (huma's default), so a second triple was silently dropped. The query parameters are now `explode`.
- The Data table node (Get → Order By) and the AI datastore tool (`sort`, columns from the table's schema) pass the same keys to the engine.
- (Superseded below.)

## Progress 2026-12-14 (select and count landed)

- `select` on `GET /datastores/{id}/rows`: repeated or comma-separated, at most 100 names, checked against the live columns (unknown or reserved names are a 422). `id`, `createdAt` and `updatedAt` always come back so a cursor and an edit still work. Trimming happens after the cursor is built, so paging and sort behave as without `select`.
- `GET /datastores/{id}/rows/count` takes the same filter triples as the listing and answers `{count}`; embed datastore sessions may call it on their own table. SDK: `countDatastoreRows`, and `select` on `listDatastoreRows`.
- `offset` stays out on purpose: keyset cursors are the paging model, and `count` covers the "41 of 1,200" need that offset is usually asked for.
- Still open: nested AND/OR groups (needs a POST query endpoint or a JSON param).

# Related Files

# Attachments
