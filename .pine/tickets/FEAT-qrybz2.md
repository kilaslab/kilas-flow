---
id: FEAT-qrybz2
title: API host without the handle, owner API reference, dev client regeneration
status: testing
priority: medium
created: "2027-01-01T08:15:17Z"
updated: "2027-01-01T08:20:00Z"
---

# Description

The API page did not show where the API is served, the address carried a
random handle (`/endpoints/gsyxpruv5r/...`), the endpoint reference 404ed
unless public docs were on, and `make dev` never regenerated the web API
client. Phase one: an instance-wide API host for the server's own workspace.
Per-workspace hosts are a follow-up.

# Acceptance Criteria
- [x] `endpoints.public_url` (`KILASFLOW_ENDPOINTS_PUBLIC_URL`) serves the home workspace's endpoints at the host's root; the host answers nothing else; `/endpoints/<handle>` keeps working
- [x] Config refuses a path, query, user, non-http(s) scheme, or the instance's own hostname
- [x] Endpoint list, editor URLs and OpenAPI documents report the host's address
- [x] `GET /api/v1/endpoints/docs`: a sandboxed reference with the document inline, for a signed-in reader of that workspace only
- [x] API page: base URL with Copy, a copy button per route, a link to the reference
- [x] `make dev` serves `http://api.localhost:8080` and regenerates the web client when the spec changes
- [x] Vite proxy forwards `/endpoints`; proxy prefixes match whole segments (`/api` no longer takes `/apis`)

# Implementation Plan

Done. See Related Files.

# Notes

- Journey run on the local server: `http://api.localhost:8080/v1/products` answers with an endpoint key (401 without); `/api/...` on the host is 404; old handle address and the Vite proxy answer; API page shows the base URL and copies each route's URL; the reference renders in Chrome with the host as server.
- The app's browser pane blocks the sandboxed reference's script (`ERR_BLOCKED_BY_CLIENT`); real Chrome loads it.
- Follow-up: per-workspace API hosts (table with a unique host, migration, API to set it).

# Related Files

- internal/endpointaddr/ (new), internal/config/config.go, internal/endpoints/router.go, internal/endpoints/docs.go
- internal/api/api_host.go (new), internal/api/server.go, internal/api/routes.go, internal/api/middleware/scope.go
- internal/api/handlers/endpoints.go, workflows.go, interop.go, internal/docspage/docspage.go, cmd/kilasflow/main.go
- web/src/routes/(dashboard)/apis/+page.svelte, web/src/lib/endpoints/monitor.ts, web/vite.config.ts
- web/scripts/watch-api-client.mjs (new), web/scripts/generate-api-client.mjs, scripts/openapi-spec.mjs, Makefile

# Attachments
