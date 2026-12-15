---
title: Endpoints
description: "The API Endpoints a tenant has published and the public URLs they answer at. Generated from the live OpenAPI document."
sidebar:
  order: 8
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

The API Endpoints a tenant has published and the public URLs they answer at.

## List the workspace's API endpoints (`list-endpoints`)

`GET /api/v1/endpoints`

Returns where this workspace's API is served and every endpoint an active workflow answers there. An endpoint is a workflow whose trigger is an API Endpoint node; it answers at the base URL followed by its pattern, with each :name segment filled in by the caller.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `EndpointListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EndpointListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `baseUrl` | yes | `string` | Where this workspace's endpoints are served, relative to this instance: /endpoints/<handle> |
| `items` | yes | `array or null` | Every endpoint an active workflow serves, ordered by pattern then method |

Response (skeleton — every field, placeholder values):

```json
{
  "baseUrl": "https://flows.example",
  "items": [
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
  ]
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/endpoints" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot list the workspace's endpoints.”
