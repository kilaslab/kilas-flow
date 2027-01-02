---
title: Workflows
description: "Create, read, update, run, activate and version workflows."
sidebar:
  order: 1
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Create a workflow draft

`POST /api/v1/workflows` (`create-workflow`)

Creates revision 1 of a canonical workflow document. Body.metadata optionally sets the workflow's host metadata in the same request; an embed session and an agent token may not set it.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "schemaVersion": 1,
  "name": "Hello",
  "nodes": [
    {
      "id": "start",
      "name": "Start",
      "type": "kilasflow.manual",
      "typeVersion": 1,
      "position": {
        "x": 0,
        "y": 0
      }
    }
  ],
  "connections": [],
  "settings": {}
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates. |

| Body field | Type | Description |
| --- | --- | --- |
| `baseVersionId` | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `connections` | array of object, required |  |
| `connections[].id` | string, required |  |
| `connections[].kind` | string, required |  |
| `connections[].source` | object, required |  |
| `connections[].source.nodeId` | string, required |  |
| `connections[].source.port` | string, required |  |
| `connections[].target` | object, required |  |
| `connections[].target.nodeId` | string, required |  |
| `connections[].target.port` | string, required |  |
| `metadata` | object | Host metadata the new workflow starts with. Absent or empty means none. Set it in the same request rather than afterwards so the workflow never exists unlabelled. Same rules as PUT /workflows/{id}/metadata. |
| `name` | string, required |  |
| `nodes` | array of object, required |  |
| `nodes[].credentials` | object |  |
| `nodes[].disabled` | boolean |  |
| `nodes[].id` | string, required |  |
| `nodes[].name` | string, required |  |
| `nodes[].parameters` | object |  |
| `nodes[].position` | object, required |  |
| `nodes[].position.x` | number, required |  |
| `nodes[].position.y` | number, required |  |
| `nodes[].settings` | object |  |
| `nodes[].type` | string, required |  |
| `nodes[].typeVersion` | number, required | Node type version. A decimal such as 1, 4.2, or a YYYYMM value such as 202502. Omit it to use the registered default. |
| `pinData` | object | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them. |
| `schemaVersion` | integer, required |  |
| `settings` | object, required |  |
| `tags` | array of string | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag=. |

