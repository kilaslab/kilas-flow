---
title: Start a workflow
description: The ways your backend can start a workflow, and how to retry without starting it twice.
---

Your backend can start a workflow with an event, a webhook, an API endpoint, a tool
call or the run API. Start with events: you publish once, and every workflow that
listens starts.

| You want to | Use | Version that runs | The call needs |
| --- | --- | --- | --- |
| Start every workflow that listens for something | [`POST /api/v1/events`](#publish-a-host-event) | active | the tenant's API key |
| Let a sender that isn't your backend start one | [`POST /webhook/{route}`](#call-a-webhook) | active | what the trigger checks, or nothing |
| Offer a workflow as an HTTP API at a path you choose | [`/endpoints/{handle}/v1/…`](/concepts/api-endpoints/) | active | an endpoint key, a signature, a token, or nothing |
| Let your AI agent call one and use the answer | [`POST /api/v1/tools/{name}/call`](/guides/agent-tools/) | active | the tenant's key, or a scoped key with `workflow:run` |
| Run a test or a one-off job | [`POST /api/v1/workflows/{id}/run`](#run-a-workflow-by-id) | latest saved, active or not | the tenant's key, or a scoped key with `workflow:run` |

A tool call and an API endpoint wait for the workflow's answer. A webhook
[can](#what-the-caller-gets-back). The others answer before the work is done, so
your backend [gets the results](/guides/get-notified/) another way.

A workflow can also start by itself, on a schedule or when an app has something new.
[Which trigger to use](/concepts/webhooks/#which-trigger-to-use) lists every trigger.

## Publish a host event

A host event says that something happened in your product: a message arrived, a
booking was made.

```sh
curl -X POST "$KILASFLOW_URL/api/v1/events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: message:m-1" \
  -d '{"eventId":"m-1","type":"message.received","payload":{"text":"hi"}}'
```

Or with the [SDK](/guides/sdk/):

```ts
const outcome = await client.publishEvent(
  { eventId: message.id, type: 'message.received', payload: message },
  { idempotencyKey: `message:${message.id}` }
);
```

Only `type` is required. `eventId`, `occurredAt`, `payload` and `customData` are optional.
`customData` labels the runs the event starts, such as `{"customer":"Sari"}`, so that the
[run history](/concepts/execution-model/#custom-execution-data) says who each one was about.
The workflow does not see it.

Publishing takes the tenant's full API key: embed sessions and scoped keys are refused.

The answer is `202`, also when no workflow listens for the event:

```json
{
  "matched": [{ "workflowId": "wf_…", "executionId": "exec_…" }],
  "filtered": []
}
```

`matched` has an entry for each run that started. `filtered` lists the workflows that
listen but did not run, each with a `reason`:

| `reason` | Why it did not run |
| --- | --- |
| `duplicate` | This workflow already got the event. `executionId` is that run. |
| `filter` | The trigger's own conditions refused it. `detail` says more. |
| `inactive` | The workflow was switched off at that moment. |

An entry also has the workflow's `metadata`, if you [set
any](/guides/embedding/#put-your-own-labels-on-a-workflow).

### Subscribe a workflow to the event

Start the workflow with the **Host Event** trigger and activate it. `events` lists the
types it starts for:

```json
{
  "id": "trigger",
  "name": "Host Event",
  "type": "kilasflow.hostEvent",
  "typeVersion": 1,
  "position": { "x": 0, "y": 0 },
  "parameters": { "events": ["message.received"] }
}
```

The next node reads the event as `{{ $json.type }}` and `{{ $json.payload }}`, beside
`occurredAt` and `eventId`.

To start for only some of these events, set **Only run when** (`triggerFilter`), for
example on `{{ $json.payload.channel }}`. See [trigger
filters](/concepts/webhooks/#trigger-filters).

The editor's picker offers only event types that a node pack on the server declares. A
workflow saved through the API can name any type. To give your users a list of your
events under your product's name, make [a trigger for your own
product](/guides/node-authoring/#a-trigger-for-your-own-product).

### Publish only what someone listens for

An event that nobody listens for costs a request and sends your customer's data for
nothing. Ask which types have a listener, and publish only those:

```ts
const types = await client.listEventSubscriptions(); // ['message.received']
```

Over HTTP, `GET /api/v1/events/subscriptions` answers `{"types": ["message.received"]}`
to the same key. The list changes when a workflow is activated, deactivated or deleted.
If you cache it, a newly activated workflow misses events until your cache expires.

### Retry a publish

Use one stable id of your own, such as the message id, for both the `Idempotency-Key`
and the `eventId`. Never make a new one for each attempt.

- The same `Idempotency-Key` gets the first answer back and starts nothing. See
  [Idempotent requests](/guides/idempotency/). Without the header, the `eventId` is the
  key.
- The same `eventId` reaches each workflow once within five minutes, even under
  different keys.
- A `503` with `Retry-After` means that the server's database was away. Some workflows may
  have started. Send the same request again after that many seconds, and the others start too.
  Without an `eventId` or an `Idempotency-Key`, those that had started run a second time.

## Call a webhook

A workflow with a Webhook trigger has its own address. Read it from the API, before or
after you activate the workflow:

```sh
curl "$KILASFLOW_URL/api/v1/workflows/$WORKFLOW_ID/webhooks" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
# [{"nodeId":"hook","method":"POST","path":"order-lookup","url":"/webhook/2fca2844…"}]
```

Put your server's address in front of `url`. The route never changes.

```sh
curl -X POST "$KILASFLOW_URL/webhook/$ROUTE" \
  -H "Content-Type: application/json" \
  -H "X-Reference-Key: $WEBHOOK_SECRET" \
  -d '{"email":"ada@example.com","plan":"trial"}'
```

:::caution[Anyone with the address can call it]
Set the trigger's authentication to basic auth, a fixed header or a JWT, each with a
[stored credential](/guides/embedding/#create-a-workflow-with-a-protected-webhook). A
call that fails the check answers `401` and starts nothing. With `webhook.require_auth`
the server refuses every trigger that has no check.
:::

For an HMAC signature or a key per caller, use an [API
endpoint](/concepts/api-endpoints/). To sign events from your own product, see [Events
from your app](/guides/app-events/).

### What the caller gets back

The trigger's `responseMode` decides:

| `responseMode` | Answer |
| --- | --- |
| `immediate` (default) | `{"message":"Workflow was started"}`, without the run's id |
| `lastNode` | the last node's data, after the run ends |
| `responseNode` | what a Respond to Webhook node sends, while the workflow goes on |

To answer at once and follow the run later, use `responseNode` and answer with
`$execution.id`. Connect these two nodes, and put the real work after the second:

```json
{
  "id": "hook",
  "name": "Signup",
  "type": "kilasflow.webhook",
  "typeVersion": 1,
  "position": { "x": 0, "y": 0 },
  "parameters": {
    "path": "signup",
    "httpMethod": "POST",
    "authentication": "none",
    "responseMode": "responseNode"
  }
}
```

```json
{
  "id": "accepted",
  "name": "Accepted",
  "type": "kilasflow.respondToWebhook",
  "typeVersion": 1,
  "position": { "x": 240, "y": 0 },
  "parameters": {
    "respondWith": "json",
    "responseCode": 202,
    "responseBodyJSON": { "mode": "expression", "value": "{{ { executionId: $execution.id } }}" }
  }
}
```

The caller gets `202 {"executionId":"exec_…"}`. Change `authentication` from `none`
before you use this for real.

### Webhook limits

| Limit | Default | Past it |
| --- | --- | --- |
| `webhook.max_body_bytes` | 1 MiB | `413` |
| `webhook.max_upload_bytes`, for a request with [files](/concepts/api-endpoints/#files) | 32 MiB | `413` |
| `webhook.response_timeout` | 30 seconds | `504` to a waiting caller. The run goes on. |
| `ratelimit.webhook_per_minute` | 600 for each tenant | `429` with `Retry-After`. Nothing ran. |

A `503` means that the server is shutting down. With `Retry-After`, it accepted
nothing, so send the call again. Without it, the run may have started, so check the run
before you send again.

A webhook does not read `Idempotency-Key`. Name a header in the trigger's
`deliveryIdHeader` instead, and a repeat within five minutes [starts
nothing](/guides/app-events/#retries-and-the-delivery-id-header).

## Run a workflow by id

```sh
curl -X POST "$KILASFLOW_URL/api/v1/workflows/$WORKFLOW_ID/run" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 7a1c9f0e-2f5b-4c3d-9e10-4b2f8d6a1c33" \
  -d '{"input":{"customerId":"c_42"}}'
```

```ts
const { id: executionId } = await client.runWorkflow(workflowId, { customerId: 'c_42' }, { idempotencyKey });
```

The answer is `202` with the new run and its `id`. This call runs the latest saved
version, even one that is not live, so use an event or a webhook for production traffic.

| Field | Meaning |
| --- | --- |
| `input` | A JSON object, which the trigger passes on. With a list or a plain value the run fails, after a `202`. |
| `workflowVersionId` | The version to run |
| `triggerNodeId` | The trigger to start from. Without it, the run starts from every trigger. |
| `test` | `true` marks a [test run](/guides/test-runs/) |

For a job runner, make a [key bound to this one
workflow](/operate/tenants/#scoped-api-keys) with `workflow:run`. It can start the
workflow, retry its runs and read both. Every other workflow answers `404`.

Each tenant may start `ratelimit.run_per_minute` runs, 120 by default. Past that the
answer is `429` with `Retry-After`. Continuing a run that waits does not count.

## Limits for each tenant

You can give one customer other numbers in its [tenant
settings](/operate/tenants/#tenant-settings). If you run more than one server process,
set `ratelimit.store: database`, or each process counts for itself.

## When the server dies during a run

An idempotency key protects the request, not the run. If a worker dies, the run starts
again from its first step, and a step can repeat what it did. Make those calls
[safe to repeat](/guides/idempotency/#what-is-not-guaranteed) at the receiving end too.
