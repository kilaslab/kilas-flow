---
id: FEAT-27g2za
title: File columns in data tables
status: done
priority: low
labels:
    - saas
    - datastore
    - binary
deps:
    - FEAT-z90r5a
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-15T09:30:00Z"
---

# Description

Hosts store attachments per row.

# Acceptance Criteria
- [x] A `file` column type holding per-tenant binary-store references.
- [x] Upload and download endpoints for backend keys and datastore sessions.
- [x] Size and MIME limits.
- [x] Files are purged when the row, table or tenant is deleted.

# Implementation Plan

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, with a constraint. The binary store is keyed (tenant, execution) (internal/binary/binary.go:63-71, 192-193) and pruned with executions/retention — a file column needs a new non-execution scope that survives pruning, plus row/table delete hooks. Tenant purge already clears the tenant dir (internal/tenantpurge/purge.go:49-52).
- Binary storage is optional per deployment; only a global `binary.max_bytes` (config.go:648), no MIME allow-list.

## Progress (2026-12-15)

Branch `feat/datastore-file-columns` (on top of the migrations 000046/000047 PR).

- Storage: bytes in the binary store under `<root>/<tenant>/.datastore-files/<datastoreID>/<fileID>`, a reserved directory no execution scope can name and execution pruning does not walk; tenant purge removes it. The cell holds `{id,name,size,mimeType,sha256}`; rows, node, tool and export read only that. Creating or adding a file column without `binary.root` is refused (422, names the setting); uploads/downloads answer 503.
- Endpoints: `PUT|GET|DELETE /datastores/{id}/rows/{rowId}/files/{column}`; write scope uploads/clears, read scope downloads; an embed session is confined to its own table (another table answers 404). Downloads: attachment with RFC 6266/5987 filename, `nosniff`, `Content-Security-Policy: sandbox; default-src 'none'`, `Cache-Control: private, no-store`, active content served as `application/octet-stream`.
- Limits: `datastore.max_file_bytes` (default 10 MiB, capped by `binary.max_bytes`) → 413; type sniffed from the bytes (client claim used only where the sniffer cannot tell); per-column `accept` (≤50, wildcards never admit active content) → 415. Migration 000050 adds `accept_types` (sqlite + postgres, up + down).
- Purge: row delete, filter delete, precondition delete, clear, drop column, drop table, cell replace/clear, tenant purge, and the Data table node's delete paths; blobs are removed after commit, a failed upload removes its new blob, so a rollback leaves no orphan and keeps old files.
- Rows/imports: row writes and imports refuse non-empty file cells with a message pointing at the file endpoint; export writes the metadata JSON; filters take only `isEmpty`/`isNotEmpty`; sort refuses file columns.
- Dashboard grid: name + download, upload and remove buttons; add-column dialog offers `file` with an accept list. SDK: `uploadDatastoreFile`, `downloadDatastoreFile`, `clearDatastoreFile`.
- Docs: guides/data-tables.md (File columns), embed-sessions.md scope rows, CHANGELOG and sdk/CHANGELOG.

Follow-up (not in this ticket's ACs): Data table node binary read/write — reading a file cell into an item's binary data, and writing an item's binary into a cell. The node has no binary-store plumbing today; file columns are read-only metadata to the node and the agent tool, as documented.

Not verified on PostgreSQL (no server here): `SELECT ... FOR UPDATE` on upload, `LOCK TABLE ... ACCESS EXCLUSIVE` on drop column, `DELETE ... RETURNING` of file columns, and migration 000050's postgres SQL. SQLite covers the same paths in tests.

# Related Files

- internal/datastore/files.go, mediatype.go, engine.go, rows.go, concurrency.go, isolation.go
- internal/binary/datastore_files.go
- internal/api/handlers/datastores_files.go
- migrations/{sqlite,postgres}/000048_datastore_file_columns.{up,down}.sql
- web/src/lib/datastore/files.ts, web/src/routes/(dashboard)/datastores/[id]/+page.svelte
- sdk/src/server.ts, sdk/src/http.ts

# Attachments
