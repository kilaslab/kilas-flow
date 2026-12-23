---
title: HTTP API
description: The full operation reference, generated from the OpenAPI document a real server produces.
sidebar:
  order: 1
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json` (`KilasFlow API`, OpenAPI `3.1.0`), not hand-written. To regenerate, run `make generate-api-reference`.

## Which reference to trust

A running server’s `/docs` page is authoritative for the instance you are talking to. It is rendered from the OpenAPI document the binary generates from the same Go types that serve the requests, and it loads nothing from the internet, so it works air-gapped. This site is authoritative for the current release.

When the two disagree, compare versions: every page here states the server version it was generated from, and the binary reports its own in the document’s `info.version` and in its `-version` flag. The raw document is at `/api/openapi.json` — also `.yaml`, and `/api/openapi-3.0.json` and `.yaml` for tools that cannot yet read 3.1.

## Operations

120 operations, all under `/api/v1`, in 18 groups. Paths, HTTP methods, and operation ids are stable — see [API contract and stability](/reference/api-contract/).

| Group | Operations | Contents |
| --- | --- | --- |
| [Workflows](/reference/api/workflows/) | 20 | Create, read, update, run, activate, and version workflows. |
| [Executions](/reference/api/executions/) | 10 | List, inspect, cancel, retry, delete, and follow executions on the event stream, and download the files their nodes produced. |
| [Credentials](/reference/api/credentials/) | 9 | Credential types and stored credentials. Reads never return values. |
| [Authentication and keys](/reference/api/auth/) | 9 | The first account, sessions, API keys, and stream tickets. |
| [Schedules](/reference/api/schedules/) | 6 | Cron-style triggers owned by a workflow. |
| [Overview](/reference/api/overview/) | 1 | One tenant’s counts in one request: workflows, schedules, credentials, and the last day of executions. |
| [Usage](/reference/api/usage/) | 1 | Metered executions, run time, node runs, and model tokens per tenant, for billing and quotas. |
| [Endpoints](/reference/api/endpoints/) | 7 | The API Endpoints a tenant has published, the public URLs they answer at, and the keys their callers present. |
| [Variables](/reference/api/variables/) | 4 | The tenant’s key/value pairs every workflow reads as `$vars.KEY`. |
| [Notifications](/reference/api/notifications/) | 1 | The signed outbound notifications a tenant receives, and their delivery log. |
| [Host events](/reference/api/host-events/) | 2 | The recommended host → workflow path: publish one event, every active workflow listening for it runs. |
| [Tools](/reference/api/tools/) | 2 | Workflows as tools of the host's own AI agent: list what active workflows publish with a Tool Trigger, and call one by name. |
| [Node types](/reference/api/nodes/) | 5 | The node catalogue, icons, load-options, load-schema, and the expression grammar. |
| [Datastores](/reference/api/datastores/) | 25 | Tenant-owned row stores: tables, columns, rows, files in file columns, CSV export, and CSV, JSON or NDJSON import, in the request or as a job. |
| [Tenants and accounts](/reference/api/tenants/) | 12 | Operator surface: tenants, their users, and keys minted for another tenant. |
| [Interop](/reference/api/interop/) | 3 | Import and export workflows across formats. |
| [Embed](/reference/api/embed/) | 1 | Mint an embed session: one workflow, one datastore or one workspace folder, a scope list, one origin. |
| [System](/reference/api/system/) | 2 | Health and readiness. |

Two behaviours are worth knowing before reading any operation page, because they are easy to misread from a signature alone. Running a workflow answers `202` and does not return results — it enqueues an execution, and you follow it on the event stream at `GET /api/v1/executions/{id}/events`. Every operation needs either an API key (`Authorization: Bearer <key>`) or the session cookie of somebody signed in, except `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/health`, `GET /api/v1/ready`, `GET /api/v1/setup` and `POST /api/v1/setup/owner`. On a server that runs without a sign-in, because it did so before it was upgraded or because `auth.enabled` is `false`, no operation needs one, and the document it serves says so. The webhook and resume prefixes are outside this document and carry their own credentials. See [Security posture](/operate/security/).

## Beyond the operation pages

- [Errors](/reference/api/errors/) — every non-success response is an RFC 9457 problem document, and workflow compile failures carry a structured `WorkflowValidationIssue`.
- [Events](/reference/api/events/) — the server-sent event types and the `Last-Event-ID` resume behaviour, which an OpenAPI document describes the endpoint of but not the vocabulary carried over it.
- [Embed permit table](/reference/api/embed-permits/) — which operations an embed session may call, per scope, with the exact refusal for the rest. It is exported from the Go rules that enforce it.
- [Pagination](/reference/api/pagination/) — the two cursor conventions the listing operations use, which endpoints use which, and the SDK helpers that page for you.
- [Webhooks](/reference/api/webhooks/) — the inbound `/webhook/{route}` surface, whose behaviour is defined by the trigger node rather than by a route definition.
- [API contract and stability](/reference/api-contract/) — what `/api/v1` promises, what it explicitly does not, and how to tell whether an upgrade will break you.

The document itself is downloadable: [openapi.json](/openapi.json) (OpenAPI 3.1, KilasFlow `0.1.0-dev` — the same version this page's banner names, because both come from the one run that generated these pages). Point a client generator, a diff tool or an editor at it instead of a running server when that is what you have.