**Answers** `201`:

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {
          "id": "string",
          "kind": "string",
          "source": {},
          "target": {}
        }
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {
          "credentials": {},
          "disabled": false,
          "id": "string",
          "name": "string",
          "parameters": {},
          "position": {},
          "settings": {},
          "type": "string",
          "typeVersion": 1
        }
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
      "staging": {
        "allow": [
          "string"
        ],
        "collections": {},
        "credentials": {},
        "dataTables": {},
        "revision": 0,
        "versionId": "string",
        "workflows": {}
      },
      "tags": [
        "string"
      ]
    },
    "id": "string",
    "revision": 0,
    "schemaVersion": 0,
    "workflowId": "string"
  },
  "createdAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "latestVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {
          "id": "string",
          "kind": "string",
          "source": {},
          "target": {}
        }
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {
          "credentials": {},
          "disabled": false,
          "id": "string",
          "name": "string",
          "parameters": {},
          "position": {},
          "settings": {},
          "type": "string",
          "typeVersion": 1
        }
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
      "staging": {
        "allow": [
          "string"
        ],
        "collections": {},
        "credentials": {},
        "dataTables": {},
        "revision": 0,
        "versionId": "string",
        "workflows": {}
      },
      "tags": [
        "string"
      ]
    },
    "id": "string",
    "revision": 0,
    "schemaVersion": 0,
    "workflowId": "string"
  },
  "metadata": {},
  "name": "string",
  "updatedAt": "2026-01-02T15:04:05Z"
}
```

Can be missing: `activeVersion`, `metadata`.

| Field | Description |
| --- | --- |
| `metadata` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |

A [workspace session](/guides/embed-sessions/#workspace-sessions) needs `workflow:write`. The workflow is created in the session’s folder. A body with `metadata` answers `403`, and the session’s confinement applies.

## Validate a workflow document

`POST /api/v1/workflows/validate` (`validate-workflow-document`)

Compiles the supplied document with the same compiler activation uses and answers the diagnostics, saving nothing. The catalogue is narrowed to the caller's tenant, so a document that references a node this workspace may not use says so here rather than at activation.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/validate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "schemaVersion": 1,
  "name": "Hello",
  "nodes": [
    {
      "id": "start",
      "name": "Start",
      "type": "kilasflow.manual",
      "typeVersion": 1,
      "position": {
        "x": 0,
        "y": 0
      }
    }
  ],
  "connections": [],
  "settings": {}
}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `baseVersionId` | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `connections` | array of object, required |  |
| `connections[].id` | string, required |  |
| `connections[].kind` | string, required |  |
| `connections[].source` | object, required |  |
| `connections[].source.nodeId` | string, required |  |
| `connections[].source.port` | string, required |  |
| `connections[].target` | object, required |  |
| `connections[].target.nodeId` | string, required |  |
| `connections[].target.port` | string, required |  |
| `name` | string, required |  |
| `nodes` | array of object, required |  |
| `nodes[].credentials` | object |  |
| `nodes[].disabled` | boolean |  |
| `nodes[].id` | string, required |  |
| `nodes[].name` | string, required |  |
| `nodes[].parameters` | object |  |
| `nodes[].position` | object, required |  |
| `nodes[].position.x` | number, required |  |
| `nodes[].position.y` | number, required |  |
| `nodes[].settings` | object |  |
| `nodes[].type` | string, required |  |
| `nodes[].typeVersion` | number, required | Node type version. A decimal such as 1, 4.2, or a YYYYMM value such as 202502. Omit it to use the registered default. |
| `pinData` | object | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them. |
| `schemaVersion` | integer, required |  |
| `settings` | object, required |  |
| `tags` | array of string | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag=. |

**Answers** `200`:

```json
{
  "diagnostics": [
    {
      "credentialTypes": [
        "string"
      ],
      "field": "string",
      "nodeId": "string",
      "nodeName": "string",
      "reason": "string",
      "replacement": "string",
      "replacementType": "string",
      "severity": "blocking",
      "type": "string",
      "typeVersion": 1
    }
  ],
  "valid": false,
  "warnings": [
    {
      "field": "string",
      "nodeId": "string",
      "reason": "string"
    }
  ]
}
```

Can be missing: `warnings`.

| Field | Description |
| --- | --- |
| `diagnostics` | What the compiler refused, and every expression that does not parse, reads a name that means nothing or names a node the workflow does not have, stated as the import report states it: severity blocking, the node where one is named, the field as a JSON pointer, and the reason naming the node and the parameter by its label. |
| `valid` | True when the document compiles and would run. |
| `warnings` | What may still fail, or not do what was meant: a credential that is gone or not connected, a parameter or a choice the node doesn't have, an expression stored as plain text, a text in an on/off or a number setting that is neither, a Go Code node this server has no toolchain to compile, and a name that means nothing in a part of an expression that only some items reach. A warning never makes the document invalid. |

**Embed sessions** need `workflow:read`.

## List workflows

`GET /api/v1/workflows` (`list-workflows`)

Returns one page of workflow summaries, newest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page. ?tag= and ?metadata= narrow the list; every filter given must match.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `limit` | query | integer | Maximum workflows to return (default 100). |
| `cursor` | query | string | Opaque cursor from the previous page's X-Next-Cursor header. |
| `tag` | query | string | Keep only workflows whose latest revision carries this tag; case is ignored. |
| `metadata` | query | array of string | Keep only workflows whose host metadata matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included. |

**Answers** `200`:

```json
[
  {
    "active": false,
    "failingTriggers": 0,
    "id": "string",
    "latestRevision": 0,
    "metadata": {},
    "name": "string",
    "tags": [
      "string"
    ],
    "updatedAt": "2026-01-02T15:04:05Z"
  }
]
```

Can be missing: `failingTriggers`, `metadata`.

| Field | Description |
| --- | --- |
| `failingTriggers` | How many triggers of the active workflow do not work now, because a service refuses them or cannot be reached. Absent when there are none. GET /workflows/{id}/triggers says which and why. |
| `metadata` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `tags` | The latest revision's tags, in the order they were written; empty when it has none. |

A [workspace session](/guides/embed-sessions/#workspace-sessions) needs `workflow:read`. The list holds only the workflows in the session’s folder, without their metadata. A `metadata` filter answers `403`.

## Get a workflow

`GET /api/v1/workflows/{id}` (`get-workflow`)

Returns the current canonical document and lifecycle metadata.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200` with the same body as [Create a workflow draft](#create-a-workflow-draft).

**Embed sessions** need `workflow:read`, and reach only their own workflow. A [workspace session](/guides/embed-sessions/#workspace-sessions) needs `workflow:read`. A workflow outside the session’s folder answers `404`.

## List a workflow's webhook URLs

`GET /api/v1/workflows/{id}/webhooks` (`list-workflow-webhooks`)

Returns every webhook trigger's public address. The opaque route is minted on first read and reused forever, so the URL is known before activation and unchanged by it.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/webhooks" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200`:

```json
[
  {
    "method": "string",
    "nodeId": "string",
    "nodeName": "string",
    "path": "string",
    "url": "https://flows.example"
  }
]
```

Can be missing: `nodeName`.

| Field | Description |
| --- | --- |
| `nodeName` | The trigger's name, in the answer to an import. |

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Wait for one test request

`POST /api/v1/workflows/{id}/webhooks/{nodeId}/listen` (`listen-for-webhook-request`)

Lets a webhook trigger of a workflow that is not active take the next request to its address, for 5 minutes or as many seconds as you say.

The request is checked as it is on an active workflow, kept for 15 minutes, and starts no run. While the trigger waits, and once the request came, a second call answers how it stands, like get-webhook-listen. Send restart to wait for another one. The trigger is taken from the latest saved revision. Answers 409 while the workflow is active, because a request then runs it, and 422 for a trigger that has no address of this kind: a form, a chat, an MCP server and an API endpoint.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/webhooks/{nodeId}/listen" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `nodeId` | path | string, required | Trigger node identifier. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `restart` | boolean | Start over: forget a request that came already, and wait for the next one. |
| `seconds` | integer | How long to wait for the request. 300 when it is left out. |

**Answers** `200`:

```json
{
  "expiresAt": "2026-01-02T15:04:05Z",
  "files": 0,
  "methods": [
    "string"
  ],
  "nodeId": "string",
  "receivedAt": "2026-01-02T15:04:05Z",
  "request": null,
  "state": "none",
  "url": "https://flows.example"
}
```

Can be missing: `expiresAt`, `files`, `receivedAt`, `request`.

| Field | Description |
| --- | --- |
| `expiresAt` | When the window closes or, once a request came, until when it is kept. |
| `files` | How many files the request had. They are not kept. |
| `methods` | The HTTP methods the trigger takes. |
| `nodeId` | The trigger node. |
| `receivedAt` | When the request came. |
| `request` | The request as the trigger hands it to the workflow. Secrets in it, such as an Authorization header, read [redacted]. Send it as input to POST /workflows/{id}/run to try the workflow with it. |
| `state` | none: nobody waits for a request, or the time is over. waiting: the next request to the address is kept. received: it came, and is in request. One of `none`, `waiting` or `received`. |
| `url` | The trigger's address, the same one that answers once the workflow is active. |

**Embed sessions** need `workflow:run`, and reach only their own workflow.

## Read the test request a webhook got

`GET /api/v1/workflows/{id}/webhooks/{nodeId}/listen` (`get-webhook-listen`)

Says whether the trigger still waits for a test request, and returns the request once it came. Ask every second or two while you wait.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/webhooks/{nodeId}/listen" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `nodeId` | path | string, required | Trigger node identifier. |

**Answers** `200` with the same body as [Wait for one test request](#wait-for-one-test-request).

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Stop waiting for a test request

`DELETE /api/v1/workflows/{id}/webhooks/{nodeId}/listen` (`stop-webhook-listen`)

Closes the window and deletes the request it got. Does nothing when there is none.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/workflows/{id}/webhooks/{nodeId}/listen" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `nodeId` | path | string, required | Trigger node identifier. |

**Answers** `204` with no body.

**Embed sessions** need `workflow:run`, and reach only their own workflow.

## List how a workflow's triggers are doing

`GET /api/v1/workflows/{id}/triggers` (`list-workflow-triggers`)

Returns the state of each trigger of an active workflow that polls a service or holds a connection open: Gmail, IMAP, RabbitMQ, Kafka, a Telegram bot that is polled and the like.

A trigger that cannot log in or reach its server says so here. Webhooks, schedules and forms wait to be called and are not listed, unless the workspace has used its runs for the month (limits.maxExecutionsPerMonth): then every trigger is, with problem monthly_limit. The list is empty while the workflow is inactive.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/triggers" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200`:

```json
[
  {
    "kind": "poll",
    "lastCheckAt": "2026-01-02T15:04:05Z",
    "nextCheckAt": "2026-01-02T15:04:05Z",
    "nodeId": "string",
    "nodeType": "string",
    "ownProblem": "unreachable",
    "problem": "unreachable",
    "since": "2026-01-02T15:04:05Z",
    "state": "starting"
  }
]
```

Can be missing: `lastCheckAt`, `nextCheckAt`, `ownProblem`, `problem`, `since`.

| Field | Description |
| --- | --- |
| `kind` | poll asks the service at intervals; connection holds a subscription open; call waits to be called or for its time, like a webhook or a schedule, and is listed only while the workspace has no runs left for the month. One of `poll`, `connection` or `call`. |
| `lastCheckAt` | When the last poll that succeeded ended. Absent for a connection. |
| `nextCheckAt` | When the next poll is due. Absent for a connection, which is tried again by itself: within a minute, or within half an hour for a problem somebody has to solve. With monthly_limit, when the next month begins. |
| `nodeId` | The trigger node. |
| `ownProblem` | With problem monthly_limit: what else is wrong with this trigger, as far as it is known. It has to be solved as well before the trigger starts runs again. A trigger that polls is looked after about once an hour meanwhile, without taking anything new. One of `unreachable`, `timeout`, `tls`, `address_not_allowed`, `login_refused`, `no_access`, `not_found`, `credential_missing`, `credential_unusable`, `in_use`, `too_large`, `rate_limited`, `service_error`, `unexpected_answer`, `queue_full`, `monthly_limit`, `partition_offline`, `over_limit` or `other`. |
| `problem` | What is wrong. With state ok it is a warning: the trigger works, but not on everything. The error itself is in the server's log. One of `unreachable`, `timeout`, `tls`, `address_not_allowed`, `login_refused`, `no_access`, `not_found`, `credential_missing`, `credential_unusable`, `in_use`, `too_large`, `rate_limited`, `service_error`, `unexpected_answer`, `queue_full`, `monthly_limit`, `partition_offline`, `over_limit` or `other`. |
| `since` | When the problem began or, without one, when the connection was opened. |
| `state` | starting: not polled or connected yet. ok: the last poll succeeded, or the connection stands. waiting: no server has taken the connection. That lasts seconds, but longer with problem over_limit, and when the servers have no room or the workspace may not use this node type. failing: it does not work, for the reason problem gives, and is tried again. Every trigger is failing with problem monthly_limit while the workspace has used its runs for the month. One of `starting`, `ok`, `waiting` or `failing`. |

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Describe a workflow's input and output contract

`GET /api/v1/workflows/{id}/contract` (`get-workflow-contract`)

Returns the JSON Schema of the input the workflow's "When Executed by Another Workflow" trigger declares (its expected fields) and of the output the workflow declares in `settings.outputSchema`, for the revision a call would run: the active one, or the latest draft when the workflow is not active.

A side the workflow does not declare is `{"type": "object"}` with `declared: false`. Declared fields are a check, never a filter, so the input schema allows additional properties.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/contract" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200`:

```json
{
  "active": false,
  "entry": {
    "nodeId": "string",
    "nodeName": "string",
    "nodeType": "string"
  },
  "input": {
    "declared": false,
    "schema": {}
  },
  "name": "string",
  "output": {
    "declared": false,
    "schema": {}
  },
  "source": "active",
  "versionId": "string",
  "workflowId": "string"
}
```

| Field | Description |
| --- | --- |
| `source` | One of `active` or `draft`. |

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Save a workflow draft

`PUT /api/v1/workflows/{id}` (`update-workflow`)

Appends an immutable revision, including incomplete drafts.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "schemaVersion": 1,
  "name": "Hello",
  "nodes": [
    {
      "id": "start",
      "name": "Start",
      "type": "kilasflow.manual",
      "typeVersion": 1,
      "position": {
        "x": 0,
        "y": 0
      }
    }
  ],
  "connections": [],
  "settings": {}
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `If-Match` | header | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates. |

| Body field | Type | Description |
| --- | --- | --- |
| `baseVersionId` | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `connections` | array of object, required |  |
| `connections[].id` | string, required |  |
| `connections[].kind` | string, required |  |
| `connections[].source` | object, required |  |
| `connections[].source.nodeId` | string, required |  |
| `connections[].source.port` | string, required |  |
| `connections[].target` | object, required |  |
| `connections[].target.nodeId` | string, required |  |
| `connections[].target.port` | string, required |  |
| `name` | string, required |  |
| `nodes` | array of object, required |  |
| `nodes[].credentials` | object |  |
| `nodes[].disabled` | boolean |  |
| `nodes[].id` | string, required |  |
| `nodes[].name` | string, required |  |
| `nodes[].parameters` | object |  |
| `nodes[].position` | object, required |  |
| `nodes[].position.x` | number, required |  |
| `nodes[].position.y` | number, required |  |
| `nodes[].settings` | object |  |
| `nodes[].type` | string, required |  |
| `nodes[].typeVersion` | number, required | Node type version. A decimal such as 1, 4.2, or a YYYYMM value such as 202502. Omit it to use the registered default. |
| `pinData` | object | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them. |
| `schemaVersion` | integer, required |  |
| `settings` | object, required |  |
| `tags` | array of string | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag=. |

**Answers** `200` with the same body as [Create a workflow draft](#create-a-workflow-draft).

**Embed sessions** need `workflow:write`, and reach only their own workflow.

## Set a workflow's host metadata

`PUT /api/v1/workflows/{id}/metadata` (`set-workflow-metadata`)

Replaces the workflow's host metadata — the host's own key/value labels, such as an external reference, a folder or a flag — with the map in the body, and answers the workflow.

Keys the body leaves out are removed; an empty object clears it. No revision is appended and updatedAt is unchanged: metadata is the host's, not part of the workflow document. Only the tenant's own key or the dashboard may set it; an embed session and an agent token are refused with 403. The host's own key/value labels for this workflow, such as an external reference, a folder or a flag. At most 32 keys; each key 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -; each value at most 512 bytes; at most 8 KiB as JSON. Not part of the workflow document or its revisions. Set only with the tenant's own key or the dashboard: an embed session or an agent token is refused with 403. Filter the list by it with ?metadata=key=value.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/workflows/{id}/metadata" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"metadata":{"externalRef":"rule-7","folder":"sales"}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `metadata` | object, required | The workflow's whole host metadata after this request: keys absent here are removed, and an empty object clears it. |

**Answers** `200` with the same body as [Create a workflow draft](#create-a-workflow-draft).

## Delete a workflow

`DELETE /api/v1/workflows/{id}` (`delete-workflow`)

Soft-deletes a workflow while retaining audit evidence.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `204` with no body.

## Queue a manual workflow run

`POST /api/v1/workflows/{id}/run` (`run-workflow`)

Validates and queues a saved revision without requiring activation.

Body.workflowVersionId pins the revision to run; omit it to run the latest. Body.triggerNodeId selects the trigger to start from; omit it to run every trigger, and a node that cannot start a run is refused with 422. Body.destinationNodeId runs only up to one node, reusing what still holds from the workflow's last manual run. Pinned data replays in a manual run only. Send Idempotency-Key to make a retry safe.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/run" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"input":{"orderId":42}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `Idempotency-Key` | header | string | Makes a retry safe. See [Idempotent requests](/guides/idempotency/). |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `destinationMode` | string | With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it. One of `inclusive` or `exclusive`. |
| `destinationNodeId` | string | Run only up to this node: the node and the nodes it needs. A node above it whose output from the workflow's last finished manual run still holds (nothing at or above that node changed since, and the run input is the same) is not executed again; its earlier output is fed and its node run reads reused. A pinned node feeds its pinned items. A run without an input, which null and {} are too, starts as that last run did: from its trigger, unless triggerNodeId names one, and with its input. A step after it may still be incomplete: only what the run gets to is checked. Omit to run the whole graph. |
| `input` | any | The item the run starts with: a JSON object. Omit it, or send null, for an empty item. |
| `test` | boolean | Mark the run as a test run. Every request a node pack makes for it carries X-KilasFlow-Execution-Test: true, expressions read $execution.test as true, and its retries and sub-workflow runs stay test runs, so a host API can answer without real side effects. |
| `triggerNodeId` | string | Trigger node this manual run starts from. Omit to run every trigger, or with destinationNodeId and no input the one the last run started from. |
| `workflowVersionId` | string | Revision to run. Omit to run the workflow's latest revision. |

**Answers** `202`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "destinationMode": "inclusive",
  "destinationNodeId": "string",
  "draft": false,
  "id": "string",
  "input": null,
  "reusedExecutionId": "string",
  "status": "string",
  "test": false,
  "trigger": "string",
  "triggerNodeId": "string",
  "workflowId": "string",
  "workflowVersionId": "string"
}
```

Can be missing: `destinationMode`, `destinationNodeId`, `draft`, `input`, `reusedExecutionId`, `test`, `triggerNodeId`.

| Field | Description |
| --- | --- |
| `destinationMode` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). One of `inclusive` or `exclusive`. |
| `destinationNodeId` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `reusedExecutionId` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `test` | True when the run was queued as a test run. |

**Embed sessions** need `workflow:run`, and reach only their own workflow. What would run is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.

## Queue a manual run of an unsaved draft

`POST /api/v1/workflows/{id}/run-draft` (`run-workflow-draft`)

Validates and queues the workflow document in the request body as a manual run of this workflow, without saving it: no revision is created, and the document is kept only with the execution it was queued for.

The document is held to everything a save and a run are held to, so the caller needs both the write and the run scope. The execution reads draft: true, and its workflowVersionId names the revision that was the latest when it was queued. It takes no Idempotency-Key: it is the editor's test run, not an integration's.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/run-draft" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "document": {
    "schemaVersion": 1,
    "name": "Hello",
    "nodes": [
      {
        "id": "start",
        "name": "Start",
        "type": "kilasflow.manual",
        "typeVersion": 1,
        "position": {
          "x": 0,
          "y": 0
        }
      }
    ],
    "connections": [],
    "settings": {}
  }
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `destinationMode` | string | With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it. One of `inclusive` or `exclusive`. |
| `destinationNodeId` | string | Run only up to this node, as in the run of a saved revision. |
| `document` | object, required | The workflow document to run. It is validated and checked exactly as a save of it would be, and it is not saved: no revision is created. baseVersionId is ignored. |
| `document.baseVersionId` | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `document.connections` | array of object, required |  |
| `document.connections[].id` | string, required |  |
| `document.connections[].kind` | string, required |  |
| `document.connections[].source` | object, required |  |
| `document.connections[].source.nodeId` | string, required |  |
| `document.connections[].source.port` | string, required |  |
| `document.connections[].target` | object, required |  |
| `document.connections[].target.nodeId` | string, required |  |
| `document.connections[].target.port` | string, required |  |
| `document.name` | string, required |  |
| `document.nodes` | array of object, required |  |
| `document.nodes[].credentials` | object |  |
| `document.nodes[].disabled` | boolean |  |
| `document.nodes[].id` | string, required |  |
| `document.nodes[].name` | string, required |  |
| `document.nodes[].parameters` | object |  |
| `document.nodes[].position` | object, required |  |
| `document.nodes[].position.x` | number, required |  |
| `document.nodes[].position.y` | number, required |  |
| `document.nodes[].settings` | object |  |
| `document.nodes[].type` | string, required |  |
| `document.nodes[].typeVersion` | number, required | Node type version. A decimal such as 1, 4.2, or a YYYYMM value such as 202502. Omit it to use the registered default. |
| `document.pinData` | object | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them. |
| `document.schemaVersion` | integer, required |  |
| `document.settings` | object, required |  |
| `document.tags` | array of string | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag=. |
| `input` | any | The item the run starts with: a JSON object. Omit it, or send null, for an empty item. |
| `test` | boolean | Mark the run as a test run, as in the run of a saved revision. |
| `triggerNodeId` | string | Trigger node this manual run starts from. Omit to run every trigger, or with destinationNodeId and no input the one the last run started from. |

**Answers** `202` with the same body as [Queue a manual workflow run](#queue-a-manual-workflow-run).

**Embed sessions** need both `workflow:run` and `workflow:write`, and reach only their own workflow. What would run is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.

## Duplicate a workflow

`POST /api/v1/workflows/{id}/duplicate` (`duplicate-workflow`)

Copies a workflow's latest revision, and its host metadata, into a new workflow of the same tenant, named after the source with (copy) after it unless the request names one.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/duplicate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `name` | string | Name for the copy; defaults to the source name followed by (copy). |

**Answers** `201` with the same body as [Create a workflow draft](#create-a-workflow-draft).

A [workspace session](/guides/embed-sessions/#workspace-sessions) needs `workflow:write`. A workflow outside the session’s folder answers `404`. The copy goes in the folder and keeps no other metadata.

## Activate latest workflow revision

`POST /api/v1/workflows/{id}/activate` (`activate-workflow`)

Compiles the latest revision before pinning it as active.

Send If-Match to activate only the revision you looked at. The answer's notices say what the workflow still needs: a URL to paste into a service's settings, or a Data table step its table will refuse. The workflow is active either way. Activating a workflow that is not active yet is refused with 409 and `active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/activate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends. |
| `If-Match` | header | string | The latest version ID you looked at; when a newer one exists, nothing is activated and the answer is 409. |

**Answers** `200`:

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {
          "id": "string",
          "kind": "string",
          "source": {},
          "target": {}
        }
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {
          "credentials": {},
          "disabled": false,
          "id": "string",
          "name": "string",
          "parameters": {},
          "position": {},
          "settings": {},
          "type": "string",
          "typeVersion": 1
        }
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
      "staging": {
        "allow": [
          "string"
        ],
        "collections": {},
        "credentials": {},
        "dataTables": {},
        "revision": 0,
        "versionId": "string",
        "workflows": {}
      },
      "tags": [
        "string"
      ]
    },
    "id": "string",
    "revision": 0,
    "schemaVersion": 0,
    "workflowId": "string"
  },
  "createdAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "latestVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {
          "id": "string",
          "kind": "string",
          "source": {},
          "target": {}
        }
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {
          "credentials": {},
          "disabled": false,
          "id": "string",
          "name": "string",
          "parameters": {},
          "position": {},
          "settings": {},
          "type": "string",
          "typeVersion": 1
        }
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
      "staging": {
        "allow": [
          "string"
        ],
        "collections": {},
        "credentials": {},
        "dataTables": {},
        "revision": 0,
        "versionId": "string",
        "workflows": {}
      },
      "tags": [
        "string"
      ]
    },
    "id": "string",
    "revision": 0,
    "schemaVersion": 0,
    "workflowId": "string"
  },
  "metadata": {},
  "name": "string",
  "notices": [
    {
      "message": "string",
      "nodeId": "string",
      "nodeType": "string"
    }
  ],
  "updatedAt": "2026-01-02T15:04:05Z"
}
```

Can be missing: `activeVersion`, `metadata`.

| Field | Description |
| --- | --- |
| `metadata` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |

**Embed sessions** need `workflow:activate`, and reach only their own workflow.

## Deactivate workflow

`POST /api/v1/workflows/{id}/deactivate` (`deactivate-workflow`)

Idempotently disables trigger execution while retaining published history.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/deactivate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends. |

**Answers** `200` with the same body as [Create a workflow draft](#create-a-workflow-draft).

**Embed sessions** need `workflow:activate`, and reach only their own workflow.

## List workflow revisions

`GET /api/v1/workflows/{id}/versions` (`list-workflow-versions`)

Returns one page of a workflow's version history, newest first. Summaries carry no document.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/versions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `limit` | query | integer | Maximum revisions to return (default 25). |
| `cursor` | query | string | Opaque cursor from a previous listing's nextCursor. |

**Answers** `200`:

```json
{
  "items": [
    {
      "actorId": "string",
      "actorKeyId": "string",
      "actorKind": "user",
      "actorLabel": "string",
      "actorMeta": [
        "string"
      ],
      "createdAt": "2026-01-02T15:04:05Z",
      "createdBy": "string",
      "draft": false,
      "id": "string",
      "label": "string",
      "published": false,
      "revision": 0,
      "schemaVersion": 0,
      "workflowId": "string"
    }
  ],
  "nextCursor": "string"
}
```

Can be missing: `nextCursor`.

| Field | Description |
| --- | --- |
| `nextCursor` | Pass back as ?cursor= to read the next page. |

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Get one workflow revision

`GET /api/v1/workflows/{id}/versions/{versionId}` (`get-workflow-version`)

Returns an immutable revision by ID, so an execution inspector can replay the exact graph that ran.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `versionId` | path | string, required | Workflow revision identifier. |

**Answers** `200`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "document": {
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {
          "nodeId": "string",
          "port": "string"
        },
        "target": {
          "nodeId": "string",
          "port": "string"
        }
      }
    ],
    "id": "string",
    "name": "string",
    "nodes": [
      {
        "credentials": {},
        "disabled": false,
        "id": "string",
        "name": "string",
        "parameters": {},
        "position": {
          "x": 0,
          "y": 0
        },
        "settings": {},
        "type": "string",
        "typeVersion": 1
      }
    ],
    "pinData": {},
    "schemaVersion": 0,
    "settings": {},
    "staging": {
      "allow": [
        "string"
      ],
      "collections": {},
      "credentials": {},
      "dataTables": {},
      "revision": 0,
      "versionId": "string",
      "workflows": {}
    },
    "tags": [
      "string"
    ]
  },
  "id": "string",
  "revision": 0,
  "schemaVersion": 0,
  "workflowId": "string"
}
```

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Publish one workflow revision

