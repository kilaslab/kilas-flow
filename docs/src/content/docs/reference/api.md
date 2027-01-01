---
title: HTTP API
description: "Every operation of the KilasFlow API, by group."
sidebar:
  order: 1
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

KilasFlow has 135 operations, all under `/api/v1`. Paths, methods and operation ids [stay stable](/reference/api-contract/).
KilasFlow has 133 operations, all under `/api/v1`. Paths, methods and operation ids [stay stable](/reference/api-contract/).

| Group | What you can do |
| --- | --- |
| [Workflows](/reference/api/workflows/) | Create, read, update, run, activate and version workflows. |
| [Executions](/reference/api/executions/) | List, read, follow, cancel, retry and delete executions, and download their files. |
| [Credentials](/reference/api/credentials/) | Credential types and stored credentials. No operation returns a secret. |
| [Authentication and keys](/reference/api/auth/) | The first account, sign-in, API keys and stream tickets. |
| [Schedules](/reference/api/schedules/) | Schedules that start a workflow. |
| [Overview](/reference/api/overview/) | The counts of a tenant in one request: workflows, schedules, credentials and the last day of executions. |
| [Usage](/reference/api/usage/) | Executions, run time, node runs and model tokens of a tenant, for billing and quotas. |
| [Endpoints](/reference/api/endpoints/) | The API endpoints of a tenant, their public addresses and the keys of their callers. |
| [Variables](/reference/api/variables/) | Values that every workflow of a tenant reads as `$vars.KEY`. |
| [Notifications](/reference/api/notifications/) | The log of the notifications sent to a tenant. |
| [Host events](/reference/api/host-events/) | Publish an event from your app, and every active workflow that listens for it runs. |
| [Tools](/reference/api/tools/) | List the workflows that your own AI agent can use as tools, and call one by name. |
| [Node types](/reference/api/nodes/) | The nodes of a server, their icons, the choices of a field and the expression grammar. |
| [Datastores](/reference/api/datastores/) | Data tables: their columns, rows and files, import from CSV, JSON or NDJSON, and export to CSV. |
| [Tenants and accounts](/reference/api/tenants/) | Tenants, their users and their API keys, for the operator of a server. |
| [Interop](/reference/api/interop/) | Import workflows from n8n, and export them. |
| [Embed](/reference/api/embed/) | Create a session that opens the embedded editor on one workflow, one data table or one folder. |
| [System](/reference/api/system/) | Whether the server is up, ready and up to date. |

## Sign in

Send an API key as `Authorization: Bearer <key>`, or the session cookie of a signed-in user. You make a key in the app under **Settings**.

These need neither: `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/health`, `GET /api/v1/ready`, `GET /api/v1/setup` and `POST /api/v1/setup/owner`. No operation does on a server with `auth.enabled` set to `false`, or on one that had no sign-in before an upgrade, but there the [tenant operations](/reference/api/tenants/) answer `403`. See [Security](/operate/security/).

## Get the result of a run

Running a workflow answers `202` before the run ends, without its result. Follow the run on `GET /api/v1/executions/{id}/events`, or read it with `GET /api/v1/executions/{id}`.

## Rules for all operations

| Page | What it has |
| --- | --- |
| [Errors](/reference/api/errors/) | What an error answer looks like, and its codes |
| [Events](/reference/api/events/) | The events of a run, and how to go on after a lost connection |
| [Pagination](/reference/api/pagination/) | How to read a long list page by page |
| [Embed permit table](/reference/api/embed-permits/) | What an embed session may call, by scope |
| [Webhooks](/reference/api/webhooks/) | The addresses that start workflows, outside `/api/v1` |

## The OpenAPI document

These pages come from [openapi.json](/openapi.json), the OpenAPI 3.1 document of KilasFlow 0.1.0-dev. Use it to generate a client.

Your own server shows its reference at `/docs`, which works without internet. It serves its document at `/api/openapi.json`, and at `/api/openapi-3.0.json` for tools that cannot read 3.1. Both also exist as `.yaml`. `info.version` in the document is the version of your server. When your server and this site differ, go by your server.
