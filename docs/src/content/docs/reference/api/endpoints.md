---
title: Endpoints
description: "The API endpoints of a tenant, their public addresses and the keys of their callers."
sidebar:
  order: 8
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List the workspace's API endpoints

`GET /api/v1/endpoints` (`list-endpoints`)

Returns where this workspace's API is served and every endpoint an active workflow answers there. An endpoint is a workflow whose trigger is an API Endpoint node; it answers at the base URL followed by its pattern, with each :name segment filled in by the caller.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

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

| Field | Description |
| --- | --- |
| `baseUrl` | Where this workspace's endpoints are served: the API host (endpoints.public_url) when it serves this workspace, else /endpoints/\<handle> relative to this instance. |
| `items` | Every endpoint an active workflow serves, ordered by pattern then method. |

## Get the workspace's API as an OpenAPI document

`GET /api/v1/endpoints/openapi.json` (`get-endpoints-openapi`)

Returns an OpenAPI 3.1 document describing every endpoint an active workflow answers: paths, path and query parameters, the request schemas each endpoint enforces, how callers authenticate, and the answers given before a run (400, 401, 403, 429).

Each operation carries x-kilasflow-workflow naming the workflow and node that serve it. A workspace whose operator turned on the endpoints.publicDocs setting also publishes the document, without that extension, at /endpoints/\<handle>/openapi.json and a reference page at /endpoints/\<handle>/docs.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints/openapi.json" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200` with a JSON object.

## Get each API endpoint's request stats

`GET /api/v1/endpoints/stats` (`get-endpoint-stats`)

Counts the requests each route answered in the window, how many got a 4xx or a 5xx, and its median and 95th percentile time to answer.

Requests refused before a run (a missing key, a 400, a 429) count too. Requests are kept for seven days; a path no route matches is not counted. missing says how many requests of the window could not be logged and are in no figure.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints/stats" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `window` | query | string | How far back to count. One of `1h`, `24h` or `7d`. |

**Answers** `200`:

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

| Field | Description |
| --- | --- |
| `items` | One row for each route called in the window, ordered by pattern then method. |
| `missing` | Requests of the window that are in none of these figures: they were answered, but the database did not keep up and they could not be logged. 0 but for a flood or a database that stood still. |
| `sampled` | True when the window held more requests than are read for the latency figures, which then come from the newest ones; the counts are never sampled. |
| `since` | Start of the window. |
| `window` | One of `1h`, `24h` or `7d`. |

## List requests API endpoints answered

`GET /api/v1/endpoints/requests` (`list-endpoint-requests`)

Lists requests most recently answered first: when, which route, the status, the time to answer, the key prefix and the run it started. No body, header, query or path value is kept. Requests are kept for seven days. gaps says where requests could not be logged, and how many.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints/requests" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `method` | query | string | Only this request method. |
| `pattern` | query | string | Only this route, as its pattern: /v1/users/:id. |
| `outcome` | query | string | Only requests answered below 400, with a 4xx, or with a 5xx. One of `success`, `clientError` or `serverError`. |
| `before` | query | string | Opaque cursor: the next of the page before, for the requests older than that page. |
| `limit` | query | integer | Requests to return. |

**Answers** `200`:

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

| Field | Description |
| --- | --- |
| `gaps` | Where requests are missing between the ones on this page, newest first: they were answered, but the database did not keep up and they could not be logged. Whichever filter is set, a gap counts the requests of every route. |
| `next` | Pass as before for the next, older page; null on the last page. |

## List endpoint keys

`GET /api/v1/endpoint-keys` (`list-endpoint-keys`)

Returns the keys this workspace's API endpoints accept, newest first, without their secrets. The list is not paged: a workspace holds at most 100 keys.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
[
  {
    "createdAt": "2026-01-02T15:04:05Z",
    "endpoints": [
      "string"
    ],
    "id": "string",
    "name": "string",
    "prefix": "string",
    "rateLimitPerMinute": 0
  }
]
```

| Field | Description |
| --- | --- |
| `endpoints` | Endpoints the key may call, as METHOD /v1/path. Empty means every endpoint that uses API key authentication. |
| `name` | A label telling keys apart, such as the client it was given to. A workflow reads it as $json.apiKey.name. |
| `prefix` | The public part of the key, shown so two keys can be told apart. Not a secret. |
| `rateLimitPerMinute` | Requests a minute this key may make across every endpoint it calls; 0 is no limit of its own. |

## Create an endpoint key

`POST /api/v1/endpoint-keys` (`create-endpoint-key`)

Mints a key for the callers of this workspace's API endpoints. The answer carries the whole key once; only a hash is kept. Callers send it as X-API-Key or Authorization: Bearer to an endpoint whose authentication is API key. An endpoint key cannot call this management API.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"mobile-app"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `endpoints` | array of string | Endpoints the key may call, as METHOD /v1/path (parameter names do not matter). Omit for every endpoint. |
| `name` | string, required | A label telling keys apart, at most 64 characters. |
| `rateLimitPerMinute` | integer | Requests a minute across every endpoint the key calls; 0 or omitted is no limit of its own. |

**Answers** `201`:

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

| Field | Description |
| --- | --- |
| `endpoints` | Endpoints the key may call, as METHOD /v1/path. Empty means every endpoint that uses API key authentication. |
| `name` | A label telling keys apart, such as the client it was given to. A workflow reads it as $json.apiKey.name. |
| `prefix` | The public part of the key, shown so two keys can be told apart. Not a secret. |
| `rateLimitPerMinute` | Requests a minute this key may make across every endpoint it calls; 0 is no limit of its own. |
| `token` | The whole key, kfk1_…. Shown only in this answer; only a hash is stored, so a lost key is replaced, not recovered. |

## Delete an endpoint key

`DELETE /api/v1/endpoint-keys/{id}` (`delete-endpoint-key`)

Revokes a key: a caller holding it is refused with 401 from the next request on.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/endpoint-keys/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Endpoint key identifier. |

**Answers** `204` with no body.
