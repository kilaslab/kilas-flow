---
title: Workflows
description: "Create, read, update, run, activate, and version workflows. Generated from the live OpenAPI document."
sidebar:
  order: 1
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Create, read, update, run, activate, and version workflows.

## Create a workflow draft (`create-workflow`)

`POST /api/v1/workflows`

Creates revision 1 of a canonical workflow document. Body.metadata optionally sets the workflow's host metadata in the same request; an embed session and an agent token may not set it.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates |

Request body: `application/json` — `WorkflowCreateInput` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `baseVersionId` | no | `string` | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `connections` | yes | `array or null` | — |
| `metadata` | no | `object` | Host metadata the new workflow starts with. Absent or empty means none. Set it in the same request rather than afterwards so the workflow never exists unlabelled. Same rules as PUT /workflows/{id}/metadata. |
| `name` | yes | `string` | — |
| `nodes` | yes | `array or null` | — |
| `pinData` | no | `object` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them |
| `schemaVersion` | yes | `integer` | — |
| `settings` | yes | `object` | — |
| `tags` | no | `array or null` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag= |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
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
  "schemaVersion": 0,
  "settings": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/workflows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"connections":[{"id":"string","kind":"string","source":{"nodeId":"string","port":"string"},"target":{"nodeId":"string","port":"string"}}],"name":"string","nodes":[{"credentials":{},"disabled":false,"id":"string","name":"string","parameters":{},"position":{"x":0,"y":0},"settings":{},"type":"string","typeVersion":1}],"schemaVersion":0,"settings":{}}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const workflow = await client.createWorkflow(document);
```

```go title="Go"
payload, _ := json.Marshal(document)
resp, err := http.Post(baseURL+"/api/v1/workflows", "application/json", bytes.NewReader(payload))
```

:::

Embed: Deny — `403` “This embed session cannot list workflows.” Creating a workflow is outside a workflow session’s single-workflow authority. A [workspace session](/guides/embed-sessions/#workspace-sessions) may call it with `workflow:write`: the workflow is created in the session’s folder; a body carrying `metadata` is refused with `403`, and the document is held to the session’s confinement.

## Validate a workflow document (`validate-workflow-document`)

`POST /api/v1/workflows/validate`

Compiles the supplied document with the same compiler activation uses and answers the diagnostics, saving nothing. The catalogue is narrowed to the caller's tenant, so a document that references a node this workspace may not use says so here rather than at activation.

Request body: `application/json` — `WorkflowDocumentInput` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `baseVersionId` | no | `string` | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `connections` | yes | `array or null` | — |
| `name` | yes | `string` | — |
| `nodes` | yes | `array or null` | — |
| `pinData` | no | `object` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them |
| `schemaVersion` | yes | `integer` | — |
| `settings` | yes | `object` | — |
| `tags` | no | `array or null` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag= |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ValidateWorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ValidateWorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `diagnostics` | yes | `array or null` | What the compiler refused, and every expression that does not parse or names a node the workflow does not have, stated as the import report states it: severity blocking, the node where one is named, the field as a JSON pointer, and the reason naming the node and the parameter by its label |
| `valid` | yes | `boolean` | True when the document compiles and would run |
| `warnings` | no | `array or null` | What this server could not check, such as a Go Code node it has no toolchain to compile. A warning never makes the document invalid |

Request (minimal — required fields only):

```json
{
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
  "schemaVersion": 0,
  "settings": {}
}
```

Response (skeleton — every field, placeholder values):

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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/validate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"connections":[{"id":"string","kind":"string","source":{"nodeId":"string","port":"string"},"target":{"nodeId":"string","port":"string"}}],"name":"string","nodes":[{"credentials":{},"disabled":false,"id":"string","name":"string","parameters":{},"position":{"x":0,"y":0},"settings":{},"type":"string","typeVersion":1}],"schemaVersion":0,"settings":{}}'
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). A dry run that compiles the supplied document and saves nothing.

## List workflows (`list-workflows`)

`GET /api/v1/workflows`

Returns one page of workflow summaries, newest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page. ?tag= and ?metadata= narrow the list; every filter given must match.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | no | integer | Maximum workflows to return (default 100) |
| `cursor` | query | no | string | Opaque cursor from the previous page's X-Next-Cursor header |
| `tag` | query | no | string | Keep only workflows whose latest revision carries this tag; case is ignored |
| `metadata` | query | no | array or null | Keep only workflows whose host metadata matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/workflows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const workflows = await client.listWorkflows();
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/workflows?limit=100")
```

