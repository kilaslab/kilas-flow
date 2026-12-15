---
id: FEAT-z90r5a
title: Data table column types and constraints
status: done
priority: low
labels:
    - saas
    - datastore
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-15T12:00:00Z"
---

# Description

Only `string`, `number`, `boolean` and `date` exist, and there are no unique constraints (`docs/src/content/docs/concepts/datastore-concurrency.md:51-60`), so "upsert by email" is not atomic. A host replacing its own data tables loses enum, integer versus decimal, datetime, reference and constraints.

# Acceptance Criteria
- [x] New types: `integer`, `decimal`, `datetime`, `options` (enum with allowed values), `json`, and `reference` to another table's row. (`datetime` was already an alias of the instant type `date`; the date-only type is `dateOnly`, see Progress 2026-12-15.)
- [x] Per-column `unique`, `required` and `default`. (`unique` done in #115 with the editor checkbox; `required` and `default` done 2026-12-15.)
- [x] An upsert on a unique column is a single statement. (#115: `INSERT ... ON CONFLICT (column)` for one `eq` on a unique column, row limit checked inside the statement.)
- [x] Migration for existing tables, and SDK and node support.

# Implementation Plan

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, partly misleading. `date` is already a timestamp (TIMESTAMPTZ(3)/DATETIME(3), internal/datastore/idents.go:181-205) and `datetime` is already an accepted alias normalised to `date` (idents.go:17-32, 74-83) — a new `datetime` type would clash; the missing type is date-only. Atomic upsert by `id` already exists (internal/datastore/upsert_id.go).
- datastore-concurrency.md (51-58) argues against unique indexes on user columns; that stance and the doc must be reversed.
- CSV import decoder needs each new type (internal/api/handlers/datastores_csv.go:460, :555).

# Related Files

# Attachments

## Progress 2026-12-14

- #115: `datastore_columns.is_unique` (migration 000042), a real unique index per unique column, `SetColumnUnique` (refused over existing repeats, boolean columns refused), 409 naming the column on a repeat, `set-datastore-column-unique` (not for embed sessions), SDK `setDatastoreColumnUnique`. datastore-concurrency.md now has a Unique columns section; the earlier stance against unique indexes is reversed because the owner opts in per column.
- The Data table node's upsert goes through the same engine path, so a node upsert matched on one unique column is atomic with no node change.
- Editor: "Unique values" checkbox in Add column and a "unique" badge in the header. A toggle for existing columns in the editor is still open (the API has it).
- Still open: the new types, `required`, `default`, CSV import for new types.

## Progress (2026-12-15)

- Types: `integer` (whole, within ±2^53−1; BIGINT / INTEGER), `decimal` (exact, 38 significant digits, canonical text on the wire; NUMERIC on PostgreSQL, canonical TEXT on SQLite compared and sorted as REAL there), `dateOnly` (YYYY-MM-DD; DATE / TEXT), `options` (1–100 allowed values, exact match; TEXT), `json` (any document, stored as canonical JSON text; not sortable, no range conditions, cannot be unique) and `reference`. `date` keeps its meaning (an instant) and `datetime` stays its alias, so no existing column changes meaning; the date-only type the audit found missing is `dateOnly`.
- `reference`: a row id of a table in the same tenant (resolved in the tenant's own catalogue; another tenant's id reads as unknown), enforced by a physical foreign key and pre-checked so the refusal names column, id, table and (in a batch) row. Delete rule, documented in `ReferenceRule` and the guide: an optional reference is emptied (ON DELETE SET NULL); a required one refuses the delete and Clear (409 `ReferencedRowError` naming table.column). A referenced table cannot be dropped (409 `ReferencedTableError`) until the column is; self-references do not count. Tenant purge drops reference-linked tables together on both drivers.
- `required` is an engine rule (not NOT NULL): an insert needs a value or a default, no write may set null; the one-statement upserts check the inserted row inside a transaction and roll back. `default` is a physical DEFAULT and applies only when the column is left out. Adding a required column to a non-empty table needs a default (which backfills). Constraints are set at creation or add-column, like the type; rename keeps them.
- Migration 000046 (SQLite and PostgreSQL) adds `is_required`, `default_value`, `allowed_values`, `reference_datastore_id` and an index on the last to `datastore_columns`; existing columns read back optional with no default, so existing tables are unchanged.
- API: column input and resource carry `required`, `default`, `options`, `references`; 422 at `body.<column>` for a missing required value or a dangling reference, 409 for a held row or table (referrer names hidden from embed sessions). CSV import decodes every new type per cell with line and column, checks required columns per line and in the header; export writes json as canonical text so it re-imports.
- SDK `DatastoreColumnType` and `DatastoreColumn`; node mapper types (integer/reference number, decimal/dateOnly string, options with its choice list, json object), the node's table output carries the constraints, and the datastore tool's description gives each column's type, options and required-ness and keeps json out of sort.
- Web: Add column offers the ten types with allowed values, reference picker, default, required and unique (hidden for boolean and json); row and cell editors coerce each type; vitest in `web/src/lib/datastore/columns.test.ts`.
- Docs: new guide `guides/data-tables.md`; datastore-concurrency updated; regenerated API, SDK and reference artifacts.

