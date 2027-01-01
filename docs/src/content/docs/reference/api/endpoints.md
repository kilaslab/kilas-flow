---
title: Endpoints
description: "The API endpoints of a tenant, their public addresses and the keys of their callers."
sidebar:
  order: 8
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List the workspace's API endpoints

`GET /api/v1/endpoints` (`list-endpoints`)

Returns where this workspace's API is served and every endpoint an active workflow answers there.

An endpoint is a workflow whose trigger is an API Endpoint node; it answers at the base URL followed by its pattern, with each :name segment filled in by the caller. environment=staging returns the address and the endpoints of the staging side.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `environment` | query | string | Which side of the workspace's API: the published revisions, or the ones on staging. One of `production` or `staging`. |

**Answers** `200`:

```json
{
  "baseUrl": "https://flows.example",
  "host": "string",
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
| `baseUrl` | Where this workspace's endpoints are served: its own host when it has one, the API host (endpoints.public_url) when that serves this workspace, else /endpoints/\<handle> relative to this instance. |
| `host` | The host this workspace named for itself with set-endpoint-host, such as api.acme.com; empty when it has none. |
| `items` | Every endpoint an active workflow serves, ordered by pattern then method. |

## Get the workspace's API as an OpenAPI document

`GET /api/v1/endpoints/openapi.json` (`get-endpoints-openapi`)

Returns an OpenAPI 3.1 document describing every endpoint an active workflow answers: paths, path and query parameters, the request schemas each endpoint enforces, how callers authenticate, and the answers given before a run (400, 401, 403, 429).

Each operation carries x-kilasflow-workflow naming the workflow and node that serve it. A workspace whose operator turned on the endpoints.publicDocs setting also publishes the document, without that extension, at /endpoints/\<handle>/openapi.json and a reference page at /endpoints/\<handle>/docs.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints/openapi.json" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `environment` | query | string | Which side of the workspace's API: the published revisions, or the ones on staging. One of `production` or `staging`. |

**Answers** `200` with a JSON object.

## Read the workspace's API host and its DNS record

`GET /api/v1/endpoints/host` (`get-endpoint-host`)

Gives the host this workspace's API is served at, and the DNS record that proves it. With `host`, gives the record for a host the workspace may set, and whether the DNS has it. Changes nothing.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoints/host" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `host` | query | string | A host the workspace may set, to read its DNS record first. Left out, the one it has. |

**Answers** `200`:

```json
{
  "baseUrl": "https://flows.example",
  "host": "string",
  "proof": {
    "found": false,
    "name": "string",
    "type": "string",
    "value": "string"
  }
}
```

Can be missing: `proof`.

| Field | Description |
| --- | --- |
| `baseUrl` | Where the workspace's endpoints are served now: the host when it has one, else as list-endpoints gives it. |
| `host` | The workspace's own host, such as api.acme.com; empty when it has none. |
| `proof` | The DNS record that proves the host is the workspace's own. Left out when it needs none: a name under .localhost, and the server's own workspace when server.public_url is set or sign-in is off. |
| `proof.found` | Whether the DNS gives the record now. A new one can take some minutes to show. False, too, when the DNS gives no answer. |
| `proof.name` | The record's full name, such as _kilasflow.api.acme.com. |
| `proof.type` | The record's type: TXT. |
| `proof.value` | The record's value. |

## Serve the workspace's API at a host of its own

`PUT /api/v1/endpoints/host` (`set-endpoint-host`)

Serves this workspace's endpoints at the root of a host, such as https://api.acme.com/v1/products, in place of the host it had.

The host answers the API only: no dashboard and no /api. Every endpoint also stays at /endpoints/\<handle> on the instance. Point the name at this server, or at the proxy in front of it, which has to pass the Host on; the address is given with the scheme and port of the instance's API host, or of the instance. The workspace proves the host with a DNS record that get-endpoint-host names, looked up here and not on every request. Without it the answer is 422, with the record in `errors[0].value`. The server's own workspace needs none when server.public_url is set or sign-in is off. A value that is no host name is 422, as are this instance's own host, its API host (endpoints.public_url) and the host this request was sent to. A host another workspace proved is 409 while that workspace's record is there. 403 when the operator turned workspace hosts off. The change applies at once on the process that served it and within 2 s on every other.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/endpoints/host" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"host":"api.acme.com"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `host` | string, required | A host name of the workspace's own, without a scheme, port or path, such as api.acme.com. Point it at this server, or at the proxy in front of it. |

**Answers** `200` with the same body as [Read the workspace's API host and its DNS record](#read-the-workspaces-api-host-and-its-dns-record).

## Stop serving the workspace's API at its own host

`DELETE /api/v1/endpoints/host` (`delete-endpoint-host`)

The host answers this API no more, and another workspace may take it.

While the name still points at the server it opens the server itself, like any other name that does, so take its DNS records away too. The endpoints stay at /endpoints/\<handle>, and at the instance's API host for the workspace it serves. A workspace with no host answers 204 too.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/endpoints/host" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `204` with no body.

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
| `environment` | query | string | Which side of the workspace's API: the published revisions, or the ones on staging. One of `production` or `staging`. |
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
| `environment` | query | string | Which side of the workspace's API: the published revisions, or the ones on staging. One of `production` or `staging`. |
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
    "environment": "production",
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
| `environment` | The side of the API the key opens. No key opens both. One of `production` or `staging`. |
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
| `environment` | string | The side of the API the key opens, production when omitted. A staging key is refused by production endpoints, and the other way round. One of `production` or `staging`. |
| `name` | string, required | A label telling keys apart, at most 64 characters. |
| `rateLimitPerMinute` | integer | Requests a minute across every endpoint the key calls; 0 or omitted is no limit of its own. |

**Answers** `201`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "endpoints": [
    "string"
  ],
  "environment": "production",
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
| `environment` | The side of the API the key opens. No key opens both. One of `production` or `staging`. |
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