:::

Embed: Deny — `403` “This embed session cannot list workflows.” A [workspace session](/guides/embed-sessions/#workspace-sessions) may call it with `workflow:read`: the list is narrowed to the session’s folder, a `metadata` filter is refused with `403`, and no row carries metadata.

## Get a workflow (`get-workflow`)

`GET /api/v1/workflows/{id}`

Returns the current canonical document and lifecycle metadata.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const workflow = await client.getWorkflow(workflowId);
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/workflows/" + url.PathEscape(workflowId))
```

:::

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id. A [workspace session](/guides/embed-sessions/#workspace-sessions) may call it with `workflow:read`: a workflow outside the session’s folder answers `404`, the same as an unknown id.

## List a workflow's webhook URLs (`list-workflow-webhooks`)

`GET /api/v1/workflows/{id}/webhooks`

Returns every webhook trigger's public address. The opaque route is minted on first read and reused forever, so the URL is known before activation and unchanged by it.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/webhooks" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.

## Describe a workflow's input and output contract (`get-workflow-contract`)

`GET /api/v1/workflows/{id}/contract`

Returns the JSON Schema of the input the workflow's "When Executed by Another Workflow" trigger declares (its expected fields) and of the output the workflow declares in `settings.outputSchema`, for the revision a call would run: the active one, or the latest draft when the workflow is not active. A side the workflow does not declare is `{"type": "object"}` with `declared: false`. Declared fields are a check, never a filter, so the input schema allows additional properties.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowContract` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowContract` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `entry` | yes | `WorkflowContractEntry` | — |
| `entry.nodeId` | yes | `string` | — |
| `entry.nodeName` | yes | `string` | — |
| `entry.nodeType` | yes | `string` | — |
| `input` | yes | `WorkflowContractSchema` | — |
| `input.declared` | yes | `boolean` | — |
| `input.schema` | yes | `object` | — |
| `name` | yes | `string` | — |
| `output` | yes | `WorkflowContractSchema` | — |
| `output.declared` | yes | `boolean` | — |
| `output.schema` | yes | `object` | — |
| `source` | yes | `string` | — |
| `versionId` | yes | `string` | — |
| `workflowId` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/contract" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.

## Save a workflow draft (`update-workflow`)

`PUT /api/v1/workflows/{id}`

Appends an immutable revision, including incomplete drafts.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `If-Match` | header | no | string | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates |

Request body: `application/json` — `WorkflowDocumentInput` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `baseVersionId` | no | `string` | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `connections` | yes | `array or null` | — |
| `name` | yes | `string` | — |
| `nodes` | yes | `array or null` | — |
| `pinData` | no | `object` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them |
| `schemaVersion` | yes | `integer` | — |
| `settings` | yes | `object` | — |
| `tags` | no | `array or null` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag= |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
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
  "schemaVersion": 0,
  "settings": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

:::code

```sh title="curl"
curl -X PUT "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"connections":[{"id":"string","kind":"string","source":{"nodeId":"string","port":"string"},"target":{"nodeId":"string","port":"string"}}],"name":"string","nodes":[{"credentials":{},"disabled":false,"id":"string","name":"string","parameters":{},"position":{"x":0,"y":0},"settings":{},"type":"string","typeVersion":1}],"schemaVersion":0,"settings":{}}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const workflow = await client.updateWorkflow(workflowId, document);
```

```go title="Go"
payload, _ := json.Marshal(document)
req, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/workflows/"+url.PathEscape(workflowId), bytes.NewReader(payload))
req.Header.Set("Content-Type", "application/json")
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Allow with `workflow:write`, on the session’s own workflow only — the gate refuses any other workflow id.

## Set a workflow's host metadata (`set-workflow-metadata`)

`PUT /api/v1/workflows/{id}/metadata`

Replaces the workflow's host metadata — the host's own key/value labels, such as an external reference, a folder or a flag — with the map in the body, and answers the workflow. Keys the body leaves out are removed; an empty object clears it. No revision is appended and updatedAt is unchanged: metadata is the host's, not part of the workflow document. Only the tenant's own key or the dashboard may set it; an embed session and an agent token are refused with 403. The host's own key/value labels for this workflow, such as an external reference, a folder or a flag. At most 32 keys; each key 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -; each value at most 512 bytes; at most 8 KiB as JSON. Not part of the workflow document or its revisions. Set only with the tenant's own key or the dashboard: an embed session or an agent token is refused with 403. Filter the list by it with ?metadata=key=value.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Request body: `application/json` — `SetWorkflowMetadataInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `metadata` | yes | `object` | The workflow's whole host metadata after this request: keys absent here are removed, and an empty object clears it. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "metadata": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

:::code

```sh title="curl"
curl -X PUT "$KILASFLOW_HOST/api/v1/workflows/{id}/metadata" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"metadata":{}}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const workflow = await client.setWorkflowMetadata(workflowId, { externalRef: 'rule-7', folder: 'sales' });
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"metadata": map[string]string{"externalRef": "rule-7", "folder": "sales"}})
req, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/workflows/"+url.PathEscape(workflowId)+"/metadata", bytes.NewReader(payload))
req.Header.Set("Content-Type", "application/json")
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Deny — `403` “This embed session cannot set host metadata.” Host metadata belongs to the host, which may route its own traffic by it, so no scope lets a session set it, and a session does not see it on the workflows it reads. The host sets it with its own key.

