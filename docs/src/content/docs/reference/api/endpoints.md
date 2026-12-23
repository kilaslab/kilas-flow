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

## Get each API endpoint's request stats (`get-endpoint-stats`)

`GET /api/v1/endpoints/stats`

Counts the requests each route answered in the window, how many got a 4xx or a 5xx, and its median and 95th percentile time to answer. Requests refused before a run (a missing key, a 400, a 429) count too. Requests are kept for seven days; a path no route matches is not counted. missing says how many requests of the window could not be logged and are in no figure.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `window` | query | no | string | How far back to count |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `EndpointStatsListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EndpointStatsListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `items` | yes | `array or null` | One row for each route called in the window, ordered by pattern then method |
| `missing` | yes | `integer` | Requests of the window that are in none of these figures: they were answered, but the database did not keep up and they could not be logged. 0 but for a flood or a database that stood still |
| `sampled` | yes | `boolean` | True when the window held more requests than are read for the latency figures, which then come from the newest ones; the counts are never sampled |
| `since` | yes | `string` | Start of the window |
| `window` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "items": [
    {
      "clientErrors": 0,
      "lastAt": "2026-01-02T15:04:05Z",
      "method": "string",
      "nodeId": "string",
      "p50Ms": 0,
      "p95Ms": 0,
      "pattern": "string",
      "requests": 0,
      "serverErrors": 0,
      "workflowId": "string"
    }
  ],
  "missing": 0,
  "sampled": false,
  "since": "2026-01-02T15:04:05Z",
  "window": "1h"
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/endpoints/stats" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot list the workspace's endpoints.”

## List requests API endpoints answered (`list-endpoint-requests`)

`GET /api/v1/endpoints/requests`

Lists requests most recently answered first: when, which route, the status, the time to answer, the key prefix and the run it started. No body, header, query or path value is kept. Requests are kept for seven days. gaps says where requests could not be logged, and how many.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `method` | query | no | string | Only this request method |
| `pattern` | query | no | string | Only this route, as its pattern: /v1/users/:id |
| `outcome` | query | no | string | Only requests answered below 400, with a 4xx, or with a 5xx |
| `before` | query | no | string | Opaque cursor: the next of the page before, for the requests older than that page |
| `limit` | query | no | integer | Requests to return |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `EndpointRequestListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EndpointRequestListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `gaps` | yes | `array or null` | Where requests are missing between the ones on this page, newest first: they were answered, but the database did not keep up and they could not be logged. Whichever filter is set, a gap counts the requests of every route |
| `items` | yes | `array or null` | — |
| `next` | yes | `string or null` | Pass as before for the next, older page; null on the last page |

Response (skeleton — every field, placeholder values):

```json
{
  "gaps": [
    {
      "from": "2026-01-02T15:04:05Z",
      "requests": 0,
      "to": "2026-01-02T15:04:05Z"
    }
  ],
  "items": [
    {
      "at": "2026-01-02T15:04:05Z",
      "durationMs": 0,
      "executionId": "string",
      "id": 0,
      "keyPrefix": "string",
      "method": "string",
      "nodeId": "string",
      "pattern": "string",
      "status": 0,
      "workflowId": "string",
      "workflowVersionId": "string"
    }
  ],
  "next": "string"
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/endpoints/requests" \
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