`POST /api/v1/workflows/{id}/versions/{versionId}/publish` (`publish-workflow-version`)

Compiles the named revision and pins it as the version production traffic runs, which is how a bad save is rolled back.

A trigger the revision has is registered with its service, as activating does; when one cannot be, the call answers 502 and the version that ran before keeps running. Its notices are those of an activation. Activating a workflow that is not active yet is refused with 409 and `active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}/publish" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `versionId` | path | string, required | Workflow revision identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends and on the revision a restore creates. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `reason` | string | Why this revision was published or restored, recorded in the audit trail. |

**Answers** `200` with the same body as [Activate latest workflow revision](#activate-latest-workflow-revision).

**Embed sessions** need `workflow:publish`, and reach only their own workflow. The version is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.

## Restore one workflow revision

`POST /api/v1/workflows/{id}/versions/{versionId}/restore` (`restore-workflow-version`)

Appends a new revision carrying an older snapshot's document. History is append-only: the restored-from revision is left unchanged.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}/restore" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `versionId` | path | string, required | Workflow revision identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends and on the revision a restore creates. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `reason` | string | Why this revision was published or restored, recorded in the audit trail. |

**Answers** `200` with the same body as [Create a workflow draft](#create-a-workflow-draft).

**Embed sessions** need `workflow:write`, and reach only their own workflow.

## List a workflow's publish history

`GET /api/v1/workflows/{id}/publish-events` (`list-workflow-publish-events`)

Returns every publish, unpublish and restore recorded for a workflow, newest first.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/publish-events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200`:

