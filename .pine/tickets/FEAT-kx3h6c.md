---
id: FEAT-kx3h6c
title: Each workspace serves its API at a host of its own
status: testing
priority: medium
created: "2027-01-01T08:18:41Z"
updated: "2027-01-01T08:38:00Z"
---

# Description

Phase two of the API host (FEAT-qrybz2): besides the instance-wide
`endpoints.public_url`, each workspace can name a domain of its own, such as
`api.acme.com`, served at its root.

Owner decisions (2027-01-01): set on the API page beside the base URL; any
workspace member (session or tenant-wide key) may set it, scoped keys may not.

# Acceptance Criteria
- [x] Table `endpoint_hosts` (host PK, tenant_id unique), migration 000071 for SQLite and PostgreSQL
- [x] `PUT/DELETE /api/v1/endpoints/host`; refuses non-host values, the instance host, the API host and the request's own host (422), another workspace's host (409)
- [x] Host resolved per request from a cached map that follows configuration changes
- [x] `Base` gives the workspace's domain; list, webhooks and OpenAPI documents name it
- [x] API page: Use your domain / Change domain dialog with Remove
- [x] CLI `endpoint host set|clear`, docs, CHANGELOG, regenerated clients and reference
- [x] Tenant purge removes the row

# Notes

Journey run on a local build (port 8090, two workspaces `default` and `beta`):
each host answers only its own workspace, `/api` and the dashboard are 404 on
every API host, the API page shows each workspace's base URL, a taken domain
shows under the field, Remove falls back to the instance API host, and a
cleared host stops answering at once.

Not tested: the PostgreSQL half of the repository test (no
KILASFLOW_TEST_POSTGRES_DSN locally); a real domain behind TLS.

Known: `TestRootedFilesConfineEveryOperation` and `TestNobodyAnswersThere` fail on
this Mac on the base branch too.

# Related Files

- internal/endpointaddr/endpointaddr.go
- internal/repository/endpoints.go
- internal/api/handlers/endpoint_host.go
- internal/endpoints/router.go
- web/src/lib/endpoints/endpoint-host.svelte
