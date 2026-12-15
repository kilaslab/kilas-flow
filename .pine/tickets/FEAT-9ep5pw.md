---
id: FEAT-9ep5pw
title: Embeddable data table grid
status: done
priority: low
labels:
    - saas
    - datastore
    - embedding
deps:
    - FEAT-5g42rz
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-15T12:00:00Z"
---

# Description

A datastore embed session has no UI (`embedUrl` is empty; `sdk/src/browser.ts:84-96`). A host that retires its own grid has nothing to embed instead.

# Acceptance Criteria
- [x] `mountDatastore({session})` renders a branded grid with filters, sort, inline editing (with `datastore:write`), and CSV import and export.
- [x] It follows the same confinement rules as the editor.

# Implementation Plan

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid. Empty `embedUrl` for datastore sessions (internal/api/handlers/embed.go:141-147); SDK throws at sdk/src/browser.ts:84-99; no datastore embed route. Server authz is complete (scope.go:299-341, CSV import/export datastores_csv.go:120, :137). The dashboard page under web/src/routes/(dashboard)/datastores is a starting point.
- **Needs clarification:** "same confinement rules as the editor" doesn't map — a datastore session is already bound to one datastore, while FEAT-r267jj confines workflow documents. The dep on FEAT-r267jj was dropped; re-add it only if the grid should switch between several declared datastores.

## Progress (2026-12-15)

Done on branch feat/embed-datastore-grid.

- **Server.** A datastore session's `embedUrl` is `/embed/datastores/{id}` (it was empty), and the deployment's default branding now fills a datastore session as it does a workflow one, because the session opens a frame. A workspace session still opens none. The route sits under `/embed/`, so it gets the embed framing policy (`frame-ancestors` from the allowlist). No new API operation: the grid uses the existing datastore endpoints, which a datastore session already reaches (scope.go, ownsDatastore).
- **SDK.** `mountDatastore({ container, baseUrl, session, datastoreId?, locale, onEvent, ... })` in `sdk/src/browser.ts`, on the same `mountFrame` as the editor and the run list: the handshake carries `datastoreId` where the editor's carries `workflowId`, `DatastoreEvent` = `ready` / `rows-changed {change, count}` / `error {code}` / `session-expiring` / `unauthorized`, `setSession`, `refresh()` command, `unmount()`. The sandbox adds `allow-downloads` for the CSV export. `mountWorkflowEditor` / `mountExecutions` now refuse a datastore session even with a `workflowId`, and never read `/embed/datastores/x` as a workflow named `datastores` (same fix in the React/Vue core's frame key).
- **Web.** The dashboard data table page's grid moved into `web/src/lib/datastore/datastore-grid.svelte`, rendered by both the dashboard page and the new `web/src/lib/embed/embed-datastore.svelte` (route `web/src/routes/embed/datastores/[id]`), so there is one grid. It gained condition filters (`grid-filter.ts`, `grid-filter-bar.svelte`): column / operator by the column's type / value, joined all or any, sent as the API's `filter` JSON, with the search box as a nested OR group; and the matching total from `/rows/count`. The embed turns the column editor off and, without `datastore:write`, every row write (read-only grid, brand bar says Read only). Nested groups beyond that are not drawn: the dashboard had no filter UI to inherit them from.
- **AC2 interpretation ("same confinement rules as the editor").** Read as: (1) a datastore session sees only its own table — the server's ownsDatastore already answers 404 for any other id, and the frame's requests are only ever for the URL's table; (2) the embed route refuses a session for another subject — the frame at `/embed/datastores/{id}` accepts only a session message naming exactly that `datastoreId` with a `datastore:*` scope, and refuses a workflow session, a workspace session, another table's session or one naming no table (and the workflow routes now refuse a datastore session); `mountDatastore` refuses the same mistakes before creating an iframe; (3) branding (name/logo, accent, theme, radius, fontFamily) applies through the same embed shell as the editor; (4) the grid reports what it did to the host as SDK events, documented in the SDK types. It is not the document confinement of FEAT-r267jj (allow lists): a datastore session is bound to one table, so the grid never switches tables.
- **Tests.** Go: embed URL for a datastore session, branding defaults on datastore vs workspace sessions, framing policy on the grid route. SDK: 9 mountDatastore tests. Web: grid-filter.test.ts, datastore-embed.test.ts (session acceptance/refusal, scopes, refresh command, wiring), design budget follows the grid component.
- **Not done:** React/Vue wrapper components for the grid (hosts call `mountDatastore` from a ref); the e2e suite was not run here (no Playwright browsers in this sandbox).

# Related Files

- internal/api/handlers/embed.go, internal/embed/embed.go
- sdk/src/browser.ts, sdk/test/browser.test.ts
- web/src/lib/datastore/datastore-grid.svelte, grid-filter.ts, grid-filter-bar.svelte
- web/src/lib/embed/embed-datastore.svelte, session.svelte.ts, host-link.svelte.ts, embed-shell.svelte
- web/src/routes/embed/datastores/[id]/+page.svelte
- docs/src/content/docs/guides/embedding.md, embed-sessions.md

# Attachments
