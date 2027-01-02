---
title: API endpoints
description: Give a workflow an address such as GET /v1/orders/:id and it answers like any other HTTP API.
sidebar:
  order: 9
---

An **API endpoint** gives a workflow a method and a path you choose, such as
`GET /v1/users/:id`. To make one:

1. Start a workflow with an **API Endpoint** node. Set *Method* to `GET` and *Path* to
   `/hello/:name`.
2. Connect a **Respond to Webhook** node. Set *Respond with* to **JSON** and *Body*, in
   Expression mode, to `{{ { greeting: 'Hello ' + $json.params.name } }}`.
3. Activate the workflow and copy the **Endpoint URL** from the top of the first node.

```sh
curl "https://flows.example.com/endpoints/<handle>/v1/hello/Ada"
# {"greeting":"Hello Ada"}
```

![The settings of the API Endpoint node: 1, copy the address. 2, Method. 3, Path](../../../assets/guides/node-api-endpoint-light.webp)

If another system only needs somewhere to post its events, a
[webhook](/concepts/webhooks/) is enough. To serve a data table, [let KilasFlow make the
workflow](#a-rest-api-from-a-data-table).

## The address

```
https://<your instance>/endpoints/<handle>/<version>/<path>
```

| Part | What it is |
| --- | --- |
| handle | Ten letters and digits that name your workspace. It never changes. |
| version | The node's *Version*, `v1` by default. Leave it empty for no version. |
| path | The node's *Path*: letters, digits, `-._~` and parameters written `:name` |

`GET /api/v1/endpoints` lists the active endpoints of the workspace. The **API** page shows
the base URL and copies each route's.

### A host for your API

Each workspace can be served at the root of a domain of its own, with no handle:

```
https://api.acme.com/<version>/<path>
```

On the **API** page, choose **Use your domain** beside the base URL and enter the domain,
such as `api.acme.com`. Or run `kilasflow endpoint host set api.acme.com --yes`.

- Point the name at the server first, with a CNAME or A record, or at the proxy in front,
  which has to pass the `Host` on and answer with a certificate for it.
- Show that the domain is yours with a second DNS record, a TXT named
  `_kilasflow.api.acme.com`. The page gives you its value, and so does
  `kilasflow endpoint host get --host api.acme.com`. Keep the record: once it is gone, another
  workspace that has one may take the domain. A name under
  `.localhost` needs none. Nor does the server's own workspace, once
  [`server.public_url`](/operate/configuration-reference/#serverpublic_url) is set.
- The domain answers the API only: the dashboard and `/api` stay on the server's own address,
  and no path reaches another workspace.
- The API page, the editor and the OpenAPI documents give the domain. The
  `/endpoints/<handle>` address keeps working, so links you gave out before still do.
- The address has the scheme and port of the server's API host below, or of
  `server.public_url`.
- A domain is one workspace's. Another workspace's, the server's own and its API host are
  refused. **Remove domain** frees it. Take its DNS records away too: a name that still points
  here opens the server itself.
- The operator lists and removes domains with `kilasflow tenant hosts`, and turns them off
  with [`endpoints.workspace_hosts`](/operate/configuration-reference/#endpointsworkspace_hosts).
- Anyone signed in to the workspace can set it, as can a key without scopes. A scoped key
  can only read it.

The server can also give the API a host of its own, which serves the server's own
workspace, the one made when the server was set up:

```sh
KILASFLOW_ENDPOINTS_PUBLIC_URL=https://api.example.com
```

- That workspace is then served at `https://api.example.com/<version>/<path>`, unless it set a
  domain of its own, which comes first.
- `make dev` serves it at `http://api.localhost:8080`, which reaches your machine with no
  DNS setup. A workspace domain such as `acme.localhost` is then at
  `http://acme.localhost:8080`.

![The API page: each endpoint with its calls, errors and answer time, and the newest requests below](../../../assets/guides/apis-light.webp)

## How a request is matched

- **A fixed segment wins over a parameter.** With both `/v1/users/me` and
  `/v1/users/:id`, a call to `/v1/users/me` reaches the first. Case matters.
- **A `GET` endpoint also answers `HEAD`**, and runs its workflow for it. So a `GET`
  should change nothing.
- **A path with no endpoint** is a `404`. So is one with an empty segment, `.`, `..` or an
  encoded `/`.
- **A path with another method** is a `405`, with the right ones in `Allow`.
- **Two endpoints cannot answer the same requests.** `/v1/users/:id` and
  `/v1/users/:userId` are the same route, so activating the second is a `409` that names
  the first workflow.

## What the workflow receives

The node puts out the request as a Webhook node does: `params`, `query`, `body` and
`headers` ([the fields](/concepts/webhooks/#shapes-what-the-trigger-emits)). Two fields
depend on *Authentication*:

| Field | What it holds |
| --- | --- |
| `apiKey` | The [key](#api-keys) that called: its `id`, `name` and `prefix`. With **API key**. |
| `jwtPayload` | The claims of the caller's token, such as `{{ $json.jwtPayload.sub }}`. With **JWT auth**. |

A request may have 1 MiB (`webhook.max_body_bytes`). A larger one is a `413`. Requests with
[files](#files) may be larger.

## Files

A caller sends a file as a form field, and the workflow gets it as a file:

```sh
curl "$KILASFLOW/endpoints/$HANDLE/v1/claims" -F title='Broken screen' -F photo=@front.jpg
```

The item has the file in the binary field `photo`. Give that name to the node that needs the file, such
as *Input binary field* of Extract From File. `body` describes the file:

```json
{
  "title": "Broken screen",
  "photo": { "fileName": "front.jpg", "mimeType": "image/jpeg", "fileSize": 48211, "binaryKey": "photo" }
}
```

- **A field sent more than once** gives `photo0`, `photo1` and so on, and `body.photo` is a list. The `[]`
  of a name such as `photos[]` is left out of the binary field.
- **A request that is a file itself**, such as a picture, a PDF or a ZIP, gives one file in `data`. JSON,
  XML and text stay in `body`, and so does a CSV. With the *Body schema*
  `{"type": "string", "format": "binary"}`, every body is a file.
- **The name and type are what the caller claims.** The type is not checked against the contents.
  To take only pictures, check `{{ $json.body.photo.mimeType }}` with an IF node.
- **The server needs** [`binary.root`](/operate/configuration-reference/#binaryroot). Without it, a request
  with a file is a `415`. Separate API and worker processes have to share that directory.
- **The editor's sample request has no files.** Activate the workflow and send a real one. The run
  shows its files under **Attachments**.

Files belong to the run and are deleted with it. A request with files always runs as
[Durable](#durable-or-fast).

To say which files you take, declare them in the *Body schema*. `maxLength` is the size in bytes:

```json
{
  "type": "object",
  "required": ["title", "photo"],
  "properties": {
    "title": { "type": "string" },
    "photo": { "type": "string", "format": "binary", "maxLength": 5000000 }
  }
}
```

| Limit | Default | Past it |
| --- | --- | --- |
| The whole request | 32 MiB, [`webhook.max_upload_bytes`](/operate/configuration-reference/#webhookmax_upload_bytes) | `413` |
| The whole request, with an [HMAC signature](#hmac-signatures) | 16 MiB, or `webhook.max_upload_bytes` if that is lower | `413` |
| One file | 16 MiB, [`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes) | `413` |
| The text fields, with the files' names and types | 1 MiB, `webhook.max_body_bytes` | `413` |
| Files, and parts of a form in all | 50, and 1,000 | `400` |
| Time to arrive | 30 minutes. 30 seconds of silence, or less than 16 KiB a second on average, also ends it. | `408` |
| Requests with files that arrive at once | 128 for a server process, 32 for a workspace, 8 from one address | `503` with `Retry-After` |
| Signed ones over 1 MiB that arrive at once | 4 for a workspace, 2 from one address | `503` with `Retry-After` |

Behind a reverse proxy, all callers count as one address. The proxy has a size limit of its own. nginx
takes 1 MiB until you raise `client_max_body_size`.

## Request validation

Under *Options*, give a JSON Schema for the **Body schema**, **Query schema** or **Path
parameter schema**. A request that does not match gets a `400` and starts no run:

```json
{
  "title": "Bad Request",
  "status": 400,
  "detail": "The request does not match this endpoint's schema.",
  "code": "invalid_request",
  "errors": [
    { "location": "params.storeId", "message": "must be an integer, not a string" },
    { "location": "body.quantity", "message": "must be at least 1" },
    { "location": "body.sku", "message": "is required" }
  ]
}
```

It lists up to 20 errors, and never repeats what the caller sent.

**Query, path and form values arrive as text.** Declare `integer`, `number` or `boolean`
and the workflow gets the converted value. With `{"storeId": {"type": "integer"}}`,
`{{ $json.params.storeId + 1 }}` is `8` for `/stores/7`. Only plain decimals convert, such
as `42`, `-3`, `0.5` or `1e3`. A query key declared `array` is a list, also when it is sent
once. A JSON body is checked as sent.

These keywords of JSON Schema 2020-12 work:

| For | Keywords |
| --- | --- |
| Shape | `type` (one or a list), `properties`, `required`, `additionalProperties`, `items`, `enum`, `const` |
| Text | `minLength`, `maxLength`, `pattern` (RE2), `format`: `email`, `uuid`, `date`, `date-time`, `uri`, and `binary` for a [file](#files) |
| Numbers | `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf` |
| Lists and objects | `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties` |
| Notes, which check nothing | `$schema`, `$id`, `$comment`, `title`, `description`, `default`, `examples`, `deprecated`, `readOnly`, `writeOnly` |

Any other keyword, such as `$ref` or `oneOf`, stops the workflow from being activated. So
does a very large pattern such as `[a-z]{1000}`. Query and path schemas have `"type":
"object"`, and a path schema names only parameters of the path. An `integer` past
±9007199254740991 fails, and so does text over 10,000 bytes that has a `pattern` or
`format`.

## The answer

| Respond | The caller gets |
| --- | --- |
| **Using a Respond to Webhook node** (the default) | That node's status, headers and body |
| **When the last node finishes** | The last node's output |
| **Immediately, without waiting for the run** | An answer before the run starts |
| **Streaming AI output as it is generated** | [A stream of events](#streaming-ai-output) |

*Response code*, under *Options*, sets the status when no Respond to Webhook node does.
*Response headers* of the trigger go with every answer of the workflow, which suits a
`Cache-Control`. Set a cookie or another header of one answer under *Headers* of the Respond to Webhook node, with [a row
for each cookie](/concepts/webhooks/#one-header-several-times). [Four ways to
answer](/concepts/webhooks/#four-ways-to-answer) says what a failed or empty run answers.

A run that has not answered after `webhook.response_timeout`, 30 seconds by default, gives
a `504` and goes on. Each request is listed under Executions with the trigger `webhook`.

### Work after the answer

Put mail, reports and slow calls in a workflow of their own. Call it with an **Execute
Sub-workflow** node whose *Mode* is [**Start it in the background and continue at
once**](/concepts/execution-model/#sub-workflows). Nodes after the Respond to Webhook node
also run after the answer, as part of the same run.

### Durable or fast

*Execution*, under *Options*, decides when a run is saved, and so what a crash can lose.
Most endpoints keep **Automatic**.

- **Automatic** runs the workflow at once, and saves the run just before the first node
  that may change something. A workflow that only reads is saved after its answer.
- **Durable** saves the run before it starts, and again after each node. It is slower.
  Choose it to have a record of every request that arrived.
- **Fast** saves the run only after the answer. Choose it for writes the caller can
  repeat. **Do not use it where a lost request costs something**, such as a payment or a
  message.

| | Automatic | Durable | Fast |
| --- | --- | --- | --- |
| The server crashes | A run that may have changed something starts again. A run that had only read is lost. | The run starts again | Requests in flight are lost, and leave no record |
| The server is stopped or updated | The run ends within [`server.shutdown_timeout`](/operate/configuration-reference/#servershutdown_timeout), or is cancelled. One that sent nothing yet and was answered with an acknowledgement starts again. | It ends, or starts again | It ends within that time, or is cancelled |
| Records of runs that ended just before a crash: usually the last 0.2 seconds, more while the database falls behind | Lost, if they only read | Kept | Lost |
| Too many requests | They wait for their turn. One whose turn is not near after a second goes to the queue | They wait in the queue | They wait up to a second, or 4 if their turn is near, then get a `503` with `Retry-After`. Send them again. |
| Watching or cancelling a run | After its first second | Yes | No |
| Nodes that wait: Wait, Form, Respond to Chat, *Send and Wait* | Yes | Yes | No. The workflow cannot be activated. |
| A changed variable, credential or route | At once, or within 2 seconds with several servers | At once | Within 2 seconds |

For Automatic, nodes that shape data only read, such as Edit Fields, IF and Merge. So do a
Redis or data table node that reads, and a Code node that calls no helper. PostgreSQL only
reads with a plain `SELECT` from tables. A view counts as a change, and so does a function
of your own, unless it is marked `STABLE` or `IMMUTABLE`. Every other node counts as a
change, also an HTTP Request with `GET`. If the database cannot save the run at that point,
the caller gets a `503` with `Retry-After`, and nothing was changed.

A server runs [`execution.fast_concurrency`](/operate/configuration-reference/#executionfast_concurrency)
Fast requests at once, 32 by default. One tenant takes at most three quarters of them.
Automatic runs share
[`execution.max_concurrent`](/operate/configuration-reference/#executionmax_concurrent)
with the workers.

Some requests go through the queue whatever you choose: [streamed AI
output](#streaming-ai-output), Fast endpoints that
answer immediately, requests with an [`Idempotency-Key`](#idempotent-requests), and all
requests to a server process without workers. So do Automatic requests with an HMAC
signature, in a workflow that may wait, or of a tenant with a limit on concurrent runs.

### Live updates

A Respond to Webhook node set to **Event stream** keeps the caller connected, and other workflows send
events to it. [Live updates](/guides/live-updates/) has an example.

### Streaming AI output

This answer is a server-sent event stream (`text/event-stream`), so a page can show an AI
node's text while it is written:

```text
event: delta
data: {"text":"Halo"}

event: delta
data: {"text":", apa kabar?"}

event: done
data: {"text":"Halo, apa kabar?"}
```

| Event | What it means |
| --- | --- |
| `delta` | The next piece of text. Show it as a preview, since pieces can be missed. |
| `done` | The whole result, once, shaped by *Response data*. A Basic LLM Chain's text is in `text`, an AI Agent's in `output`. |
| `error` | Instead of `done`: the run failed, was stopped, gave no output or took too long. |
| `reset` | Clear what you showed. The server restarted, and the text comes again. |
| `: ping` | A comment every 15 seconds that keeps the connection open. |

- The model needs **Stream output** on, which is the default. For an AI Agent, **Enable
  streaming** does the same.
- **Stream from nodes**, under *Options*, names the AI nodes whose text may go out,
  separated by commas. Empty means all of them, so name one if another node's text is
  private.
- A Respond to Webhook node is ignored, and AI nodes in a sub-workflow do not stream.
- A stream lasts at most
  [`execution.max_timeout`](/operate/configuration-reference/#executionmax_timeout), one
  hour by default. If the caller leaves, the run goes on.

A Webhook trigger does not have this mode.

## Idempotent requests

A caller that got no answer can send the same request again without running the workflow
twice. It sends an `Idempotency-Key` header, with the same value for every retry:

```bash
curl -i -X POST "$KILASFLOW/endpoints/$HANDLE/v1/orders" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 7a1c9f0e-2f5b-4c3d-9e10-4b2f8d6a1c33' \
  -d '{"productId": 1, "email": "ada@example.com"}'
```

The retry gets the first status, headers and body, and `Idempotent-Replayed: true`. This also
holds for a run that failed or was cancelled, so send a new key to try again after an error. A
request that was refused before its run started has not used its key.

*Idempotency key*, under the node's *Options*, applies to `POST`, `PUT`, `PATCH` and `DELETE`. A
`GET` ignores the header.

| Choice | What it does |
| --- | --- |
| **Accept** (the default) | Uses a key when the caller sends one |
| **Require** | Refuses a request without a key |
| **Ignore** | Leaves the header to the workflow: `{{ $json.headers['idempotency-key'] }}` |

A key belongs to one request: the method, path parameters, query, body and files have to be the same. The
order of JSON fields and query parameters does not matter.

| Answer | `code` | Meaning | What the caller does |
| --- | --- | --- | --- |
| `400` | `idempotency_key_required` | The endpoint requires a key. | Send one. |
| `409` | `idempotency_key_reused` | The key was used for another request. | Send a new key. |
| `409` with `Retry-After` | `idempotency_key_in_flight` | The first request is still running, also after a `504`. | Send the same key again later. |
| `409` | `idempotency_key_other_cookies` | The first request had other cookies. Only without *Authentication*. | Nothing ran again. |
| `409` | `idempotency_stream_over` | The first request opened an [event stream](/guides/live-updates/) more than an hour ago. | Send a new key. |
| `410` | `idempotency_answer_gone` | The request was handled, and its answer is no longer kept. | Nothing ran again. |
| `422` | `idempotency_key_invalid` | A key has 1 to 255 printable ASCII characters and no spaces. | Correct the key. |
| `503` | none | The key could not be checked. Nothing ran. | Send the same key again. |

- **A key lasts 24 hours**
  ([`idempotency.retention`](/operate/configuration-reference/#idempotencyretention)), or until its run
  ends if that is later. After that it counts as new.
- **Answers are kept in the database** as the caller got them, tokens and cookies included, even if the
  workflow saves no runs. Choose **Ignore** if you don't want that. An answer over 1 MiB is read from
  the run instead, and is a `410` once the run is deleted.
- **[Streamed AI output](#streaming-ai-output)** is repeated as its `done` or `error` event only.
- **A [signed](#hmac-signatures) request** needs a new timestamp and signature for the retry, with the same
  key.

### Who gets the first answer

Callers that pick the same key don't get each other's answers. What counts as one caller depends on
*Authentication*:

| Authentication | One caller is |
| --- | --- |
| API key | One endpoint key |
| JWT auth | One `sub` of one issuer |
| Basic auth, Header auth, HMAC signature | Everybody who uses the credential |
| None | Everybody with the same `Authorization` header, or without one |

:::caution[Callers that share a credential]
Whoever sends the same key and the same request as another user of the credential gets that user's
answer. The workflow does not run, so it cannot check them. Use random keys such as a UUID, never an
order number. Put what tells users apart, such as a user id, in the path, query or body.

With *Authentication* **None**, a workflow that checks its callers by a header other than
`Authorization` or `Cookie` needs **Ignore**.
:::

## Authentication, origins and addresses

| Authentication | The caller sends |
| --- | --- |
| None | Nothing |
| [API key](#api-keys) | A key you made for that client |
| Basic auth, Header auth, JWT auth | The same as for a [webhook](/concepts/webhooks/#authentication-on-the-way-in) |
| [HMAC signature](#hmac-signatures) | A signature of the request |

To let users sign in with their own accounts, [build the endpoints that hand out a
token](/guides/sign-up-and-log-in/) and check it with JWT auth. *Allowed origins (CORS)* and
*IP allow-list* [work as on a webhook](/concepts/webhooks/#limiting-who-may-call).

### API keys

Make a key for each client on the dashboard's **API** page, under *Endpoint keys*, or over
the API:

```bash
curl -X POST "$KILASFLOW/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name": "mobile-app", "endpoints": ["GET /v1/users/:id"], "rateLimitPerMinute": 600}'
```

- **The key (`kfk1_…`) is shown once.** Copy it then. A lost key has to be replaced.
- `endpoints` lists what the key may call. Leave it out for every endpoint that takes
  keys.
- `rateLimitPerMinute` limits the key over all endpoints. Leave it out for no limit.
- To take a key back, choose *Revoke* in its **⋯** menu, or send
  `DELETE /api/v1/endpoint-keys/<id>`.

The client sends `X-API-Key: kfk1_…` or `Authorization: Bearer kfk1_…`. The workflow reads
who called as `{{ $json.apiKey.name }}`.

| Request | Answer |
| --- | --- |
| No key, or one that is unknown, revoked or another workspace's | `401` |
| A key outside its `endpoints` | `403` |
| A key over its limit | `429` with `Retry-After` |

An endpoint key opens no `/api/v1` address, and a key of `/api/v1` opens no endpoint. A
workspace holds at most 100.

### HMAC signatures

The caller signs each request with a secret you share, and never sends the secret itself.
Attach an **HMAC Signature** credential (`hmacAuth`):

| Field | Default | Meaning |
| --- | --- | --- |
| Secret | | The secret you share with the caller. |
| Signature header | `X-Signature` | Where the caller puts the signature. |
| Algorithm | HMAC-SHA256 | HMAC-SHA256 or HMAC-SHA512. |
| Timestamp header | `X-Signature-Timestamp` | Where the caller puts the time it signed, in unix seconds. |
| Tolerance (seconds) | 300 | How far that time may be from the server's clock, 1 to 3600. |
| Signed content | Body | **Body**, or **Method, path, query and body**. |

`POST /api/v1/credentials` fills in the same defaults, so `secret` is the only field you must
send.

The caller signs the timestamp, a dot and the exact bytes of the body. It sends the hex
digest, alone or as `sha256=<hex>` (`sha512=` for SHA-512):

```bash
body='{"event":"invoice.paid"}'
ts=$(date +%s)
sig=$(printf '%s.%s' "$ts" "$body" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl -X POST "$KILASFLOW/endpoints/$HANDLE/v1/hooks" \
  -H 'Content-Type: application/json' \
  -H "X-Signature-Timestamp: $ts" -H "X-Signature: sha256=$sig" -d "$body"
```

With **Method, path, query and body** it signs one part on each line: the timestamp, the
method in capitals, the path with its query exactly as sent, and the body. A proxy must
then pass the path on unchanged.

```bash
target="/endpoints/$HANDLE/v1/users/7?expand=team"
sig=$(printf '%s\n%s\n%s\n' "$ts" GET "$target" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl "$KILASFLOW$target" -H "X-Signature-Timestamp: $ts" -H "X-Signature: sha256=$sig"
```

:::caution[What a signature does not cover]
- With **Body**, the method, path and query are not signed. Put what the workflow acts on
  in the body, or sign the request too.
- With an empty *Timestamp header*, for senders such as GitHub (`X-Hub-Signature-256`), a
  captured request can be sent again for good. Each copy runs.
- A signature is valid on every endpoint with the same credential. Give each sender its
  own.
:::

| Request | Answer |
| --- | --- |
| A missing or wrong signature, or no timestamp where one is needed | `401` |
| A timestamp outside the tolerance | `401` |
| An empty body when only the body is signed and there is no timestamp | `401` |
| The same signed request again | `200` or `202` with `"duplicate": true`. The workflow does not run again. |
| The server cannot check for a repeat, because its database is away | `503`. Nothing ran, so send it again. |
| A credential that is missing or wrong | `500` |

A duplicate's answer does not repeat the workflow's own. To retry for the answer, sign again
with a new timestamp.

### Rate limit per caller

*Rate limit (per caller, per minute)*, under *Options*, limits one caller on this endpoint.
Past it the answer is `429` with `Retry-After`. A caller is an API key, or else a network
address. An IPv6 address counts by its `/64`, and `X-Forwarded-For` is not read.

- **Each server process counts by itself.** A key's own `rateLimitPerMinute` is shared by
  all of them with `ratelimit.store: database`.
- **A request with a wrong credential** gets its `401` without being counted here. The
  workspace's `ratelimit.webhook_per_minute` still limits it.
- **Each process counts 2,000 callers per workspace.** New callers past that are not
  limited until others go quiet, so do not rely on this against a flood.

## OpenAPI and docs

`GET /api/v1/endpoints/openapi.json` describes every active endpoint in OpenAPI 3.1: paths,
parameters, schemas, sign-in and refusals. The text of each comes from the node's
*Summary*.

```bash
curl -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  http://127.0.0.1:8080/api/v1/endpoints/openapi.json
```

Header and HMAC authentication are described in words, without the header's name. Notes in
`$comment` and `$id` are left out.

**API reference** on the API page opens `/api/v1/endpoints/docs`, a page to read and try
the same document. It needs your sign-in, and works whether or not you publish it.

### Publishing the reference to callers

An operator sets `endpoints.publicDocs` in the workspace's [tenant
settings](/operate/tenants/). These then answer without a sign-in:

- `GET /endpoints/<handle>/docs`, a reference page people can read and try
- `GET /endpoints/<handle>/openapi.json`, the document without workflow names

On [the API host](#a-host-for-your-api) they are `/docs` and `/openapi.json`.

Endpoints with an IP allow-list are left out. A change shows within 30 seconds. An endpoint
of your own at `/docs` or `/openapi.json` takes the place of these.

## A REST API from a data table

**Create REST API** on a data table's page makes a workflow that serves the table, and opens
it in the editor. Activate it to put it to work.

| Request | What it does |
| --- | --- |
| `GET /v1/products` | Lists rows by id, `limit` of them (1 to 100, 50 by default) after the id in `after`. Answers `{"items": [...], "next": <id or null>}`. Send `next` as `after` for the next page. |
| `GET /v1/products/:id` | Answers the row. |
| `POST /v1/products` | Adds a row and answers `201` with it. |
| `PATCH /v1/products/:id` | Changes the columns in the body and answers the row. |
| `DELETE /v1/products/:id` | Answers `204`. |

An id that does not exist is a `404`. A body with a wrong type or an unknown column is a
`400`. So is a create that leaves out a required column with no default, or a write that
sends a required column `null`. A write the table refuses, such as a value that a unique column already has, is a
`409`.

Callers need an [endpoint key](#api-keys). The body takes the table's columns in [their
types](/guides/data-tables/#column-types), except `id`, `createdAt`, `updatedAt` and file
columns. A decimal is read back as text, so send it as text to keep every digit.

`GET /api/v1/datastores/{id}/endpoint-workflow` gives the same draft without saving it. Send
the draft to `POST /api/v1/workflows` to create it.

| Parameter | What it sets |
| --- | --- |
| `operations` | Which routes, such as `list,get` |
| `resource` | The path segment, 1 to 40 lower-case letters, digits or hyphens. Without it, `Order Lines` becomes `/v1/order-lines`. |
| `version` | The version segment |
| `authentication` | `none` for endpoints that anyone can call |

**The workflow does not follow the table.** After you add, rename or drop a column, change
the schemas in its API Endpoint nodes or make the API again.

## Versions

Callers get the workflow's **published** version. Saving in the editor makes a draft they do
not see, until you press **Activate**, or **Publish** in the version panel. Publish an older
version to go back to it. To offer a new version beside the old one, serve it as `v2`.

You can publish while requests come in. A run that has changed something ends on the version
it began with. Every other request goes to the new version. If you changed the API Endpoint
node itself, a few callers get a `503` with `Retry-After`, and nothing was run.

## Staging

Try a new version over HTTP before your callers get it. Staging serves one version of the
workflow at an address of its own, with test credentials and test data, while the published
version keeps answering in production.

1. Save the workflow, open **Staging** in the editor's toolbar and choose a stand-in for each
   credential and data table it uses. A data table can get an empty copy there. Then put the
   version on staging.
2. Call the staging address, `https://<your instance>/endpoints/staging-<code>/v1/…`.
3. **Promote** it. Production then runs exactly the version you tried, with its own credentials
   and data.
4. If something is wrong, **roll back**. Production returns to the version it ran before.

```bash
kilasflow workflow staging set "$WORKFLOW_ID" --credential "$LIVE=$TEST" --data-table "$LIVE_TABLE=$TEST_TABLE" --yes
kilasflow workflow staging promote "$WORKFLOW_ID" --yes
kilasflow workflow rollback "$WORKFLOW_ID" --yes
```

- **Staging never uses a production credential or table on its own.** Without a stand-in the
  workflow does not go on staging, and the answer names what is missing. To share one on
  purpose, give the same id twice.
- **The same goes for** the workflows it calls, the collections of the built-in vector store, and
  the files, commands and KilasFlow node of the server.
- **Saving does not change staging.** Put the new version on it when you want it there.
- **Only the API endpoints run on staging.** Schedules, webhooks and other triggers stay in
  production.
- **Runs, static data, event streams and idempotency keys are kept apart.** A staging run is marked in
  Executions, and `{{ $execution.test }}` is `true` in it.
- **An endpoint key opens one side.** Make one for your tests on the **API** page, under Staging.
- **A [variable](/reference/expression-grammar/#variables) can have a staging value**, such as the
  address of a test server. Set it in **Settings → Variables**. Without one staging reads the
  production value, and putting the workflow on staging says so.
- A URL written in full in an HTTP Request node is the same on both sides. Put its host in a
  variable, `{{ $vars.API_BASE }}/orders`, to send staging elsewhere.
- **The address is hard to guess, not secret.** Keep the endpoint's *Authentication* on.
- **An agent's key** with `workflow:activate` can stage, promote, roll back and stop the workflows
  it made. Letting staging share something the workflow uses in production stays with you, and so does *allow*.
- Embed sessions, and keys bound to one workflow, cannot use staging.

## Monitoring

The dashboard's **API** page shows each route over the last hour, day or seven days: its
requests, `4xx` and `5xx` answers, the median and 95th percentile time, and the last call.
Below are the newest requests, each with its status, time, key and run. A refused request,
such as a `401`, has no run.

Over the API these are `GET /api/v1/endpoints/stats?window=1h|24h|7d` and
`GET /api/v1/endpoints/requests`. The second filters by `method`, `pattern` and
`outcome=success|clientError|serverError`, and pages with `before`, which takes the `next` of the page before. It also names the
workflow version that answered. The SDK has `getEndpointStats()` and
`listEndpointRequests()`.

- The log keeps no body, header, query or path value. It names the route, `/v1/users/:id`.
- Requests that match no route are not logged. Status `499` means the caller left before the
  answer.
- Requests are kept for **seven days**.
- **The page says how many requests are missing** from the log, and when. This happens only when the
  database stays behind and the server has 131,072 requests waiting to be logged, or a quarter of that
  for one workspace. The callers still get their answers. Over the API, `missing` counts them in the
  stats, and `gaps` lists them as `from`, `to` and `requests`. Both count all routes, whatever filter is
  set.
- A crash loses about the last second of the log. The runs are not affected.
- With more than 20,000 requests in the period, the times come from the newest 20,000.

## Embedding

An embed session sees the endpoints of the workflows it may open. These addresses refuse it,
and refuse keys bound to one workflow: `/api/v1/endpoints`, its OpenAPI document, its request
log and `/api/v1/endpoint-keys`.

- **A session cannot take requests from another workflow.** Beside another workflow's
  `GET /v1/users/:id` it cannot activate `GET /v1/users/me`. It cannot activate a path of
  parameters only, such as `/v1/:a/:b`. An endpoint the workflow already served stays.
- **A datastore session** with `datastore:read` may read the REST API draft of its own
  table, but cannot create the workflow.
- **To make or revoke an endpoint key** you need the workspace's unscoped key or a signed-in
  user. A scoped key with read access may list them.