## Delete a workflow (`delete-workflow`)

`DELETE /api/v1/workflows/{id}`

Soft-deletes a workflow while retaining audit evidence.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/workflows/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot delete a workflow.” A session cannot delete the workflow it edits.

## Queue a manual workflow run (`run-workflow`)

`POST /api/v1/workflows/{id}/run`

Validates and queues a saved revision without requiring activation. Body.workflowVersionId pins the revision to run; omit it to run the latest. Body.triggerNodeId selects the trigger to start from; omit it to run every trigger, and a node that cannot start a run is refused with 422. Body.destinationNodeId runs only up to one node, reusing what still holds from the workflow's last manual run. Pinned data replays in a manual run only. Send Idempotency-Key to make a retry safe: 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `Idempotency-Key` | header | no | string | 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency. |

Request body: `application/json` — `RunWorkflowInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `destinationMode` | no | `string` | With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it. |
| `destinationNodeId` | no | `string` | Run only up to this node: the node and the nodes it needs. A node above it whose output from the workflow's last finished manual run still holds (nothing at or above that node changed since, and the run input is the same) is not executed again; its earlier output is fed and its node run reads reused. A pinned node feeds its pinned items. Omit to run the whole graph. |
| `input` | no |  | Optional manual-run input JSON |
| `test` | no | `boolean` | Mark the run as a test run. Every request a node pack makes for it carries X-KilasFlow-Execution-Test: true, expressions read $execution.test as true, and its retries and sub-workflow runs stay test runs, so a host API can answer without real side effects. |
| `triggerNodeId` | no | `string` | Trigger node this manual run starts from. Omit to run every trigger. |
| `workflowVersionId` | no | `string` | Revision to run. Omit to run the workflow's latest revision. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `202` | Accepted | `application/json` — `ExecutionRequestResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionRequestResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `destinationMode` | no | `string` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True when the run was queued as a test run. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | — |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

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

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/run" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const { id: executionId } = await client.runWorkflow(workflowId, input);
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"input": input})
req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/workflows/"+url.PathEscape(workflowId)+"/run", bytes.NewReader(payload))
resp, err := http.DefaultClient.Do(req) // 202: follow the execution on the event stream
```

:::

Embed: Allow with `workflow:run`, on the session’s own workflow only — the gate refuses any other workflow id. The document that would run is checked against the session’s confinement first; see [Embed sessions](/guides/embed-sessions/#confinement).

## Queue a manual run of an unsaved draft (`run-workflow-draft`)

`POST /api/v1/workflows/{id}/run-draft`

Validates and queues the workflow document in the request body as a manual run of this workflow, without saving it: no revision is created, and the document is kept only with the execution it was queued for. The document is held to everything a save and a run are held to, so the caller needs both the write and the run scope. The execution reads draft: true, and its workflowVersionId names the revision that was the latest when it was queued. It takes no Idempotency-Key: it is the editor's test run, not an integration's.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Request body: `application/json` — `RunWorkflowDraftInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `destinationMode` | no | `string` | With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it. |
| `destinationNodeId` | no | `string` | Run only up to this node, as in the run of a saved revision. |
| `document` | yes | `WorkflowDocumentInput` | The workflow document to run. It is validated and checked exactly as a save of it would be, and it is not saved: no revision is created. baseVersionId is ignored. |
| `document.baseVersionId` | no | `string` | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `document.connections` | yes | `array or null` | — |
| `document.name` | yes | `string` | — |
| `document.nodes` | yes | `array or null` | — |
| `document.pinData` | no | `object` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them |
| `document.schemaVersion` | yes | `integer` | — |
| `document.settings` | yes | `object` | — |
| `document.tags` | no | `array or null` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag= |
| `input` | no |  | Optional manual-run input JSON |
| `test` | no | `boolean` | Mark the run as a test run, as in the run of a saved revision. |
| `triggerNodeId` | no | `string` | Trigger node this manual run starts from. Omit to run every trigger. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `202` | Accepted | `application/json` — `ExecutionRequestResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionRequestResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `destinationMode` | no | `string` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True when the run was queued as a test run. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | — |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "document": {
    "baseVersionId": "string",
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {},
        "target": {}
      }
    ],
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
    "tags": [
      "string"
    ]
  }
}
```

