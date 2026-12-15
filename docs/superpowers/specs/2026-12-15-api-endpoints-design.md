# API endpoints: KilasFlow as an HTTP backend builder

Status: accepted, 2026-12-15. Target: v0.2.0.

KilasFlow can already answer HTTP: a Webhook trigger, a Respond to Webhook
node, data tables with filters and upserts. What it cannot do is look like an
API. Every webhook lives at an opaque `/webhook/<route>`, the path a person
types is only a label, auth is one shared secret per trigger, nothing checks a
request's shape, and there is no spec a caller can read. This note is how the
same machinery becomes an endpoint builder in the spirit of Xano or BuildShip,
without a second request pipeline beside the webhook one.

The embed angle decides several choices below: a SaaS that embeds KilasFlow
lets *its* customers build endpoints, so everything is tenant-scoped, works in
an embed session, and is refused by an embed node allow-list like any other
node.

## 1. The model: an endpoint is a trigger node

A new trigger, **API Endpoint** (`kilasflow.apiEndpoint`), carries:

- `method` (one of GET, POST, PUT, PATCH, DELETE),
- `path`, a pattern such as `/users/:id` or `/orders/:orderId/items`,
- `version`, a path prefix such as `v1` (empty for none),
- authentication, CORS, rate limit and request schema (sections 3-4),
- the response mode, defaulting to *Using a Respond node*.

The response is written by the existing Respond to Webhook node (status,
headers, body), so nothing about answering changes.

Why a new node rather than more options on Webhook: an imported n8n webhook
must keep meaning exactly what it means in n8n (opaque route, n8n's response
modes, n8n's auth modes). An endpoint has a different public address and a
stricter contract, and mixing the two would make every webhook option
conditional.

## 2. Routing

Public URL: `/endpoints/<handle>/<version>/<path>`, for example
`GET /endpoints/k7m2q9x4tr/v1/users/42`.

- `<handle>` is minted per tenant (10 random base32 characters) the first time
  it is asked for, and never changes. It is not the tenant id, because a host's
  tenant ids are the host's business and are not published.
- The endpoint is stored on the webhook binding the activation transaction
  already writes. Two columns are added to `webhook_bindings`: `api_pattern`
  (`/v1/users/:id`) and `api_key` (the same pattern with parameter names erased,
  `/v1/users/:`). A partial unique index on `(tenant_id, method, api_key)` makes
  `GET /v1/users/:id` and `GET /v1/users/:userId` in two workflows of one
  tenant a 409 at activation, naming the workflow that holds it. Two tenants
  can both serve `/v1/users/:id`; they differ by handle.
- Because the endpoint *is* a binding, activation, deactivation, publishing a
  version and deleting a workflow keep routing consistent for free: there is
  no second table to forget.
- Matching: the request path is split into segments and compared with every
  endpoint of that tenant and method. A literal segment beats a parameter at
  the first position where two patterns differ, so `/users/me` wins over
  `/users/:id` regardless of which was activated first. A path that matches a
  pattern under another method answers 405 with `Allow`. Parameters are
  percent-decoded once.
- The binding keeps its minted route, but `/webhook/<route>` refuses an
  endpoint binding with 404: an endpoint has one address.
- From the binding on, the request runs the webhook pipeline unchanged
  (`webhook.Handler.ServeBinding`): rate limit, CORS, IP allow-list, auth,
  body limit, queue, respond. That is the reuse that keeps this small.

### The synchronous path

Today a webhook that waits for its Respond node is queued, a worker is woken,
and the response arrives over the event broker. The queue is the right home for
a run (durable record, lease, tenant concurrency quota, retries, cancellation),
so it is not bypassed. What is bypassed is the *wait*: an endpoint request
queues its execution and then the request's own goroutine claims that exact row
(`ClaimNext` narrowed to one id, same predicate, same quota check, same lease)
and runs it through the same `runOnce` path a worker uses. If a worker got
there first, or the tenant is at its quota, the request falls back to waiting
on the broker exactly as a webhook does.

The inline lane is bounded (`engine.inline_slots`, default 8) so a flood of API
calls cannot take unbounded goroutines, and it only exists in a process that
also runs workers: a split `--role api` process queues and waits, as before.

## 3. Auth, CORS and rate limits

Modes on the endpoint: none, API key, JWT (existing `jwtAuth` credential),
HMAC signature (new `hmacAuth` credential: secret, header, algorithm, and a
timestamp header with a tolerance so a captured request cannot be replayed),
basic and header auth (existing).

**API keys** are a tenant resource: `POST /api/v1/endpoint-keys` returns the
plaintext once (`kfk_…`); only a SHA-256 hash and a short prefix are stored. A
key may be limited to a set of endpoints and carries its own rate limit. Keys
are sent as `Authorization: Bearer kfk_…` or `X-API-Key`. They are a different
thing from the management API keys and can never call `/api/v1`.

**Rate limit** per endpoint, per caller: per key when the endpoint uses keys,
per peer address otherwise, on the existing token-bucket store. The tenant-wide
webhook allowance still applies on top.

**CORS** uses the existing allowed-origins option, answered on preflight from
the methods bound on the matched path.

## 4. Validation and OpenAPI

The endpoint carries optional JSON Schemas for the body, the query string and
the path parameters. A request that does not match is answered 400 with an
`application/problem+json` body listing each failing field, before any
execution exists. Query and path values are coerced to the schema's types
(`"42"` against `integer` is 42), so the workflow receives typed values.

Each endpoint's schemas, auth and a summary become one OpenAPI 3.1 document
per tenant: `GET /api/v1/endpoints/openapi.json` for the owner, and, when the
tenant turns on public docs, `GET /endpoints/<handle>/openapi.json` plus a docs
page at `/endpoints/<handle>/docs` rendered by the same self-hosted reference
the engine API uses.

## 5. Instant CRUD from a data table

`POST /api/v1/datastores/{id}/endpoints` writes one ordinary workflow named
after the table with five API Endpoint triggers (list, get, create, update,
delete), each wired to the Data table node and a Respond node, with schemas
derived from the table's columns, and activates it. List takes the existing
filter, sort, select and count parameters. Because the result is a normal
workflow, everything after that is editing a workflow.

## 6. Versions and monitoring

- **Published vs draft** is the workflow's existing published version: editing
  does not change a live endpoint until the version is published. A draft can
  be called from the editor's test panel, which runs the latest saved version
  through the management API with the caller's session, never publicly.
- **v1 / v2** is the `version` segment: two endpoints with the same path and
  different versions are both live.
- **Monitoring**: every endpoint request writes one row to
  `endpoint_requests` (tenant, endpoint, method, matched pattern, status,
  latency, key id, execution id, time), bounded by a retention sweep. The
  management API answers per-endpoint counts, error rate and p50/p95 latency
  over a window, and the request log, both tenant-scoped.
