---
id: FEAT-5g42rz
title: Data table querying
status: done
priority: low
labels:
    - saas
    - datastore
deps:
    - FEAT-z90r5a
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-15T07:00:00Z"
---

# Description

Rows are returned in id order only (`docs/src/content/docs/reference/api/datastores.md:237`), and filters are flat any/all.

# Acceptance Criteria
- [x] Multi-key `sort`, nested AND/OR groups with a depth cap, `select`, and `offset` or `count`.
- [x] One model shared by the API, SDK, Data table node and datastore tool.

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

## Progress 2026-12-14 (nested groups landed)

- `Filter.groups`: nested filters joined by each level's `type`, compiled recursively with every level parenthesised. Caps: 4 levels, 100 conditions; an empty group is refused rather than matching everything. `IsEmpty` is recursive, so a filter of empty groups is still refused by every write.
- Reads take the whole filter as the `filter` query parameter (JSON), exclusive with the triples; unknown keys are a 422. Chosen over a POST query endpoint so listing stays a cacheable GET and the cursor, sort and select stay as they are.
- SDK: `datastoreFilter(type, conditions, groups)`, `filter` on list/count/iterate.
- A grouped filter never takes the one-statement upsert paths (id or unique key).
- Still open: the node's conditions panel and the AI datastore tool stay flat (UI work).

## Progress (2026-12-15)

- Data table node: *Condition Groups* (`filterGroups.groups[i]` with its own `match`, `filters.conditions[]` and `filterGroups`), declared down to the engine's 4-level cap, compiles with the top-level panel into one `datastore.Filter` (`nodes.DatastoreParametersFilter`). A group's join, column and operator are refused as expressions at save and at run; values stay expression-capable. Empty groups and groups past the cap are refused at save. A write naming its rows only through groups counts as filtered.
- Datastore tool: keeps one level of model-supplied `groups` (no recursive schema, which several providers refuse); the author's write structure now covers groups too, `$fromAI` allowed only in a grouped condition's `keyValue` at any depth.
- SDK: the write guard looked only at top-level `filters` and refused a groups-only filter the server accepts; it now recurses like the server's `IsEmpty`.
- n8n export: `Filter.Flatten` (engine) finds the exact flat equivalent (same-join groups, one-condition groups, a lone group lending its join). Flattenable filters export flat with the right Must Match; others keep the top-level conditions with a blocking `filterGroups` issue. `orderBy`, previously dropped silently on export, is now reported as lossy.
- Docs: "Querying" section in guides/data-tables.md (one model per surface, n8n export rule); node catalogue regenerated.

# Related Files

# Attachments
