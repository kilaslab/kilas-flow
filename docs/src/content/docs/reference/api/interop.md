---
title: Interop
description: "Import workflows from n8n, and export them."
sidebar:
  order: 16
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Import an n8n workflow

`POST /api/v1/workflows/import` (`import-workflow`)

Translates n8n workflow JSON into a KilasFlow draft. Unsupported nodes are imported as visible placeholders that block activation rather than being dropped or silently remapped.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/import" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"workflow":null}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates. |

| Body field | Type | Description |
| --- | --- | --- |
| `format` | string | Only "n8n" is supported. |
| `name` | string | Overrides the imported workflow's name. |
| `workflow` | any, required | An n8n workflow JSON document. |
| `workflowIds` | object | Maps an n8n workflow ID to the KilasFlow workflow ID that replaces it. An Execute Workflow node or workflow tool calling a mapped ID imports calling the KilasFlow workflow, which must exist in this tenant. |

**Answers** `201`:

```json
{
  "unsupported": [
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
  "webhooks": [
    {
      "method": "string",
      "nodeId": "string",
      "path": "string",
      "url": "https://flows.example"
    }
  ],
  "workflow": {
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
        "staging": {},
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
        "staging": {},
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
}
```

| Field | Description |
| --- | --- |
| `workflow.metadata` | The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session. |

## Convert pasted n8n nodes

`POST /api/v1/workflows/convert` (`convert-workflow-fragment`)

Translates n8n JSON — nodes copied from an n8n canvas, or a whole export — into canonical nodes and connections with the same translator import uses, and answers them with the import report, saving nothing. It is what the editor calls when n8n nodes are pasted onto the canvas.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/convert" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"workflow":null}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `format` | string | Only "n8n" is supported. |
| `workflow` | any, required | n8n JSON copied from an n8n canvas, or an n8n workflow export. |
| `workflowIds` | object | Maps an n8n workflow ID to the KilasFlow workflow ID that replaces it. An Execute Workflow node or workflow tool calling a mapped ID imports calling the KilasFlow workflow, which must exist in this tenant. |

**Answers** `200`:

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
  "unsupported": [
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
  "workflowReferences": [
    {
      "n8nWorkflowId": "string",
      "nodes": [
        {
          "id": "string",
          "name": "string"
        }
      ],
      "workflowId": "string"
    }
  ]
}
```

| Field | Description |
| --- | --- |
| `workflowReferences` | The n8n workflow IDs that Execute Workflow nodes and workflow tools call, each once, with the KilasFlow workflow the request's workflowIds map sends it to. |

**Embed sessions** need `workflow:read`.

## Export a workflow as n8n JSON

`GET /api/v1/workflows/{id}/export` (`export-workflow`)

Converts the latest revision into n8n-compatible JSON and reports what could not be carried.

```sh
curl "$KILASFLOW_HOST/api/v1/workflows/{id}/export" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Workflow identifier. |
| `format` | query | string | Only "n8n" is supported. |

**Answers** `200`:

```json
{
  "format": "string",
  "lossy": [
    {
      "field": "string",
      "nodeName": "string",
      "reason": "string",
      "severity": "blocking"
    }
  ],
  "supportedMappings": [
    "string"
  ],
  "workflow": null
}
```

**Embed sessions** need `workflow:read`, and reach only their own workflow.