Response (skeleton — every field, placeholder values):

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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/run-draft" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"document":{"baseVersionId":"string","connections":[{"id":"string","kind":"string","source":{},"target":{}}],"name":"string","nodes":[{"credentials":{},"disabled":false,"id":"string","name":"string","parameters":{},"position":{},"settings":{},"type":"string","typeVersion":1}],"pinData":{},"schemaVersion":0,"settings":{},"tags":["string"]}}'
```

Embed: Deny — `403` “This embed session cannot run workflows.” or `403` “This embed session is read-only.” No single scope opens this operation: a session minted with both `workflow:run` and `workflow:write` is allowed, on its own workflow only. A draft run does what a save followed by a run does without leaving a revision, so it needs what both need, and the draft is checked against the session’s confinement first; see [Embed sessions](/guides/embed-sessions/#confinement).

## Duplicate a workflow (`duplicate-workflow`)

`POST /api/v1/workflows/{id}/duplicate`

Copies a workflow's latest revision, and its host metadata, into a new workflow of the same tenant, named after the source with (copy) after it unless the request names one.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates |

Request body: `application/json` — `DuplicateWorkflowInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `name` | no | `string` | Name for the copy; defaults to the source name followed by (copy) |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/duplicate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

Embed: Deny — `403` “This embed session cannot duplicate workflows.” Creating a workflow is outside a workflow session’s single-workflow authority. A [workspace session](/guides/embed-sessions/#workspace-sessions) may call it with `workflow:write`: only a workflow in the session’s folder may be copied (any other answers `404`), and the copy carries the folder and no other metadata.

## Activate latest workflow revision (`activate-workflow`)

`POST /api/v1/workflows/{id}/activate`

Compiles the latest revision before pinning it as active. Activating a workflow that is not active yet is refused with 409 and `active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ActivationResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ActivationResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `notices` | yes | `array or null` | — |
| `updatedAt` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/activate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
await client.activateWorkflow(workflowId);
```

```go title="Go"
resp, err := http.Post(baseURL+"/api/v1/workflows/"+url.PathEscape(workflowId)+"/activate", "application/json", nil)
```

:::

Embed: Allow with `workflow:activate`, on the session’s own workflow only — the gate refuses any other workflow id. Activation registers deployment-wide triggers, so no other scope grants it: a host opts in by minting `workflow:activate`. The request reaches the same handler the dashboard uses, compiler and catalogue checks included.

## Deactivate workflow (`deactivate-workflow`)

`POST /api/v1/workflows/{id}/deactivate`

Idempotently disables trigger execution while retaining published history.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/deactivate" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:activate`, on the session’s own workflow only — the gate refuses any other workflow id. Activation registers deployment-wide triggers, so no other scope grants it: a host opts in by minting `workflow:activate`. The request reaches the same handler the dashboard uses, compiler and catalogue checks included.

## List workflow revisions (`list-workflow-versions`)

`GET /api/v1/workflows/{id}/versions`

Returns one page of a workflow's version history, newest first. Summaries carry no document.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `limit` | query | no | integer | Maximum revisions to return (default 25) |
| `cursor` | query | no | string | Opaque cursor from a previous listing's nextCursor |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowVersionListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowVersionListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `items` | yes | `array or null` | — |
| `nextCursor` | no | `string` | Pass back as ?cursor= to read the next page |

Response (skeleton — every field, placeholder values):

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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/versions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.

## Get one workflow revision (`get-workflow-version`)

`GET /api/v1/workflows/{id}/versions/{versionId}`

Returns an immutable revision by ID, so an execution inspector can replay the exact graph that ran.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `versionId` | path | yes | string | Workflow revision identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowVersionResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowVersionResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `document` | yes | `Document` | — |
| `document.connections` | yes | `array or null` | — |
| `document.id` | yes | `string` | — |
| `document.name` | yes | `string` | — |
| `document.nodes` | yes | `array or null` | — |
| `document.pinData` | no | `object` | — |
| `document.schemaVersion` | yes | `integer` | — |
| `document.settings` | yes | `object` | — |
| `document.tags` | no | `array or null` | — |
| `id` | yes | `string` | — |
| `revision` | yes | `integer` | — |
| `schemaVersion` | yes | `integer` | — |
| `workflowId` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.

## Publish one workflow revision (`publish-workflow-version`)

`POST /api/v1/workflows/{id}/versions/{versionId}/publish`

Compiles the named revision and pins it as the version production traffic runs, which is how a bad save is rolled back. A trigger the revision has is registered with its service, as activating does; when one cannot be, the call answers 502 and the version that ran before keeps running. Activating a workflow that is not active yet is refused with 409 and `active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `versionId` | path | yes | string | Workflow revision identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends and on the revision a restore creates |

Request body: `application/json` — `PublishVersionInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `reason` | no | `string` | Why this revision was published or restored, recorded in the audit trail |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}/publish" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

