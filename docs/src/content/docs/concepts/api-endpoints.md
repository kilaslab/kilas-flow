---
title: API endpoints
description: Build an HTTP API from workflows. Each API Endpoint node answers one method on one path pattern, under an address of the workspace's own.
sidebar:
  order: 9
---

A webhook is an address another system posts to. An **API endpoint** is an
address you design: a method and a path such as `GET /v1/users/:id`, served
next to the workspace's other endpoints, answered by the workflow behind it.
Put an **API Endpoint** node at the start of a workflow, end the branch with a
**Respond to Webhook** node, activate it, and the route answers.

## The address

```
https://<your instance>/endpoints/<handle>/<version>/<path>
```

- **handle** is the workspace's own: ten lowercase letters and digits, minted
  the first time anyone asks for it and never changed afterwards, so an address
  you hand out stays valid. It is not the tenant id, which belongs to the host
  that embeds KilasFlow.
- **version** is the node's *Version* field, `v1` by default. Leave it empty
  for an endpoint with no version segment. Running `v1` and `v2` of the same
  path side by side is two endpoints, usually in two workflows.
- **path** is the node's *Path*: segments of letters, digits and `-._~`, or a
  parameter written `:name`. `/` alone is the root.

The workflow's own address list (`GET /api/v1/workflows/{id}/webhooks`, and the
address panel in the editor) shows the endpoint's URL before you activate it.
`GET /api/v1/endpoints` lists every endpoint the workspace has active, with the
base URL they share.

## How a request is matched

1. The handle names the workspace. An unknown handle is a 404.
2. The request path is split into segments and percent-decoded. A path with an
   empty segment (`//`), a `.` or `..` segment, or an encoded `/` is refused
   with 404 rather than guessed at.
3. Every active endpoint of the workspace whose pattern has the same number of
   segments is compared, segment by segment. A literal must match exactly and
   case-sensitively; a parameter matches any one segment.
4. When several match, the more specific one wins: at the first segment where
   they differ, a literal beats a parameter. `GET /v1/users/me` and
   `GET /v1/users/:id` can both exist, and `/v1/users/me` reaches the first.
5. When a path matches but not with this method, the answer is
   `405 Method Not Allowed` with an `Allow` header listing what does answer.
   `HEAD` is answered by a `GET` endpoint, which runs its workflow like a
   `GET` does, so keep `GET` workflows free of side effects. `OPTIONS` is the
   CORS preflight and never starts a run.

Every miss is a `application/problem+json` body, and none of them names a
workflow, a node or another workspace.

Two endpoints of one workspace may not answer the same method on patterns that
match the same requests: `/v1/users/:id` and `/v1/users/:userId` are one route.
Activating the second is refused with `409 Conflict`, naming the workflow that
already answers. The same pattern in two workspaces is not a conflict, because
their handles differ.

An endpoint answers only at its `/endpoints` address. Its binding also has a
minted webhook route internally, and `/webhook/<route>` refuses it with the same
404 as any unknown route.

## What the workflow receives

The API Endpoint node's output is the request, in the same shape a Webhook
node gives:

| Field | What it holds |
| --- | --- |
| `params` | The path parameters, by name: `{{ $json.params.id }}` |
| `query` | The query string |
| `body` | The decoded body: JSON, form fields, or text |
| `headers` | The request headers. Credential headers are redacted when the run is read back |

## The answer

*Respond* defaults to **Using a Respond to Webhook node**: the request waits for
the run and is answered with that node's status, headers and body. **When the
last node finishes** answers with the last node's output, and **Immediately**
answers before the run starts, for endpoints that only accept work. A run that
does not answer before the instance's webhook response timeout gets a 504; the
run itself carries on.

Every request is an ordinary execution: it goes through the durable queue, is
listed under Executions with trigger `webhook`, and counts toward usage like
any other run.

## Authentication, origins and addresses

The node takes the same *Authentication* modes as a Webhook node (basic, header
or JWT, each from a credential), the same *Allowed Origins (CORS)* list, and the
same IP allow-list. They are checked before a run is queued, so a refused
request costs nothing.

## Embedding

An embed session sees the endpoints of the workflows it may open through each
workflow's address list. The workspace-wide list at `GET /api/v1/endpoints` is
refused to embed sessions and to keys bound to one workflow, because it names
workflows they cannot see.
