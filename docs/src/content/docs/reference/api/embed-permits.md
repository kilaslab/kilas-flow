---
title: Embed permit table
description: "Which operations an embed session may call, by scope."
sidebar:
  order: 14
---

<!-- Generated from scripts/embed-permits/embed-permits.json by scripts/generate-api-reference.mjs. Do not edit by hand. -->

Each column is an [embed session](/guides/embed-sessions/) with that one scope, on its own workflow or data table. A session with several scopes may call what any of them allows.

`workflow:write`, `workflow:run`, `workflow:publish` and `workflow:activate` include `workflow:read`, and `datastore:write` includes `datastore:read`. A session has scopes for a workflow or for a data table, never both.

An allowed operation can still be refused. A run of another workflow and another data table answer `404`. A save, publish or run answers `403` when the workflow reaches outside the session’s [confinement](/guides/embed-sessions/#confinement).

## Allowed operations

| Operation | `workflow:read` | `workflow:write` | `workflow:run` | `workflow:publish` | `workflow:activate` | `datastore:read` | `datastore:write` |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [`POST /api/v1/workflows/validate`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}/webhooks`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`POST /api/v1/workflows/{id}/webhooks/{nodeId}/listen`](/reference/api/workflows/) | no | no | yes | no | no | no | no |
| [`GET /api/v1/workflows/{id}/webhooks/{nodeId}/listen`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`DELETE /api/v1/workflows/{id}/webhooks/{nodeId}/listen`](/reference/api/workflows/) | no | no | yes | no | no | no | no |
| [`GET /api/v1/workflows/{id}/triggers`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}/contract`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`PUT /api/v1/workflows/{id}`](/reference/api/workflows/) | no | yes | no | no | no | no | no |
| [`POST /api/v1/workflows/{id}/run`](/reference/api/workflows/) | no | no | yes | no | no | no | no |
| [`POST /api/v1/workflows/{id}/activate`](/reference/api/workflows/) | no | no | no | no | yes | no | no |
| [`POST /api/v1/workflows/{id}/deactivate`](/reference/api/workflows/) | no | no | no | no | yes | no | no |
| [`GET /api/v1/workflows/{id}/versions`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}/versions/{versionId}`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`POST /api/v1/workflows/{id}/versions/{versionId}/publish`](/reference/api/workflows/) | no | no | no | yes | no | no | no |
| [`POST /api/v1/workflows/{id}/versions/{versionId}/restore`](/reference/api/workflows/) | no | yes | no | no | no | no | no |
| [`GET /api/v1/workflows/{id}/publish-events`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}/diagnostics`](/reference/api/workflows/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/executions`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/executions/{id}`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/executions/{id}/document`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/executions/{id}/binary/{binaryId}`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`POST /api/v1/executions/{id}/cancel`](/reference/api/executions/) | no | no | yes | no | no | no | no |
| [`POST /api/v1/executions/{id}/retry`](/reference/api/executions/) | no | no | yes | no | no | no | no |
| [`POST /api/v1/executions/{id}/chat-reply`](/reference/api/executions/) | no | no | yes | no | no | no | no |
| [`POST /api/v1/executions/{id}/eval`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/executions/{id}/events`](/reference/api/executions/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/credential-types`](/reference/api/credentials/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/credentials`](/reference/api/credentials/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/node-types`](/reference/api/nodes/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/node-types/{type}/icon`](/reference/api/nodes/) | yes | yes | yes | yes | yes | no | no |
| [`POST /api/v1/node-types/{type}/load-options`](/reference/api/nodes/) | yes | yes | yes | yes | yes | no | no |
| [`POST /api/v1/node-types/{type}/load-schema`](/reference/api/nodes/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/datastores/{id}`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`GET /api/v1/datastores/{id}/endpoint-workflow`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`POST /api/v1/datastores/{id}/rows`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`GET /api/v1/datastores/{id}/rows/{rowId}`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`GET /api/v1/datastores/{id}/rows`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`GET /api/v1/datastores/{id}/rows/count`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`PUT /api/v1/datastores/{id}/rows`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`POST /api/v1/datastores/{id}/rows/upsert`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`POST /api/v1/datastores/{id}/rows/increment`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`DELETE /api/v1/datastores/{id}/rows`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`POST /api/v1/datastores/{id}/rows/import`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`GET /api/v1/datastores/{id}/rows/import/{jobId}`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`GET /api/v1/datastores/{id}/rows/export`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`PUT /api/v1/datastores/{id}/rows/{rowId}/files/{column}`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`GET /api/v1/datastores/{id}/rows/{rowId}/files/{column}`](/reference/api/datastores/) | no | no | no | no | no | yes | yes |
| [`DELETE /api/v1/datastores/{id}/rows/{rowId}/files/{column}`](/reference/api/datastores/) | no | no | no | no | no | no | yes |
| [`POST /api/v1/workflows/convert`](/reference/api/interop/) | yes | yes | yes | yes | yes | no | no |
| [`GET /api/v1/workflows/{id}/export`](/reference/api/interop/) | yes | yes | yes | yes | yes | no | no |

