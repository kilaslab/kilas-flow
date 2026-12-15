---
title: Endpoints
description: "The API Endpoints a tenant has published, the public URLs they answer at, and the keys their callers present. Generated from the live OpenAPI document."
sidebar:
  order: 8
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

The API Endpoints a tenant has published, the public URLs they answer at, and the keys their callers present.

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

## Get the workspace's API as an OpenAPI document (`get-endpoints-openapi`)

`GET /api/v1/endpoints/openapi.json`

Returns an OpenAPI 3.1 document describing every endpoint an active workflow answers: paths, path and query parameters, the request schemas each endpoint enforces, how callers authenticate, and the answers given before a run (400, 401, 403, 429). Each operation carries x-kilasflow-workflow naming the workflow and node that serve it. A workspace whose operator turned on the endpoints.publicDocs setting also publishes the document, without that extension, at /endpoints/<handle>/openapi.json and a reference page at /endpoints/<handle>/docs.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `object` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/endpoints/openapi.json" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot list the workspace's endpoints.”

## List endpoint keys (`list-endpoint-keys`)

`GET /api/v1/endpoint-keys`

Returns the keys this workspace's API endpoints accept, newest first, without their secrets. The list is not paged: a workspace holds at most 100 keys.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage endpoint keys.”

## Create an endpoint key (`create-endpoint-key`)

`POST /api/v1/endpoint-keys`

Mints a key for the callers of this workspace's API endpoints. The answer carries the whole key once; only a hash is kept. Callers send it as X-API-Key or Authorization: Bearer to an endpoint whose authentication is API key. An endpoint key cannot call this management API.

Request body: `application/json` — `EndpointKeyBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `endpoints` | no | `array or null` | Endpoints the key may call, as METHOD /v1/path (parameter names do not matter). Omit for every endpoint. |
| `name` | yes | `string` | A label telling keys apart, at most 64 characters. |
| `rateLimitPerMinute` | no | `integer` | Requests a minute across every endpoint the key calls; 0 or omitted is no limit of its own. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `CreatedEndpointKeyResource` |
| `default` | Error | `application/problem+json` |

Fields of the `CreatedEndpointKeyResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `endpoints` | yes | `array or null` | Endpoints the key may call, as METHOD /v1/path. Empty means every endpoint that uses API key authentication. |
| `id` | yes | `string` | — |
| `name` | yes | `string` | A label telling keys apart, such as the client it was given to. A workflow reads it as $json.apiKey.name. |
| `prefix` | yes | `string` | The public part of the key, shown so two keys can be told apart. Not a secret. |
| `rateLimitPerMinute` | yes | `integer` | Requests a minute this key may make across every endpoint it calls; 0 is no limit of its own. |
| `token` | yes | `string` | The whole key, kfk1_…. Shown only in this answer; only a hash is stored, so a lost key is replaced, not recovered. |

Request (minimal — required fields only):

```json
{
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "endpoints": [
    "string"
  ],
  "id": "string",
  "name": "string",
  "prefix": "string",
  "rateLimitPerMinute": 0,
  "token": "string"
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage endpoint keys.”

## Delete an endpoint key (`delete-endpoint-key`)

`DELETE /api/v1/endpoint-keys/{id}`

Revokes a key: a caller holding it is refused with 401 from the next request on.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Endpoint key identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/endpoint-keys/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage endpoint keys.”