```json
[
  {
    "action": "published",
    "actor": "string",
    "actorId": "string",
    "actorKeyId": "string",
    "actorKind": "user",
    "actorLabel": "string",
    "actorMeta": [
      "string"
    ],
    "createdAt": "2026-01-02T15:04:05Z",
    "reason": "string",
    "versionId": "string",
    "workflowId": "string"
  }
]
```

Can be missing: `actor`, `actorId`, `actorKeyId`, `actorKind`, `actorLabel`, `actorMeta`, `reason`.

| Field | Description |
| --- | --- |
| `action` | staged and unstaged are changes to the workflow's staging side, which leave production as it is. One of `published`, `unpublished`, `restored`, `staged` or `unstaged`. |
| `actor` | Who acted, where the actor is known. |
| `actorId` | The host's identifier for the user an embed session acted for, as the host asserted it when minting the session. Not verified by KilasFlow. Absent for every other kind. |
| `actorKeyId` | Identifier of the API key that acted. Absent for a session. |
| `actorKind` | What kind of caller acted: user for a signed-in person, key for an API key, embed for an embed session, workflow for a run of a workflow that activated or deactivated this one through the KilasFlow node (actorLabel names the workflow and execution). Absent when the publish predates attribution or arrived unauthenticated. One of `user`, `key`, `embed` or `workflow`. |
| `actorLabel` | The actor's email address, API key name, or the display name a host gave its embed session's user, where one is known. |
| `actorMeta` | What the caller reported using to make the write, from the X-KilasFlow-Skills-Used header. |
| `versionId` | For a restore, the revision that was restored from. |

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Read a revision's import report

