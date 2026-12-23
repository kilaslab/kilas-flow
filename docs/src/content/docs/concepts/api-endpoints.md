---
title: API endpoints
description: Give a workflow an address such as GET /v1/orders/:id and it answers like any other HTTP API.
sidebar:
  order: 9
---

An **API endpoint** gives a workflow an address you design: a method and a path,
such as `GET /v1/users/:id`. Use one when you want to offer an HTTP API of your
own. If another system only needs an address to post its events to, a
[webhook](/concepts/webhooks/) is enough.

To make one, put an **API Endpoint** node at the start of a workflow, end the
branch with a **Respond to Webhook** node, and activate the workflow. The route
answers from then on, next to the workspace's other endpoints.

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

1. The handle names the workspace. An unknown handle is a 404. While the database is
   away nobody can tell, so every address answers 503 with `Retry-After`.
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

An embed session is held to more. Its holder is your customer, and the
workspace's other workflows may be other customers', so a workflow it activates
or publishes may not serve an endpoint the router would choose over another
workflow's for some request. `GET /v1/users/me` is refused beside someone
else's `GET /v1/users/:id`, because it would take `/v1/users/me` from them. The
reverse is allowed: `GET /v1/orders/:id` beside someone else's
`GET /v1/orders/mine` takes nothing, because the literal still wins. A session
may also not activate a path made only of parameters, such as `/v1/:a/:b`,
which would answer every path of its length. None of these refusals names the
other workflow, and neither does the `409` for a route of the same shape. An
endpoint the workflow already served when the session acted may stay, so a
session publishing a workflow you activated with your own key keeps what you
set up, including routes that existed before this rule.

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
| `apiKey` | Which [endpoint key](#api-keys) called: `id`, `name` and `prefix`. Only with *Authentication* **API key** |
| `jwtPayload` | The claims of the caller's token: `{{ $json.jwtPayload.sub }}`. Only with **JWT auth** |

A request may be up to `webhook.max_body_bytes` large, 1 MiB by default. A larger
one is a `413`. [Files](#files) have a limit of their own.

## Files

A file sent to an endpoint is a file in the workflow, on the item of the API
Endpoint node. The nodes that read files find it there, in the binary property
named after its form field:

```sh
curl https://flows.example/endpoints/k3v9x2m7qa/v1/claims \
  -F title='Broken screen' \
  -F photo=@front.jpg
```

Text fields are in `body` as usual. For a file, `body` says what it is, and not
what is in it:

```json
{
  "title": "Broken screen",
  "photo": { "fileName": "front.jpg", "mimeType": "image/jpeg", "fileSize": 48211, "binaryKey": "photo" }
}
```

`binaryKey` is the binary property that holds the file. Give it to the node that
needs the file, for example as *Input binary field* of Extract From File.

- **A field sent more than once** gives `photo0`, `photo1` and so on, and a list in
  `body.photo`. The `[]` some clients add to a field's name is left out of the
  property: one `photos[]` is `photos`.
- **A request that is a file itself** gives one file, `data`. That is a body with the
  type of a picture, audio, video, PDF, archive or office document, or
  `application/octet-stream`. JSON, forms, XML and text, CSV too, stay in `body`.
  To have a CSV as a file, send it as a form field, or make the Body Schema
  `{"type": "string", "format": "binary"}`: then every body is the file, whatever
  its type.
- **The name and the type are what the caller said.** The name is reduced to a safe
  one. The type is not checked against the contents, so check it yourself before
  you rely on it.

To say which files an endpoint takes, declare them in the [Body
Schema](#request-validation). A file is a string of format `binary`, and
`maxLength` is its largest size in bytes:

```json
{
  "type": "object",
  "required": ["title", "photo"],
  "additionalProperties": false,
  "properties": {
    "title": { "type": "string" },
    "photo": { "type": "string", "format": "binary", "maxLength": 5000000 }
  }
}
```

Only `"format": "binary"` guarantees a file, and it takes any type. To take pictures
only, declare the field like this and check `{{ $json.body.photo.mimeType }}` in the
workflow, for example with an IF node.

| Limit | Default | Past it |
| --- | --- | --- |
| The whole request | 32 MiB, [`webhook.max_upload_bytes`](/operate/configuration-reference/#webhookmax_upload_bytes) | `413` |
| One file | 16 MiB, [`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes) | `413` |
| The text fields together, with the names and types of the files | 1 MiB, `webhook.max_body_bytes` | `413` |
| Files in one request | 50 | `400` |
| Parts of one form, text fields and files | 1,000 | `400` |
| A request signed with [HMAC](#hmac-signatures) | 16 MiB, or the first limit if that is lower | `413` |
| Time for the request to arrive | 30 minutes | `408` |
| Silence while it arrives | 30 seconds, and after the first 30 at least 16 KiB a second on average | `408` |
| Requests with files arriving at once | 32 for a workspace, 8 of them from one address, and 128 for the server | `503` with `Retry-After`, after waiting 5 seconds |
| Signed requests over 1 MiB arriving at once | 4 for a workspace, 2 of them from one address | `503` with `Retry-After`, after waiting 5 seconds |

A reverse proxy in front of the server has a limit too. nginx takes 1 MiB until
you set `client_max_body_size`. The server counts addresses by the connection, so
behind a proxy all callers share one. By default nginx hands a request on only once
it has all of it, so slow callers do not take these places.

The files are stored while they arrive and are not held in memory. A signed
request is the exception, because its signature covers all of it. Nothing is
stored for a caller who fails authentication, the allow-list or a rate limit. If
the request is refused later, or the caller hangs up, its files are deleted. They
belong to the run: they go when it is deleted, only its workspace can read them,
and a retry gets copies. A request with files is always
[durable](#durable-or-fast), also at an endpoint set to **Fast**.

File uploads need binary storage ([`binary.root`](/operate/configuration-reference/#binaryroot)).
Without it a request with a file is a `415`. Where API and worker processes are
separate, they have to share that directory.

The sample request that the editor asks for when you press Execute is JSON and
holds no file. To try the workflow with one, activate it and send a real request;
the run shows its files under **Attachments**. **Execute step** does not have that
request again, so after a change to the workflow send another one.

## Request validation

The node's options take a JSON Schema for each part of the request: **Body
Schema**, **Query Schema** and **Path Parameter Schema**. A request that does
not match is answered `400` before a run is queued, with every failing field:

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

Messages never repeat the value that was sent. At most 20 errors are listed.

Query strings and path parameters arrive as text, so a property declared
`integer`, `number` or `boolean` is converted before it is checked, and the
workflow reads the converted value: with `{"storeId": {"type": "integer"}}`,
`{{ $json.params.storeId + 1 }}` is `8` for `/stores/7`. Only plain decimal
text converts (`42`, `-3`, and for a number also `0.5` or `1e3`); `0x10`,
`1_000`, `+5` or ` 42 ` stay text and fail, so the workflow never reads a value
the caller did not send. A query key declared `array` that appears once is
read as a one-item list, and a repeated key is converted item by item. Form
bodies are converted the same way; a JSON body is checked as sent.

An `integer` is one a 64-bit float holds exactly, up to ±9007199254740991; a
larger one may already have been rounded and fails. A list over `maxItems` or a
string outside its length bounds reports only that, without checking each item
or the pattern, and a string longer than 10,000 bytes is not matched against a
`pattern` or `format` at all, so a large request costs no more than its size
to check.

The schemas are a strict part of JSON Schema 2020-12:

| Keywords | |
| --- | --- |
| Shape | `type` (one or a list), `properties`, `required`, `additionalProperties`, `items`, `enum`, `const` |
| Text | `minLength`, `maxLength`, `pattern` (RE2), `format`: `email`, `uuid`, `date`, `date-time`, `uri`, or `binary` for a [file](#files) |
| Numbers | `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf` |
| Lists and objects | `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties` |
| Ignored notes | `$schema`, `$id`, `$comment`, `title`, `description`, `default`, `examples`, `deprecated`, `readOnly`, `writeOnly` |

Anything else (`$ref`, `oneOf`, `if`, an unknown `format`, a misspelt `type`)
is refused when the workflow is activated or published, so a schema never goes
live with a rule that is silently skipped. So is a pattern whose compiled form is
too large to run on every request, such as `[a-z]{1000}`. A body schema needs a
method with a body; query and parameter schemas are `"type": "object"`, and a parameter schema may only
describe parameters the path declares.

## The answer

*Respond* defaults to **Using a Respond to Webhook node**: the request waits for
the run and is answered with that node's status, headers and body. **When the
last node finishes** answers with the last node's output, and **Immediately**
answers before the run starts, for endpoints that only accept work. A run that
does not answer before the instance's webhook response timeout gets a 504; the
run itself carries on. One that has not answered when a shutdown window is about
to close gets a 503, never an empty 200.

Every request is an ordinary execution: it is listed under Executions with
trigger `webhook`, and counts toward usage like any other run.

*Response Code*, under the node's *Options*, sets the status of an answer that no
Respond to Webhook node chooses. To send a cookie or any other header from the
workflow, put it under *Headers* of the Respond to Webhook node. The caller gets
it as written, and whoever reads the run sees a `Set-Cookie` as `[redacted]`.

To set two cookies, add two rows named `Set-Cookie`: each is sent as a header of
its own. This works for other headers that may repeat too, such as `Link`. A header
that holds one value by nature, such as `Content-Type`, `Location` or
`Access-Control-Allow-Origin`, is sent once, with the value of the last row. Write
the name the same way on both rows.

### Work after the answer

Mail, reports and calls to slow services need not keep a caller waiting. Put them
in a workflow of their own and call it with an Execute Workflow node whose *Mode*
is **Start it in the background and continue at once**: the endpoint answers, and
the work is a durable run with its own record, also when the endpoint itself is
[fast](#durable-or-fast). Nodes after a Respond to Webhook node run after the
answer too, as part of the request's own run.

### Durable or fast

*Execution*, under the node's *Options*, decides what happens between the request
and the answer. Most endpoints need no choice.

**Automatic**, which is also what an endpoint without the option gets, runs the
workflow at once in the process that took the request, and saves the run right
before the first node that may change something outside it: send a request, write
to a database, store a file, call another workflow. From there on the run is as
safe as a durable one. If the server dies, another worker picks it up and runs it
again. A workflow that only reads and computes is saved after its answer. All a
crash can lose of it is an answer the caller asks for again, and the record of
the last 0.2 seconds.

Whoever opens Executions, or asks the API for the run once the answer is there,
finds it: the server writes down what it has answered before it shows the
history. Of several servers over one database each does that for its own answers,
so a run that another one answered can appear up to 0.2 seconds later.

Which nodes only read is a fixed list, and a node that is not on it counts as one
that writes: an HTTP Request does, also a `GET`. Redis and data table nodes are on
it when they read. Code has the run saved when it calls a helper, and PostgreSQL
before anything but a plain `SELECT` from tables: one that calls a function the
server does not know to be harmless, or reads a view, a foreign table or a table
whose row-level security applies to the credential's user, counts as writing. So
does one that names a function defined in your database, unless that function is
marked `STABLE` or `IMMUTABLE`.

A caller that has its answer does not ask again. So if a node that is not on the
list, a Code or a PostgreSQL node comes after Respond to Webhook, the run is saved
before the answer goes out. In a workflow with an error workflow, any node after
the answer has that effect, because it may fail.

When the database cannot take the run at that point, because it is away, full or
too slow, the run ends there: nothing was sent or written, no run is left behind,
and the caller gets a `503` with `Retry-After`. A node that is set to continue on
an error does not change that. A run is not saved either once its workflow has
been switched off or replaced by a newer version.

**Durable** queues the run before anything happens, and saves it after every
node. That is a few dozen database statements around a workflow that may send
one, and most of the time a small endpoint takes. Choose it to have a record of
every request that arrived, whatever became of it.

**Fast** runs the workflow at once, in the memory of the process that took the
request, and saves the run after the answer has gone out, together with the
others that ended in the same moment. The answer, the run under Executions with
every node's input and output, usage, notifications, the error workflow and the
save settings are the same. Authentication, validation, rate limits and the
nodes' own limits are too.

What each one does:

| | Automatic | Durable | Fast |
| --- | --- | --- | --- |
| The server crashes or is killed | A run that may have changed something is run again by another worker. One that had only read is lost: its caller gets no answer. The records of such runs that ended about 0.2 seconds before are lost too | Another worker runs the request again | The requests in flight are lost and leave no record; so are the records of runs that ended about 0.2 seconds before. A file or a sub-workflow run that a lost run had stored stays behind |
| The server is stopped or updated | The run finishes within the shutdown window or is cancelled, and is recorded | The run finishes or is picked up again | As with Automatic |
| More requests than the server can take | They wait in the queue | They wait in the queue | They wait up to a second and get a `503` with `Retry-After`; nothing ran, so sending them again is safe |
| Watching a run live, or cancelling it | Once it has taken a second | Yes | No: it appears once it has ended |
| Wait, Form and Respond to Chat nodes, and *Send and Wait* | Yes, through the queue | Yes | No: activating the workflow is refused, naming the node |
| A changed variable, credential or route | Next request; within 2 seconds where several servers share a database | Next request | Within 2 seconds. A new version of the workflow is used as soon as its route is |

Choose Fast for writes the caller can safely repeat, where Automatic is not quick
enough; for reads the two are much alike. A request with an
[`Idempotency-Key`](#idempotent-requests) is run as a durable one there too. Do not choose it where a lost request costs something: taking a payment,
sending a message, anything the caller will not send again. A node in a fast run
does its work as surely as in a durable one; what a crash can lose is the rest
of the run and the record that it happened. A caller whose request was signed
with a timestamp has to sign it again after a crash, because the first signature
is used up.

A server runs up to
[`execution.fast_concurrency`](/operate/configuration-reference/#executionfast_concurrency)
fast requests at once, beside its workers. Tenants take turns for those places,
none can hold more than three quarters of them, and a tenant's own limit on concurrent runs applies to them in each process,
counted apart from its queued runs. An automatic run takes one of the places of
[`execution.max_concurrent`](/operate/configuration-reference/#executionmax_concurrent)
instead, which it shares with the workers.

Both need a process that serves the API and runs workers; an API process without
workers queues the request as usual. *Streaming* always uses the
queue, and so does *Immediately* with Fast. An automatic endpoint that answers
*Immediately* is saved before it does. One whose requests are signed or carry an
[`Idempotency-Key`](#idempotent-requests), whose workflow may wait, or whose tenant has a limit on concurrent runs
goes through the queue.

### Live updates

A Respond to Webhook node set to **Event stream** keeps the caller connected, and
other workflows send to it with **Send Event**: an order's status, a notification,
progress. [Live updates](/guides/live-updates/) has a complete example.

### Streaming AI output

**Streaming AI output as it is generated** answers with a server-sent event
stream (`text/event-stream`), so a chat front end can show an AI node's answer
word by word instead of waiting for the whole run:

```text
event: delta
data: {"text":"Halo"}

event: delta
data: {"text":", apa kabar?"}

event: done
data: {"text":"Halo, apa kabar?"}
```

- **`delta`** carries a piece of text an AI Agent or Basic LLM Chain
  generated, in order. Its model must have **Stream output** on (the default
  for the chat model nodes); an Agent also streams when its own **Enable
  streaming** is on. Pieces arrive a few times a second, not one per token.
- **`done`** comes last, once, with the run's result shaped by *Response
  Data*, exactly as **When the last node finishes** would answer: the first
  item, every item as an array, or `{}` for *No data*. Its fields are the last
  node's: a Basic LLM Chain's answer is under `text`, as above, and an AI
  Agent's under `output`.
- **`error`** comes instead of `done` when the run fails or is cancelled
  (`{"message":"Error in workflow"}`), when the last node produced nothing, or
  when the stream reaches its time limit.
- **`reset`** (`{}`) means the text streamed so far is about to come again:
  the worker running the workflow stopped mid-run (it crashed or lost its
  database connection) and another worker took the run over and generates the
  answer from the start. Clear what you showed and keep reading. A run that
  pauses on a Wait node and resumes does not reset, because nothing it already
  generated runs again.
- A `: ping` comment every 15 seconds keeps proxies from closing a quiet
  stream. The response sets `X-Accel-Buffering: no` so nginx passes each event
  on at once.

Only the text goes out: a delta never names the node or model it came from,
and a failure is the same generic message the other modes give.

**Stream From Nodes** (under *Options*) limits the stream to the AI nodes you
name, comma-separated. Leave it empty to stream every AI node in the run; name
the one that writes the answer when another, such as a classifier or a
planning step, should stay private. A name that matches no node is refused
when the workflow is activated.

The stream stays open while the run goes on, not just for the webhook
response timeout, and is capped by
[`execution.max_timeout`](/operate/configuration-reference/#executionmax_timeout)
(an hour when that is 0). If the caller disconnects the run carries on and its
result is in Executions.

Treat the deltas as a preview and `done` as the answer:

- A caller that reads too slowly can miss deltas; `done` is always whole.
- When the API and the workers run as separate processes (PostgreSQL only),
  the deltas reach the API process over the same LISTEN/NOTIFY channel that
  carries live execution events, with a long piece split across several
  notifications. Delivery there is best effort, as for every live event: if
  the listener is reconnecting, the caller misses those deltas and still gets
  `done`.
- AI nodes inside a sub-workflow called with Execute Workflow do not stream.
- A Basic LLM Chain whose output parser asks the model to repair its answer
  streams the repair attempt too.
- A Respond to Webhook node in the workflow is not used: the stream is the
  answer. A run that pauses on a Wait node holds the stream open until it
  resumes or the limit is reached.

A plain Webhook trigger does not offer this mode. n8n's Webhook has a mode
named "streaming" with a different wire format, so an imported workflow that
uses it is refused rather than answered in a format its callers do not read.

## Idempotent requests

A caller that gets no answer, because the connection broke or the wait was over,
cannot tell whether its request ran. If it sends an `Idempotency-Key` header, it
can send the same request again: the workflow runs once, and the repeat gets the
first answer. The workflow needs nothing for that.

```bash
curl -i -X POST "$KILASFLOW/endpoints/$HANDLE/v1/orders" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 7a1c9f0e-2f5b-4c3d-9e10-4b2f8d6a1c33' \
  -d '{"sku":"A-9","quantity":2}'
```

Send it a second time and the status, headers and body are the same, with
`Idempotent-Replayed: true` added. The caller makes up one key for each thing it
wants done, stores it before the first try, and uses it for every retry. Make keys
random, such as a UUID: a key that others can guess, like an order number, may
get them the answer ([who gets it](#who-gets-the-answer)).

*Idempotency Key*, under the node's *Options*, says what the endpoint does with
the header:

| | |
| --- | --- |
| **Accept** (default) | Used when a caller sends one. A request without it runs as always. |
| **Require** | A request without one is answered `400`, and nothing runs. |
| **Ignore** | The header is only data: `{{ $json.headers['idempotency-key'] }}`. |

It works for `POST`, `PUT`, `PATCH` and `DELETE`. `GET` ignores the header.

**What is given again.** Whatever the workflow answered, also when the run failed or
was cancelled: it may already have sent or written something. To try once more after
an error, send a new key. A request refused before its run started (`400`, `401`,
`429`, `503`) has not used its key.

**What makes a request the same.** The method, path parameters, query and body
have to match, and so do the files. The order of JSON fields and query parameters does not matter.
Headers are not compared, except those that say
[who is calling](#who-gets-the-answer).

| Answer | `code` | When |
| --- | --- | --- |
| `409` | `idempotency_key_reused` | The key was used for a different request. Send a new one. |
| `409` with `Retry-After` | `idempotency_key_in_flight` | The first request is still running. Ask again with the same key. |
| `409` | `idempotency_key_other_cookies` | On an endpoint without authentication: the first request came with other cookies. Nothing runs again. |
| `409` | `idempotency_stream_over` | The first request opened an [event stream](/guides/live-updates/) more than an hour ago. Send a new key to open another. |
| `410` | `idempotency_answer_gone` | The request was handled, and its answer is no longer there. Nothing runs again. |
| `422` | `idempotency_key_invalid` | A key is 1 to 255 printable ASCII characters, without spaces. |
| `400` | `idempotency_key_required` | The endpoint requires a key. |
| `503` with `Retry-After` | | The key could not be checked. Nothing ran. Try again with the same key. |

**When the first caller got no answer.** The run goes on if the caller leaves or
gets a `504`. Until it is done a retry gets the `409` above, and after that the
run's answer. If the server dies in the middle of a run, another worker runs it
again from the start, as it does with any run, which can be a few minutes later.

**How long and how much.** An answer is kept for 24 hours
([`idempotency.retention`](/operate/configuration-reference/#idempotencyretention)),
after which the key counts as new, unless its run is still going: then the key
stands until the run ends. An answer larger than 1 MiB is not kept. A retry
reads it from the run instead, and gets the `410` once that run is deleted. The
same goes for an answer the first caller never got. Answers are kept in the
database as the caller got them, tokens and cookies included, also when the
workflow does not save its runs. Only the endpoint gives them out, and only to the
same caller; no other page or API call shows them. Deleting the workspace deletes
them. Choose **Ignore** where that is not wanted.

**Streams.** A retry of a [streaming](#streaming-ai-output) request gets the
`done` or `error` event alone, without the text that came before it.

**Signed requests.** The key does not replace the
[replay guard](#hmac-signatures). Sign a retry again with a new timestamp to get
the first answer. A signature that ran the workflow or got its answer is
answered as a duplicate from then on; one that got a `409` can be sent again
as it is.

A request with a key goes through the queue, as with *Execution* **Durable**, so
it takes a little longer. That is how it runs once even if the server dies.

### Who gets the answer

A key belongs to one endpoint and one caller. Two callers that pick the same key
each get a run of their own. Who the caller is depends on *Authentication*:

| *Authentication* | One caller is |
| --- | --- |
| **API key** | The endpoint key. |
| **JWT auth** | The subject (`sub`) of the token, at its issuer. |
| **Basic**, **Header**, **HMAC signature** | The credential. **Everybody who uses it is the same caller.** |
| **None** | The `Authorization` header, if there is one. Everybody without it is the same caller. |

Where many people are one caller, whoever sends the same key and the same request
gets the first answer, and the workflow does not run, so it cannot check them
either. That matters if one app calls the endpoint for all its users with one
credential or endpoint key. Use random keys there, and put what tells the users
apart, such as a user ID, in the path, query or body. Otherwise choose **Ignore**.

If your workflow checks its callers itself, on an endpoint with **None**:

- By the `Authorization` header: a request with another token is another caller.
  A token that is renewed between the request and its retry makes the retry run
  again.
- By a cookie: a repeat with other cookies gets the `409`
  `idempotency_key_other_cookies`. It is never run again and never gets the
  answer. That can also happen to an honest retry, for example when the first
  answer set a cookie or the browser got a new one from another page.
- By any other header, such as `X-Api-Key`: the endpoint does not look at it. Use
  the endpoint's own *Authentication*, or choose **Ignore**.

## Authentication, origins and addresses

The node takes the same *Authentication* modes as a Webhook node (basic, header
or JWT, each from a credential), the same *Allowed Origins (CORS)* list, and the
same IP allow-list, plus **API key** and **HMAC signature**, below. All of them
are checked before a run is queued, so a refused request costs nothing.

The node's panel asks only for the credential the chosen mode uses: one picker
for basic, header, JWT or HMAC, and none for **None** or **API key**. Its
address is labelled *Endpoint URL*.

For users with accounts of their own, [Sign up and log
in](/guides/sign-up-and-log-in/) builds the endpoints that hand out a token, and
the others check it with **JWT auth**. A request carries that token as
`Authorization: Bearer …`; a cookie is
[checked in the workflow](/guides/sign-up-and-log-in/#keep-the-token-in-a-cookie).

### API keys

With *Authentication* set to **API key**, the endpoint accepts the
workspace's endpoint keys. Make one for each client that calls your API, on
the dashboard's **API** page under *Endpoint keys*: give it a name, an optional
limit of requests a minute, and, with *Only some endpoints*, the endpoints it
may call, picked from those that take a key now. The key is shown once, in the
dialog that made it; the list after that shows its prefix, its limit and its
endpoints (one that nothing serves any more is struck through), and *Revoke*
in a key's **⋯** menu deletes it. The same is one call to the API:

```bash
curl -X POST "$KILASFLOW/api/v1/endpoint-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name": "mobile-app", "endpoints": ["GET /v1/users/:id"], "rateLimitPerMinute": 600}'
```

The answer's `token` (`kfk1_…`) is shown only once; only its hash is stored, so
a lost key is revoked (`DELETE /api/v1/endpoint-keys/<id>`) and replaced. The
client sends it as `X-API-Key: kfk1_…` or `Authorization: Bearer kfk1_…`.

- *endpoints* limits the key to some endpoints, as `METHOD /version/path`.
  Parameter names do not matter: a key for `GET /v1/users/:id` still calls the
  endpoint after its parameter is renamed `:userId`. A key for `GET` also
  answers `HEAD`. Omit it for every endpoint that uses API keys.
- *rateLimitPerMinute* caps the key's requests across every endpoint it calls;
  0 or omitted is no cap of its own.

| Request | Answer |
| --- | --- |
| No key | 401 with `WWW-Authenticate: Bearer` |
| A key that is unknown, revoked or another workspace's | 401 |
| A key outside its *endpoints* | 403 |
| A key over its *rateLimitPerMinute* | 429 with `Retry-After` |

The workflow reads who called as `$json.apiKey`, with `id`, `name` and
`prefix`, so `{{ $json.apiKey.name }}` tells clients apart. The key's header is
redacted from the stored run. Endpoint keys open only endpoints: they are
refused everywhere under `/api/v1`, and the management keys of `/api/v1` are
not endpoint keys. A workspace holds at most 100.

### HMAC signatures

**HMAC signature** is for machine-to-machine calls, such as webhooks from
another service: the caller never sends the secret, only a signature of the
request made with it. Attach an **HMAC Signature** credential (`hmacAuth`):

| Field | Default | Meaning |
| --- | --- | --- |
| Secret | | The secret you share with the caller. |
| Signature Header | `X-Signature` | Where the caller puts the signature. |
| Algorithm | HMAC-SHA256 | HMAC-SHA256 or HMAC-SHA512. |
| Timestamp Header | `X-Signature-Timestamp` | Where the caller puts the time it signed, in unix seconds. Empty for senders that sign the body alone: then a captured request can be sent again. |
| Tolerance (seconds) | 300 | How far that time may be from the server's clock, 1 to 3600. |
| Signed Content | Body | **Body**, or **Method, path, query and body** to sign the request too (below). |

The defaults are the ones the dashboard fills in. A credential made with `POST
/api/v1/credentials` gets none: send `signatureHeader`, `algorithm` and
`timestampHeader` yourself. Without `timestampHeader` the signature covers the
body alone, and a request sent twice runs twice.

The caller signs `<timestamp>.<body>`, the timestamp, a dot and the exact
bytes of the body, and sends the hex digest, bare or as `sha256=<hex>`
(`sha512=` for SHA-512):

```bash
body='{"event":"invoice.paid"}'
ts=$(date +%s)
sig=$(printf '%s.%s' "$ts" "$body" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl -X POST "$KILASFLOW/endpoints/$HANDLE/v1/hooks" \
  -H 'Content-Type: application/json' \
  -H "X-Signature-Timestamp: $ts" -H "X-Signature: sha256=$sig" -d "$body"
```

With the timestamp header left empty the signature covers the body alone,
which is what GitHub-style senders do (put `X-Hub-Signature-256` in *Signature
Header*).

With *Signed Content* set to **Method, path, query and body**, the caller signs
the request as well, one part per line: the timestamp (left out when there is
no timestamp header), the method in capitals, the path and query exactly as it
sends them, and the body.

```bash
target="/endpoints/$HANDLE/v1/users/7?expand=team"
sig=$(printf '%s\n%s\n%s\n' "$ts" GET "$target" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl "$KILASFLOW$target" -H "X-Signature-Timestamp: $ts" -H "X-Signature: sha256=$sig"
```

That signature opens only `GET` on that one path and query, so it suits reads
and calls with an empty body. The query is signed as sent, so the caller must
send it in the order it signed it, and a proxy in front of KilasFlow must pass
the path on unchanged.

| Request | Answer |
| --- | --- |
| No signature, or no timestamp when one is required | 401 |
| A timestamp outside the tolerance | 401, as a possible replay |
| The same signed request again, inside the tolerance (see below for what counts as the same) | 200 or 202 with `"duplicate": true`; the workflow does not run again |
| The replay check cannot be made, for example the database is unreachable | 503; nothing runs, and the sender can try again |
| An empty body when the signature covers the body alone | 401: every empty body would carry the same signature |
| A signature that does not match the body, or a `sha256=` prefix on a SHA-512 endpoint | 401 |
| A body over the size limit | 413, before it is hashed |
| A credential missing, of another type, or with a tolerance out of range | 500: the endpoint is closed, never open |

The signature is checked over the bytes as they arrived, and the workflow then
reads the same body. The signature header is withheld from the stored run, by
the name the credential gives it.

With *Signed Content* left on **Body**, the signature covers the body, as the
services that send signed webhooks do, so know what it does not cover:

- **The method, path and query are not signed.** Put everything the
  workflow acts on in the body, or sign the request too with *Signed
  Content*; for reads without that, use API keys.
- **A timestamped request runs once.** (With the request signed, the
  signature alone names it, address included.) Sent again while its timestamp is
  still inside the tolerance, it is answered as a duplicate and runs nothing.
  With a body, the same signature is the same request whatever method, path
  or query it arrives with, so a captured request cannot be replayed under
  another address. With an empty body the signature covers only the
  timestamp, so the method, path and query (in any order or escaping) tell
  two calls apart: `GET /users/1` and `GET /users/2` in the same second both
  run. The duplicate answer carries the first run's execution id once it is
  known, and its status once it can be read; it does not repeat the
  workflow's own response, so a sender that retries should sign the retry
  again with a new timestamp. A request whose run could not be queued has
  not run, so its retry runs. The record is kept in the database, so the
  guard holds across server processes, and it is cleared once the timestamp
  could no longer be accepted.
- **A body-only signature has no window.** With the timestamp header empty a
  signed body stays valid for good and two identical bodies both run, since
  nothing tells a replay from a second genuine event. For the same reason
  such an endpoint refuses an empty body: its signature would be the same on
  every request. A request-signing credential accepts one, since its
  signature names one method and address. Use the timestamp whenever the sender can, or make the
  workflow idempotent.
- **A signature is valid on every endpoint that uses the same credential**, so
  give each sender its own.

### Rate limit per caller

The node's *Rate Limit (per caller, per minute)* option caps how often one
caller may call this endpoint: per key when the endpoint uses API keys,
otherwise per client address (the connection's own address; `X-Forwarded-For`
is not trusted). An IPv6 client is counted by its `/64`, the block one
subscriber is usually given, so changing address inside it does not reset the
count. A caller over the limit gets 429 with `Retry-After`.

- On an endpoint with no authentication it is counted first, so a call it
  refuses spends nothing of the workspace's own webhook allowance. An address
  the IP allow-list turns away is not counted.
- On any other endpoint it is counted after authentication. A request with no
  credential, or a bad one, is refused with 401 before it is counted, and is
  held back only by the workspace's own webhook allowance.
- It is counted in the process that serves the request, so with several
  instances behind a load balancer each counts its share. Each process tracks
  up to 2,000 callers per workspace; past that, new callers are let through
  uncounted until idle ones are forgotten, so a flood of addresses can switch
  off this limit for its own workspace and no other. Endpoints without
  authentication and public chats share one such count, endpoints with
  authentication another, so a flood on an open endpoint leaves the protected
  ones limited.
- A key's own *rateLimitPerMinute* applies on top. With
  `ratelimit.store: database` it is shared by every instance, and revoking the
  key deletes its count.

## OpenAPI and docs

Every active endpoint is described in an OpenAPI 3.1 document, built from the
same settings the endpoint enforces, so it cannot drift from what callers
meet:

- each path with its parameters and the node's *Summary*, the body schema and
  the query and path schemas from [Request validation](#request-validation);
- the security a caller needs: `X-API-Key` or a bearer key for endpoint keys,
  HTTP basic, or a bearer JWT;
- the bodies it reads: JSON, URL-encoded forms and multipart forms, and files, as multipart fields or a whole body of format `binary`;
- the `Idempotency-Key` header, where the endpoint uses it;
- the refusals a caller can get: `400` with the failing fields when a schema
  is set, `401` and `403` for credentials, and `429` on every endpoint, since
  the workspace's own limit applies to all of them, with the endpoint's and
  the key's limits named when they are set. Any other refusal is described as
  a problem document under `default`.

A schema the endpoint could not enforce is left out rather than promised, and
so are `$comment` and `$id`, which are notes for whoever maintains the schema.
Header and HMAC authentication are described in words only, so the document
never names the header your workflow checks, or the signature's headers. Two endpoints that share a route but name
its parameters differently are one path, under the first one's names.

The workspace's own copy is at `GET /api/v1/endpoints/openapi.json`. It also
names the workflow and node behind each operation (`x-kilasflow-workflow`).
Like the endpoint list, it is refused to embed sessions and to keys bound to
one workflow.

```bash
curl -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  http://127.0.0.1:8080/api/v1/endpoints/openapi.json
```

### Publishing the reference to callers

An operator can publish the reference for one workspace by setting
`endpoints.publicDocs` in its [tenant settings](/operate/tenants/). The
workspace then also answers, under its own handle and without credentials:

- `GET /endpoints/<handle>/openapi.json`, the document without the
  `x-kilasflow-workflow` names;
- `GET /endpoints/<handle>/docs`, an interactive reference page for it.

The public document leaves out every endpoint with an IP allow-list: those
are meant for known callers, and listing them would tell everyone else where
they are. The document is rebuilt at most every 30 seconds and carries an
`ETag`, so a change to an endpoint can take that long to show.

The reference page renders text your workspace wrote, so it runs sandboxed:
it has no access to the instance's cookies or API, and keeps nothing between
visits.

These paths are not reserved. If the workspace has its own endpoint at `/docs`
or `/openapi.json`, in any method, that endpoint answers instead. While public
docs are off, both paths are the same `404` as any unknown path, so a caller
cannot tell whether a workspace has a reference.

## A REST API from a data table

**Create REST API** on a data table's page makes a workflow that serves the
table as a resource, and opens it in the editor. The same draft comes from
`GET /api/v1/datastores/{id}/endpoint-workflow`; it saves nothing, so you
create it with `POST /api/v1/workflows` and activate it like any other.

| Request | What it does |
| --- | --- |
| `GET /v1/products` | Rows in id order, at most `limit` (1 to 100, default 50) after the id in `after`. Answers `{"items": [...], "next": <id or null>}`; pass `next` as `after` for the following page. `next` is `null` on the last page, even when that page is full. |
| `GET /v1/products/:id` | The row, or `404`. |
| `POST /v1/products` | Inserts the row and answers `201` with it. |
| `PATCH /v1/products/:id` | Changes only the columns the body names and answers `200` with the row, or `404`. |
| `DELETE /v1/products/:id` | `204`, or `404`. |

The path segment comes from the table's name (`Order Lines` serves
`/v1/order-lines`) unless you choose one: 1 to 40 lower-case letters, digits
or hyphens, starting with a letter. `?operations=list,get` makes only those
routes, `version` sets the version segment, and `authentication=none` makes
endpoints anyone can call; the default is **API key**, so callers send one of
the workspace's [endpoint keys](#api-keys).

Every route checks its request before the workflow runs. The body schema is
built from the table's columns: each column is optional and nullable in its
type, anything else is refused, so a caller cannot write `id`, `createdAt` or
`updatedAt`, and a `PATCH` must name at least one column. Each column takes
what the data table stores in it:

| Column type | Body takes |
| --- | --- |
| string | a string |
| number | a number |
| integer | a whole number (`2` or `2.0`, not `2.5`) within ±(2^53−1) |
| decimal | a decimal string such as `"12.50"`, or a number; read back as a string (`"12.5"`), so send a string to keep every digit |
| boolean | `true` or `false` |
| date | `2026-12-31` or an ISO 8601 date-time |
| dateOnly | a calendar day, `2026-12-31` |
| options | one of the column's options |
| json | any JSON value |
| reference | the id of a row in the referenced table, an integer from 1 |
| file | nothing: a file column is written by uploading to it, so the body schema leaves it out |

Ids are integers from 1. A refused request gets the `400` problem document described under
[Request validation](#request-validation).

A write the table refuses answers `409` with a fixed sentence. That is mostly
a value a unique column already holds, but any refused write lands there, such
as a date the calendar does not have (`2026-02-30`) in a date column, a reference
to a row the other table does not hold, or a column renamed after the API was
made. The sentence is fixed because the engine's own message names the node and the column, and a caller does not need either. Not-found and conflict
answers are `application/problem+json` and never repeat the table's name.

The draft is plain nodes (API Endpoint, Data table, Set and Respond to
Webhook), so it is also a worked example: rename the routes, add a filter or
a field, or change what an answer holds. The request schemas are copied into
the API Endpoint nodes when the draft is made and do not follow the table:
after you add, rename or drop a column, edit the body schemas or make the API
again.

## Versions

An endpoint serves its workflow's **published** version. Saving the workflow
in the editor saves a draft, which callers never see: the endpoint keeps
answering from the version that was published, and changes only when you
publish again (**Activate**, or **Publish** in the version panel). Publishing
an older version from the version panel rolls the endpoint back to it at
once. To try a draft before it goes live, run it from the editor, or serve it
on another version segment (`v2`) beside the live `v1` and move callers over
when it is ready.

Each request in the log below names the version that answered it, so after a
publish you can see which callers were still answered by the old one.

## Monitoring

The dashboard's **API** page lists every route the workspace serves and every
route called in the period (the last hour, day or seven days), with:

- the requests it answered, refused ones included (a missing key, a `400`, a
  `429`),
- how many got a `4xx` and how many a `5xx`,
- the median and 95th percentile time to answer,
- when it was last called.

A route nobody called shows as *Not called*; a route that was called but is no
longer served (its workflow was deactivated) stays listed for the period.
Under it are the newest requests, filtered by route and by outcome: when, the
status, the time to answer, the prefix of the endpoint key the caller used, and
a link to the run the request started. A request answered before a run was
queued, such as a `401` or a `429`, has no run.

The same figures are `GET /api/v1/endpoints/stats?window=1h|24h|7d` and
`GET /api/v1/endpoints/requests` (filters `method`, `pattern`,
`outcome=success|clientError|serverError`; pass an answer's `next` as `before`
for the next page), and the SDK's
`getEndpointStats()` and `listEndpointRequests()`. In the first, `missing` is the
number of requests of the window that could not be logged. In the second, `gaps`
holds the same for the page's stretch of time: `from`, `to` and `requests`. Both
count every route, whichever filter is set, and are `0` and empty as a rule.

What is recorded, and what is not:

- **No body, header, query string or path value is kept.** A request is
  logged under the route it matched (`/v1/users/:id`), never the path the
  caller sent (`/v1/users/42`), so the log cannot leak what callers send.
- A path no route matches, a method a route does not answer, and a CORS
  preflight are not logged: they belong to no workflow, and logging them would
  let anyone fill the log.
- A caller that hangs up before the answer is logged with status `499`.
- `HEAD` is its own row, beside the `GET` route that answers it.
- Requests are kept for **seven days**, then deleted by an hourly sweep.
- The log is written off the request path, in batches, about a second after the
  answer. Requests wait in memory while the database is busy or away for a
  moment, so a short stop loses none.
- When the database stays behind, that memory fills up (131,072 requests, some
  30 MB, of which one workspace may hold a quarter). Further requests are then
  answered as usual but not logged. The page says how many, above the figures of
  the period and in the list at the place they are missing from. The quarter
  keeps a flood of calls to one workspace's URLs (anyone can call them, and
  refused calls are logged too) from pushing other workspaces' requests out.
- Requests answered while the server shuts down are still written, for up to
  four seconds after `server.shutdown_timeout`; what that is too short for is
  counted as missing. A request still being answered when the shutdown time is
  over is neither in the log nor counted.
- A crash loses what was not written yet: about the last second of the log, and
  more when the log is behind. That is not counted either. The runs themselves
  are not affected.
- With more than 20,000 requests in the period, the latency figures come from
  the newest 20,000 and the page says so; the counts are of every logged request.
- Deleting a workspace deletes its log. A request still being answered at
  that moment may be logged just after; it is deleted by the sweep with the
  rest of that day.

## Embedding

An embed session sees the endpoints of the workflows it may open through each
workflow's address list. The workspace-wide list at `GET /api/v1/endpoints` and its OpenAPI document at
`GET /api/v1/endpoints/openapi.json` are refused to embed sessions and to keys bound to one workflow, because it names
workflows they cannot see. The request log, `GET /api/v1/endpoints/stats` and
`GET /api/v1/endpoints/requests`, is refused to them for the same reason.

A datastore session with `datastore:read` may read its own table's REST API
draft, and no other table's; creating the workflow is a workflow write, which a
datastore session cannot make.

Endpoint keys are the workspace's, not a workflow's, so
`/api/v1/endpoint-keys` is refused to embed sessions and to workflow-bound keys
too. A scoped management key with read access may list them, but minting and
revoking take the workspace's unscoped key or a signed-in user: a new endpoint
key never expires, so an agent's short-lived key must not be able to leave one
behind.