`POST /api/v1/workflows/{id}/run-draft` needs both `workflow:run` and `workflow:write`.

## Refused operations

No scope opens these.

| Operation | Answer |
| --- | --- |
| [`POST /api/v1/workflows`](/reference/api/workflows/) | `403` This embed session cannot list workflows. |
| [`GET /api/v1/workflows`](/reference/api/workflows/) | `403` This embed session cannot list workflows. |
| [`PUT /api/v1/workflows/{id}/metadata`](/reference/api/workflows/) | `403` This embed session cannot set host metadata. |
| [`DELETE /api/v1/workflows/{id}`](/reference/api/workflows/) | `403` This embed session cannot delete a workflow. |
| [`POST /api/v1/workflows/{id}/duplicate`](/reference/api/workflows/) | `403` This embed session cannot duplicate workflows. |
| [`GET /api/v1/workflows/{id}/staging`](/reference/api/workflows/) | `403` This embed session cannot use staging. |
| [`PUT /api/v1/workflows/{id}/staging`](/reference/api/workflows/) | `403` This embed session cannot use staging. |
| [`DELETE /api/v1/workflows/{id}/staging`](/reference/api/workflows/) | `403` This embed session cannot use staging. |
| [`POST /api/v1/workflows/{id}/staging/promote`](/reference/api/workflows/) | `403` This embed session cannot use staging. |
| [`POST /api/v1/workflows/{id}/rollback`](/reference/api/workflows/) | `403` This embed session cannot use staging. |
| [`DELETE /api/v1/executions/{id}`](/reference/api/executions/) | `403` This embed session cannot delete an execution. |
| [`POST /api/v1/credential-types/{type}/test`](/reference/api/credentials/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/credentials`](/reference/api/credentials/) | `403` This embed session cannot manage credentials. |
| [`GET /api/v1/credentials/{id}`](/reference/api/credentials/) | `403` This embed session cannot use this endpoint. |
| [`PUT /api/v1/credentials/{id}`](/reference/api/credentials/) | `403` This embed session cannot manage credentials. |
| [`DELETE /api/v1/credentials/{id}`](/reference/api/credentials/) | `403` This embed session cannot manage credentials. |
| [`POST /api/v1/credentials/{id}/test`](/reference/api/credentials/) | `403` This embed session cannot manage credentials. |
| [`POST /api/v1/credentials/{id}/oauth/start`](/reference/api/credentials/) | `403` This embed session cannot manage credentials. |
| [`GET /api/v1/setup`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/setup/owner`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/auth/login`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/auth/logout`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/auth/me`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/api-keys`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/api-keys`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`DELETE /api/v1/api-keys/{id}`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/oauth/request`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/oauth/request`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/oauth/grants`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`DELETE /api/v1/oauth/grants/{id}`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/stream-tickets`](/reference/api/auth/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/schedules`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`POST /api/v1/schedules`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`PUT /api/v1/schedules/{id}`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`DELETE /api/v1/schedules/{id}`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`GET /api/v1/schedules/preview`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`GET /api/v1/schedules/timezones`](/reference/api/schedules/) | `403` This embed session cannot manage schedules. |
| [`GET /api/v1/overview`](/reference/api/overview/) | `403` This embed session cannot read the workspace overview. |
| [`GET /api/v1/usage`](/reference/api/usage/) | `403` This embed session cannot read usage. |
| [`GET /api/v1/endpoints`](/reference/api/endpoints/) | `403` This embed session cannot list the workspace's endpoints. |
| [`GET /api/v1/endpoints/openapi.json`](/reference/api/endpoints/) | `403` This embed session cannot list the workspace's endpoints. |
| [`GET /api/v1/endpoints/host`](/reference/api/endpoints/) | `403` This embed session cannot change the workspace's host. |
| [`PUT /api/v1/endpoints/host`](/reference/api/endpoints/) | `403` This embed session cannot change the workspace's host. |
| [`DELETE /api/v1/endpoints/host`](/reference/api/endpoints/) | `403` This embed session cannot change the workspace's host. |
| [`GET /api/v1/endpoints/stats`](/reference/api/endpoints/) | `403` This embed session cannot list the workspace's endpoints. |
| [`GET /api/v1/endpoints/requests`](/reference/api/endpoints/) | `403` This embed session cannot list the workspace's endpoints. |
| [`GET /api/v1/endpoint-keys`](/reference/api/endpoints/) | `403` This embed session cannot manage endpoint keys. |
| [`POST /api/v1/endpoint-keys`](/reference/api/endpoints/) | `403` This embed session cannot manage endpoint keys. |
| [`DELETE /api/v1/endpoint-keys/{id}`](/reference/api/endpoints/) | `403` This embed session cannot manage endpoint keys. |
| [`GET /api/v1/variables`](/reference/api/variables/) | `403` This embed session cannot manage variables. |
| [`POST /api/v1/variables`](/reference/api/variables/) | `403` This embed session cannot manage variables. |
| [`PUT /api/v1/variables/{id}`](/reference/api/variables/) | `403` This embed session cannot manage variables. |
| [`DELETE /api/v1/variables/{id}`](/reference/api/variables/) | `403` This embed session cannot manage variables. |
| [`GET /api/v1/notifications/deliveries`](/reference/api/notifications/) | `403` This embed session cannot read notification deliveries. |
| [`POST /api/v1/events`](/reference/api/host-events/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/events/subscriptions`](/reference/api/host-events/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/tools`](/reference/api/tools/) | `403` This embed session cannot use the workspace's tools. |
| [`POST /api/v1/tools/{name}/call`](/reference/api/tools/) | `403` This embed session cannot use the workspace's tools. |
| [`GET /api/v1/expression-grammar`](/reference/api/nodes/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/datastores`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`POST /api/v1/datastores`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`PUT /api/v1/datastores/{id}`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`DELETE /api/v1/datastores/{id}`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`POST /api/v1/datastores/{id}/columns`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`PUT /api/v1/datastores/{id}/columns/{name}`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`PUT /api/v1/datastores/{id}/columns/{name}/unique`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`DELETE /api/v1/datastores/{id}/columns/{name}`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`POST /api/v1/datastores/{id}/clear`](/reference/api/datastores/) | `403` This embed session cannot manage datastores. |
| [`GET /api/v1/tenants`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/tenants/{id}`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`PATCH /api/v1/tenants/{id}`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`DELETE /api/v1/tenants/{id}`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/tenants/{id}/users`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants/{id}/users`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants/{id}/users/{userId}/disable`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants/{id}/users/{userId}/enable`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants/{id}/users/{userId}/password`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/tenants/{id}/api-keys`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/tenants/{id}/usage`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/endpoint-hosts`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`DELETE /api/v1/endpoint-hosts/{host}`](/reference/api/tenants/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/workflows/import`](/reference/api/interop/) | `403` This embed session cannot import workflows. |
| [`POST /api/v1/workflows/import-all`](/reference/api/interop/) | `403` This embed session cannot import workflows. |
| [`POST /api/v1/embed-sessions`](/reference/api/embed/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/health`](/reference/api/system/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/ready`](/reference/api/system/) | `403` This embed session cannot use this endpoint. |
| [`GET /api/v1/updates`](/reference/api/system/) | `403` This embed session cannot use this endpoint. |
| [`POST /api/v1/updates/check`](/reference/api/system/) | `403` This embed session cannot use this endpoint. |

## Workspace sessions

A [workspace session](/guides/embed-sessions/#workspace-sessions) is for a folder of workflows. It may call these operations and no others.

| Operation | `workflow:read` | `workflow:write` | Inside the folder |
| --- | --- | --- | --- |
| [`POST /api/v1/workflows`](/reference/api/workflows/) | no | yes | The workflow is created in the session’s folder. A body with `metadata` answers `403`, and the session’s confinement applies. |
| [`GET /api/v1/workflows`](/reference/api/workflows/) | yes | yes | The list holds only the workflows in the session’s folder, without their metadata. A `metadata` filter answers `403`. |
| [`GET /api/v1/workflows/{id}`](/reference/api/workflows/) | yes | yes | A workflow outside the session’s folder answers `404`. |
| [`POST /api/v1/workflows/{id}/duplicate`](/reference/api/workflows/) | no | yes | A workflow outside the session’s folder answers `404`. The copy goes in the folder and keeps no other metadata. |