`GET /api/v1/workflows/{id}/diagnostics` (`workflow-diagnostics`)

Returns the report stored with a revision when an import created it: what the n8n translation could not carry faithfully, per node and per field. A revision that was not imported answers with no source and no issues.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/diagnostics" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `versionId` | query | string | Revision to read; defaults to the newest. |

**Answers** `200`:

```json
{
  "importedAt": "2026-01-02T15:04:05Z",
  "issues": [
    {
      "credentialTypes": [
        "string"
      ],
      "field": "string",
      "nodeId": "string",
      "nodeName": "string",
      "reason": "string",
      "replacement": "string",
      "replacementType": "string",
      "severity": "blocking",
      "type": "string",
      "typeVersion": 1
    }
  ],
  "revision": 0,
  "source": "string",
  "versionId": "string",
  "workflowId": "string"
}
```

Can be missing: `importedAt`, `source`.

**Embed sessions** need `workflow:read`, and reach only their own workflow.

## Get a workflow's staging side

`GET /api/v1/workflows/{id}/staging` (`get-workflow-staging`)

Returns what is on staging and where it answers, the revision in production, the one a rollback goes back to, and what staging needs a counterpart for before the latest revision can go on it.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/staging" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |

**Answers** `200`:

```json
{
  "active": false,
  "baseUrl": "https://flows.example",
  "endpoints": [
    {
      "authentication": "string",
      "method": "string",
      "nodeId": "string",
      "parameters": [
        "string"
      ],
      "pattern": "string",
      "summary": "string",
      "url": "https://flows.example",
      "version": "string",
      "workflowId": "string"
    }
  ],
  "latest": {
    "id": "string",
    "revision": 0
  },
  "needs": [
    {
      "credentialType": "string",
      "id": "string",
      "kind": "credential",
      "name": "string",
      "nodes": [
        {
          "id": "string",
          "name": "string"
        }
      ],
      "using": "string",
      "usingName": "string"
    }
  ],
  "notices": [
    {
      "message": "string",
      "nodeId": "string",
      "nodeType": "string"
    }
  ],
  "previous": {
    "id": "string",
    "revision": 0
  },
  "production": {
    "id": "string",
    "revision": 0
  },
  "stageable": false,
  "staged": {
    "id": "string",
    "revision": 0
  },
  "stagedAt": "2026-01-02T15:04:05Z",
  "workflowId": "string"
}
```

