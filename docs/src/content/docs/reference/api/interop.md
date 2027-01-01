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
      "nodeName": "string",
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

## Import every workflow of an n8n export

`POST /api/v1/workflows/import-all` (`import-workflows`)

Imports all workflows of one or more n8n export files in one go, as drafts.

Calls between them, and the error workflows they name, are connected to the imported workflows. A workflow that can't be imported is listed with its reason and the others are imported all the same, so the answer is 200 either way. Nothing is activated, and credentials are listed by name, for an export holds no secrets. With preview the answer is the same report and nothing is saved. The body may be 16 MiB and hold 1,000 workflows.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/workflows/import-all" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"files":[{"content":null,"name":"string"}]}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the revisions it creates. |

| Body field | Type | Description |
| --- | --- | --- |
| `connectByName` | boolean | Also attach the credentials and use the data tables of this workspace that have the same name as in n8n. A credential needs a type that fits too, and there must be only one. |
| `credentials` | array of object | Which credential of this workspace takes the place of an n8n credential. |
| `credentials[].credentialId` | string, required | The credential of this workspace to attach instead. |
| `credentials[].name` | string, required | The credential's name in n8n, as the report gives it. |
| `credentials[].type` | string, required | The credential's type in n8n, as the report gives it. |
| `files` | array of object, required | What n8n exported. |
| `files[].content` | any, required | The file as n8n wrote it: one workflow, a list of workflows, the answer of n8n's API or a template. Its text in a string works too. |
| `files[].name` | string | The file's name, for the report. |
| `includeArchived` | boolean | Import the workflows that are archived in n8n too. |
| `preview` | boolean | Answer with the report only, and save nothing. |
| `workflowIds` | object | Maps an n8n workflow ID to a KilasFlow workflow that is here already. Calls to it are connected to that workflow, and if the files hold it, it is skipped. The workflowIds of an earlier answer fit here, to go on where it ended. |

**Answers** `200`:

```json
{
  "blocked": 0,
  "credentials": [
    {
      "attached": 0,
      "localTypes": [
        "string"
      ],
      "name": "string",
      "nodes": 0,
      "sameName": [
        {
          "id": "string",
          "type": "string"
        }
      ],
      "type": "string",
      "workflows": [
        "string"
      ]
    }
  ],
  "dataTables": [
    {
      "connected": 0,
      "name": "string",
      "nodes": 0,
      "workflows": [
        "string"
      ]
    }
  ],
  "failed": 0,
  "found": 0,
  "imported": 0,
  "missingWorkflows": [
    {
      "calledBy": [
        "string"
      ],
      "n8nWorkflowId": "string",
      "name": "string"
    }
  ],
  "preview": false,
  "skipped": 0,
  "unsupportedNodes": [
    {
      "nodes": 0,
      "replacement": "string",
      "replacementType": "string",
      "type": "string",
      "workflows": [
        "string"
      ]
    }
  ],
  "workflowIds": {},
  "workflows": [
    {
      "activeInN8n": false,
      "archived": false,
      "blocking": 0,
      "dropped": 0,
      "file": "string",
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
      "lossy": 0,
      "n8nWorkflowId": "string",
      "name": "string",
      "nameTaken": false,
      "reason": "string",
      "status": "imported",
      "webhooks": [
        {
          "method": "string",
          "nodeId": "string",
          "nodeName": "string",
          "path": "string",
          "url": "https://flows.example"
        }
      ],
      "workflowId": "string"
    }
  ]
}
```

| Field | Description |
| --- | --- |
| `blocked` | How many of those can't run before something is settled. |
| `credentials` | The n8n credentials that the workflows use. Their secrets are not in an export. |
| `dataTables` | The n8n data tables that the workflows use. An export doesn't hold them. |
| `found` | The workflows that the files hold. |
| `imported` | How many were saved as drafts, or would be. |
| `missingWorkflows` | The workflows that are called but were not imported. |
| `preview` | Whether nothing was saved. |
| `unsupportedNodes` | The n8n node types that have no node here, each with how many nodes wait for a replacement. |
| `workflowIds` | Each n8n workflow ID with the KilasFlow workflow it became or stood for. |
| `workflows` | Every workflow, in the order they need attention: first those that failed, then those with the most blocking issues. |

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
      "errorWorkflow": false,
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
