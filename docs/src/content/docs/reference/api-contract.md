---
title: API contract and stability
description: What you can rely on in the HTTP API, what may change between releases, and how to check an upgrade.
sidebar:
  order: 2
---

Everything under `/api/v1` keeps working from release to release, within the rules below. The
[API reference](/reference/api/) describes each operation.

Your own server describes itself, too: `/docs` is a reference page for the version it runs, and
`/api/openapi.json` is its OpenAPI 3.1 document. There is also `/api/openapi.yaml`, and
`/api/openapi-3.0.json` and `.yaml` for tools that cannot read 3.1.

## What stays the same

Within `/api/v1`, these keep their name, type and meaning: paths, methods, operation ids, request and
response fields, success status codes, the shape of [errors](#errors) and the names of
[events](#events).

A minor release may add operations, optional request fields, response fields, event names and fields in
an error. So your client must ignore fields and event names it does not know.

Two answers grow often:

- `GET /node-types` gets new optional fields in most releases.
- The ports in it and in workflow documents have `name`, `kind`, `displayName`, `required`,
  `maxConnections` and `allowedNodeTypes`, and may get more.

### Breaking changes

These happen only under a new path, `/api/v2`, while the old one keeps working through a documented
migration period:

- removing or renaming a path, an operation id, a field or an event name;
- changing the type or meaning of a field;
- changing a success status code;
- taking away `Last-Event-ID`.

To check an upgrade, compare the OpenAPI documents of the two versions, and look for a new major version in
the SDK's changelog. The
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) lists what changed in each
release.

## Errors

Every error is a problem document (RFC 9457, `application/problem+json`) with `title`, `status`, and
optionally `detail`, `instance` and `errors`. The shape is stable and the sentences are not, so never match
on `detail` text.

A workflow that cannot run answers `422`. Each entry in `errors` then has a `value` with `code`, `nodeId`
and `connectionId`, so you can point at the node. New codes appear over time. Show an unknown one as a
general error on its node.

`GET /ready` answers `503` while a data table still has to be migrated, and its body has the same
`datastores` block as a `200`. The other two causes, a database that cannot be reached and a state that
cannot be read, come without the block. See [System](/reference/api/system/).

## Idempotency

Five operations take an `Idempotency-Key` header: `run-workflow`, `publish-event`, `call-tool`,
`insert-datastore-row` and `upsert-datastore-row`. The header, the answers' `Idempotent-Replayed` and
`Retry-After`, the setting `idempotency.retention` and two `409` codes in `errors[0].value.code` are stable:
`idempotency_key_reused` and `idempotency_key_in_flight`.

[Idempotent requests](/guides/idempotency/) says what a key covers and what it does not. Read it before you
rely on one.

## Events

`GET /executions/{id}/events` streams a run as server-sent events. These names are stable:

- **The run**: `execution.started`, `execution.completed`, `execution.failed`, `execution.cancelled`,
  `execution.waiting`
- **Its nodes**: `node.started`, `node.completed`, `node.failed`
- **Others**: `webhook.response`, and `code.console` with what a JavaScript Code node
  printed
- **AI nodes**: `ai.model.started`, `ai.model.delta`, `ai.model.completed`, `ai.model.failed`,
  `ai.tool.started`, `ai.tool.completed`, `ai.tool.failed`, `ai.tool.waiting`, `ai.tool.progress`,
  `ai.agent.completed`, `ai.agent.failed`

A type that is newer than your client arrives as `execution.event`, with its real name in `type`. Use the
`data` of the `ai.*` events and of `code.console` to show progress, not as the run's state. [Events](/reference/api/events/)
describes each one.

- Each event has a number as its `id`. To continue after a break, send the last one as `Last-Event-ID`, or
  as `?from=` where you cannot set a header.
- The server closes the stream after `execution.completed`, `execution.failed` or `execution.cancelled`.
  Stop reconnecting then.
- Credentials are taken out of `data`, also when a node returned one.

## Versions

| Number | Where | What it tells you |
| --- | --- | --- |
| `info.version`, and `kilasflow -version` | OpenAPI document, server | Which server you talk to. Pin this one. |
| `SDK_VERSION` | `@kilaslab/flow-sdk` | Which SDK your app was built with. A major version breaks something. |
| `API_VERSION` | `@kilaslab/flow-sdk` | Which path the SDK uses, `v1` |

A new SDK works with an older server and an old SDK with a newer one, as long as both use `v1`. A build that
is not a release reports a commit hash in `info.version`. Treat anything that is not a version number as
unreleased.

The SDK adds whatever you put in its `headers` option to each request. You can authenticate any way your
servers need, such as through a gateway, and that option stays.

The server and the SDK are licensed under Apache-2.0.

## Embed sessions

An embed session reaches one workflow, one data table or one folder, and only the operations its scopes
allow. The [embed permit table](/reference/api/embed-permits/) has the answer for each operation. An operation
added later is refused to every session until it is allowed there.

A path that names another workflow is refused. A run or a data table that is not the session's answers `404`. So does a workflow outside a
folder session's folder. [Embed sessions](/guides/embed-sessions/) has the rest.

## Operations

<!-- generated:api-operations -->
The document a server serves holds 135 operations, all under `/api/v1`.
The document a server serves holds 133 operations, all under `/api/v1`.
<!-- /generated:api-operations -->

These are the operations around workflows. The [reference](/reference/api/) has all of them, with [data
tables](/reference/api/datastores/) and [tenants](/reference/api/tenants/). Paths are below `/api/v1`.

### Workflows

| Method | Path | Operation id |
| --- | --- | --- |
| POST | `/workflows` | `create-workflow` |
| POST | `/workflows/validate` | `validate-workflow-document` |
| GET | `/workflows` | `list-workflows` |
| GET | `/workflows/{id}` | `get-workflow` |
| GET | `/workflows/{id}/webhooks` | `list-workflow-webhooks` |
| GET | `/workflows/{id}/contract` | `get-workflow-contract` |
| PUT | `/workflows/{id}` | `update-workflow` |
| PUT | `/workflows/{id}/metadata` | `set-workflow-metadata` |
| DELETE | `/workflows/{id}` | `delete-workflow` |
| POST | `/workflows/{id}/run` | `run-workflow` |
| POST | `/workflows/{id}/run-draft` | `run-workflow-draft` |
| POST | `/workflows/{id}/duplicate` | `duplicate-workflow` |
| POST | `/workflows/{id}/activate` | `activate-workflow` |
| POST | `/workflows/{id}/deactivate` | `deactivate-workflow` |
| GET | `/workflows/{id}/versions` | `list-workflow-versions` |
| GET | `/workflows/{id}/versions/{versionId}` | `get-workflow-version` |
| POST | `/workflows/{id}/versions/{versionId}/publish` | `publish-workflow-version` |
| POST | `/workflows/{id}/versions/{versionId}/restore` | `restore-workflow-version` |
| GET | `/workflows/{id}/publish-events` | `list-workflow-publish-events` |
| GET | `/workflows/{id}/staging` | `get-workflow-staging` |
| PUT | `/workflows/{id}/staging` | `stage-workflow` |
| DELETE | `/workflows/{id}/staging` | `unstage-workflow` |
| POST | `/workflows/{id}/staging/promote` | `promote-workflow-staging` |
| POST | `/workflows/{id}/rollback` | `rollback-workflow` |

### Executions

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/executions` | `list-executions` |
| GET | `/executions/{id}` | `get-execution` |
| GET | `/executions/{id}/document` | `get-execution-document` |
| GET | `/executions/{id}/binary/{binaryId}` | `get-execution-binary` |
| POST | `/executions/{id}/cancel` | `cancel-execution` |
| POST | `/executions/{id}/retry` | `retry-execution` |
| POST | `/executions/{id}/chat-reply` | `reply-to-execution-chat` |
| DELETE | `/executions/{id}` | `delete-execution` |
| POST | `/executions/{id}/eval` | `eval-expression` |
| GET | `/executions/{id}/events` | `stream-execution-events` |

### Credentials

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/credential-types` | `list-credential-types` |
| POST | `/credential-types/{type}/test` | `test-credential-payload` |
| GET | `/credentials` | `list-credentials` |
| POST | `/credentials` | `create-credential` |
| GET | `/credentials/{id}` | `get-credential` |
| PUT | `/credentials/{id}` | `update-credential` |
| DELETE | `/credentials/{id}` | `delete-credential` |
| POST | `/credentials/{id}/test` | `test-credential` |
| POST | `/credentials/{id}/oauth/start` | `start-credential-oauth` |

Reading a credential never returns its secrets.

### Authentication and keys

| Method | Path | Operation id |
| --- | --- | --- |
| POST | `/auth/login` | `login` |
| POST | `/auth/logout` | `logout` |
| GET | `/setup` | `get-setup` |
| POST | `/setup/owner` | `create-owner` |
| GET | `/auth/me` | `get-me` |
| GET | `/api-keys` | `list-api-keys` |
| POST | `/api-keys` | `create-api-key` |
| DELETE | `/api-keys/{id}` | `revoke-api-key` |
| GET | `/oauth/request` | `get-app-request` |
| POST | `/oauth/request` | `answer-app-request` |
| GET | `/oauth/grants` | `list-connected-apps` |
| DELETE | `/oauth/grants/{id}` | `disconnect-app` |
| POST | `/stream-tickets` | `create-stream-ticket` |

### Schedules

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/schedules` | `list-schedules` |
| POST | `/schedules` | `create-schedule` |
| PUT | `/schedules/{id}` | `update-schedule` |
| DELETE | `/schedules/{id}` | `delete-schedule` |
| GET | `/schedules/preview` | `preview-schedule` |
| GET | `/schedules/timezones` | `list-schedule-timezones` |

`preview-schedule` stores nothing. It answers with the time zone, a description and the next runs of a cron
expression. `list-schedule-timezones` lists the zones that a `TZ=` in front of one may name.

### Overview

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/overview` | `get-overview` |

Counts of your workflows, schedules and credentials, the runs of the last 24 hours by result, and the five
newest failures.

### Usage

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/usage` | `get-usage` |

What your tenant used in a range of UTC days: runs, run time, model calls and tokens, by day, by month or in
total. Deleting runs does not change it, so you can bill from it. The operator reads any tenant's at
`GET /tenants/{id}/usage`.

### Endpoints

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/endpoints` | `list-endpoints` |
| GET | `/endpoints/openapi.json` | `get-endpoints-openapi` |
| GET | `/endpoints/host` | `get-endpoint-host` |
| PUT | `/endpoints/host` | `set-endpoint-host` |
| DELETE | `/endpoints/host` | `delete-endpoint-host` |
| GET | `/endpoint-keys` | `list-endpoint-keys` |
| POST | `/endpoint-keys` | `create-endpoint-key` |
| DELETE | `/endpoint-keys/{id}` | `delete-endpoint-key` |

The [API endpoints](/concepts/api-endpoints/) your tenant has published, and the keys (`kfk1_…`) that open
them, and the [host of its own](/concepts/api-endpoints/#a-host-for-your-api) they can be served at. A key's token is shown once, when you create it. `GET /endpoints/stats` (`get-endpoint-stats`) and
`GET /endpoints/requests` (`list-endpoint-requests`) show their traffic.

Embed sessions and keys bound to one workflow are refused here. A scoped key can list endpoint keys, and cannot
create or delete one, or set or clear the host.

### Variables

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/variables` | `list-variables` |
| POST | `/variables` | `create-variable` |
| PUT | `/variables/{id}` | `update-variable` |
| DELETE | `/variables/{id}` | `delete-variable` |

Workflows read them as [`$vars.KEY`](/reference/expression-grammar/#variables).

### Notifications

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/notifications/deliveries` | `list-notification-deliveries` |

The [notifications](/operate/notifications/) sent to your tenant, newest first, with their attempts, the last
answer and the next try.

### Host events

| Method | Path | Operation id |
| --- | --- | --- |
| POST | `/events` | `publish-event` |
| GET | `/events/subscriptions` | `list-event-subscriptions` |

One event starts every active workflow that listens for its type. The answer is `202`. `matched` has the
execution id of each workflow that started, and `filtered` says why others did not: `duplicate`, `inactive` or
`filter`. An event nobody listens for is accepted. Without an `Idempotency-Key` header, the body's `eventId` is the
key. See [Host events](/reference/api/host-events/).

### Tools

`GET /tools` (`list-tools`) lists the workflows that start with a Tool Trigger. `POST /tools/{name}/call`
(`call-tool`) runs one. It answers `200` with `succeeded` or `failed`, or `202` with `running` when it takes too long.
Embed sessions and keys bound to one workflow are refused. See [Tools for your AI agent](/guides/agent-tools/).

### Node types

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/node-types` | `list-node-types` |
| GET | `/node-types/{type}/icon` | `get-node-icon` |
| POST | `/node-types/{type}/load-options` | `load-node-property-options` |
| POST | `/node-types/{type}/load-schema` | `load-node-property-schema` |
| GET | `/expression-grammar` | `get-expression-grammar` |

### Interop

| Method | Path | Operation id |
| --- | --- | --- |
| POST | `/workflows/import` | `import-workflow` |
| POST | `/workflows/import-all` | `import-workflows` |
| POST | `/workflows/convert` | `convert-workflow-fragment` |
| GET | `/workflows/{id}/export` | `export-workflow` |

`GET /workflows/{id}/diagnostics` (`workflow-diagnostics`) reads the import report kept with a revision.

### Embed

| Method | Path | Operation id |
| --- | --- | --- |
| POST | `/embed-sessions` | `create-embed-session` |

### System

| Method | Path | Operation id |
| --- | --- | --- |
| GET | `/health` | `get-health` |
| GET | `/ready` | `get-ready` |
| GET | `/updates` | `get-updates` |
| POST | `/updates/check` | `check-updates` |

## If you change the API

The OpenAPI document comes from the Go code, and CI fails when something made from it is out of date. Run what
matches your change, and commit the result:

| Made from the API | Command |
| --- | --- |
| The editor's client | `pnpm generate:api` in `web/` |
| The SDK's types | `pnpm generate:types` in `sdk/` |
| The embed permit table | `make generate-embed-permits` |
| The API reference pages | `node scripts/generate-api-reference.mjs` |

When you change what the SDK exports, raise `SDK_VERSION` in `sdk/src/version.ts` and the version in
`sdk/package.json` together. `make sdk-version-check` compares them, and checks the licence.