Can be missing: `baseUrl`, `previous`, `production`, `staged`, `stagedAt`.

| Field | Description |
| --- | --- |
| `active` | Whether staging answers requests. |
| `baseUrl` | Where staging answers. It is the workspace's own, unlike production's and hard to guess. |
| `endpoints` | The endpoints that answer on staging. |
| `latest` | The newest saved revision. |
| `needs` | What the latest revision uses and staging needs a counterpart for. Only what its API endpoints lead to counts: other triggers never run on staging. |
| `notices` | What to look at after staging a revision. Empty otherwise. |
| `previous` | The revision a rollback goes back to. Absent when there is none. |
| `production` | The revision production runs. Absent when the workflow is not active. |
| `stageable` | Whether the latest revision can go on staging: it needs an API Endpoint node that is switched on. |
| `staged` | The revision on staging, or the last one that was. Promoting publishes this one. |

## Put a revision on staging

`PUT /api/v1/workflows/{id}/staging` (`stage-workflow`)

Serves one revision of the workflow's API endpoints at the staging address, beside the published one.

Staging has its own history of runs, static data and idempotency records, and reaches a credential, data table, workflow or vector collection only through the counterpart chosen for it: 422 names each that has none. Saving the workflow does not change staging; call this again to update it. Production is not touched, and no other trigger runs on staging.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/workflows/{id}/staging" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded in the publish history. |