Embed: Allow with `workflow:publish`, on the session’s own workflow only — the gate refuses any other workflow id. Publishing pins the revision production traffic runs, so `workflow:write` alone is refused and a host opts in by minting `workflow:publish`. The revision is re-checked against the session’s confinement first.

## Restore one workflow revision (`restore-workflow-version`)

`POST /api/v1/workflows/{id}/versions/{versionId}/restore`

Appends a new revision carrying an older snapshot's document. History is append-only: the restored-from revision is left unchanged.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `versionId` | path | yes | string | Workflow revision identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends and on the revision a restore creates |

Request body: `application/json` — `PublishVersionInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `reason` | no | `string` | Why this revision was published or restored, recorded in the audit trail |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `activeVersion` | no | `WorkflowVersionResource` | — |
| `activeVersion.createdAt` | yes | `string` | — |
| `activeVersion.document` | yes | `Document` | — |
| `activeVersion.document.connections` | yes | `array or null` | — |
| `activeVersion.document.id` | yes | `string` | — |
| `activeVersion.document.name` | yes | `string` | — |
| `activeVersion.document.nodes` | yes | `array or null` | — |
| `activeVersion.document.pinData` | no | `object` | — |
| `activeVersion.document.schemaVersion` | yes | `integer` | — |
| `activeVersion.document.settings` | yes | `object` | — |
| `activeVersion.document.tags` | no | `array or null` | — |
| `activeVersion.id` | yes | `string` | — |
| `activeVersion.revision` | yes | `integer` | — |
| `activeVersion.schemaVersion` | yes | `integer` | — |
| `activeVersion.workflowId` | yes | `string` | — |
| `createdAt` | yes | `string` | — |
| `id` | yes | `string` | — |
| `latestVersion` | yes | `WorkflowVersionResource` | — |
| `latestVersion.createdAt` | yes | `string` | — |
| `latestVersion.document` | yes | `Document` | — |
| `latestVersion.document.connections` | yes | `array or null` | — |
| `latestVersion.document.id` | yes | `string` | — |
| `latestVersion.document.name` | yes | `string` | — |
| `latestVersion.document.nodes` | yes | `array or null` | — |
| `latestVersion.document.pinData` | no | `object` | — |
| `latestVersion.document.schemaVersion` | yes | `integer` | — |
| `latestVersion.document.settings` | yes | `object` | — |
| `latestVersion.document.tags` | no | `array or null` | — |
| `latestVersion.id` | yes | `string` | — |
| `latestVersion.revision` | yes | `integer` | — |
| `latestVersion.schemaVersion` | yes | `integer` | — |
| `latestVersion.workflowId` | yes | `string` | — |
| `metadata` | no | `object` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |
| `name` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "activeVersion": {
    "createdAt": "2026-01-02T15:04:05Z",
    "document": {
      "connections": [
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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
        {}
      ],
      "id": "string",
      "name": "string",
      "nodes": [
        {}
      ],
      "pinData": {},
      "schemaVersion": 0,
      "settings": {},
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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/{id}/versions/{versionId}/restore" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

Embed: Allow with `workflow:write`, on the session’s own workflow only — the gate refuses any other workflow id.

## List a workflow's publish history (`list-workflow-publish-events`)

`GET /api/v1/workflows/{id}/publish-events`

Returns every publish, unpublish and restore recorded for a workflow, newest first.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/publish-events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.

## Read a revision's import report (`workflow-diagnostics`)

`GET /api/v1/workflows/{id}/diagnostics`

Returns the report stored with a revision when an import created it: what the n8n translation could not carry faithfully, per node and per field. A revision that was not imported answers with no source and no issues.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Workflow identifier |
| `versionId` | query | no | string | Revision to read; defaults to the newest |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `WorkflowDiagnosticsResource` |
| `default` | Error | `application/problem+json` |

Fields of the `WorkflowDiagnosticsResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `importedAt` | no | `string` | — |
| `issues` | yes | `array or null` | — |
| `revision` | yes | `integer` | — |
| `source` | no | `string` | — |
| `versionId` | yes | `string` | — |
| `workflowId` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/workflows/{id}/diagnostics" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id.