| Body field | Type | Description |
| --- | --- | --- |
| `allow` | array of string | What staging may use although there is only one, shared with production: workspace (the KilasFlow node), files (Read/Write Files), commands (Execute Command and the coding agent). It replaces the list chosen last. One of `workspace`, `files` or `commands`. |
| `collections` | object | The same for the collections of the built-in vector store, by name. |
| `credentials` | object | What staging uses for each credential: the id the workflow names, and the id of the credential to use in its place. The same id twice shares production's. What is left out stays as it was chosen last; an empty value takes the choice away. |
| `dataTables` | object | The same for data tables, by id. |
| `reason` | string | Why, recorded in the publish history. |
| `versionId` | string | The revision to put on staging. The latest one when omitted. |
| `workflows` | object | The same for the workflows it calls. The one that is called runs its published revision with its own credentials and data. |

**Answers** `200` with the same body as [Get a workflow's staging side](#get-a-workflows-staging-side).

## Take a workflow off staging

`DELETE /api/v1/workflows/{id}/staging` (`unstage-workflow`)

Its staging address answers 404 from the next request on. The choices are kept for the next time, and production is not touched.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/workflows/{id}/staging" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends. |

**Answers** `200` with the same body as [Get a workflow's staging side](#get-a-workflows-staging-side).

## Publish the revision on staging

`POST /api/v1/workflows/{id}/staging/promote` (`promote-workflow-staging`)

Publishes exactly the revision that is on staging, which runs in production with the credentials and data the workflow names.

A workflow that is not active is switched on by it, other triggers included. 409 when nothing is on staging, or when versionId is no longer the one there. Staging goes on as it is. Otherwise it is a publish like any other. Activating a workflow that is not active yet is refused with 409 and `active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/staging/promote" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded in the publish history. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `reason` | string | Why, recorded in the publish history. |
| `versionId` | string | The revision you expect to publish, as staged.id or previous.id gave it. When it is another one by now the call is refused with 409 and nothing changes. |

**Answers** `200` with the same body as [Activate latest workflow revision](#activate-latest-workflow-revision).

## Go back to the revision published before

`POST /api/v1/workflows/{id}/rollback` (`rollback-workflow`)

Publishes the revision production ran before the one it runs now. Going back again goes back one further. 409 when there is none, or when versionId is not it. The draft and staging are not touched.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/rollback" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded in the publish history. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `reason` | string | Why, recorded in the publish history. |
| `versionId` | string | The revision you expect to publish, as staged.id or previous.id gave it. When it is another one by now the call is refused with 409 and nothing changes. |

**Answers** `200` with the same body as [Activate latest workflow revision](#activate-latest-workflow-revision).
