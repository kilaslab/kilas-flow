---
title: Host events
description: "The recommended host → workflow path: publish one event, every active workflow listening for it runs. Generated from the live OpenAPI document."
sidebar:
  order: 11
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

The recommended host → workflow path: publish one event, every active workflow listening for it runs.

## Publish a host event (`publish-event`)

`POST /api/v1/events`

Publishes one event and queues an execution for every active workflow whose event trigger lists the event's type, running each workflow's active revision. This is the recommended host → workflow path: one request reaches every listening workflow, where a webhook route is per workflow and POST /workflows/{id}/run runs the latest revision and ignores activation. The response names what ran. An event nobody listens for is accepted and matches nothing. Send Idempotency-Key to make a retry safe; without one, an eventId in the body is the idempotency key, and deduplicates per workflow either way. 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `Idempotency-Key` | header | no | string | 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means the body's eventId is used, when there is one. |

Request body: `application/json` — `PublishEventInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `eventId` | no | `string` | The host's own identifier for this event. When Idempotency-Key is absent it is the idempotency key, and it deduplicates per workflow either way: publishing the same eventId again reaches each workflow once within a five-minute window. |
| `occurredAt` | no | `string` | When the event happened on the host's clock. Absent means the server stamps the publish time. |
| `payload` | no |  | The event's body, carried through to each workflow as the trigger item's payload. |
| `type` | yes | `string` | The event type, exactly as triggers subscribe to it. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `202` | Accepted | `application/json` — `PublishEventResult` |
| `default` | Error | `application/problem+json` |

Fields of the `PublishEventResult` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `filtered` | yes | `array or null` | Workflows that were considered and did not run, with the reason. |
| `matched` | yes | `array or null` | One entry per workflow that queued an execution. |

Request (minimal — required fields only):

```json
{
  "type": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "filtered": [
    {
      "detail": "string",
      "executionId": "string",
      "metadata": {},
      "reason": "duplicate",
      "workflowId": "string"
    }
  ],
  "matched": [
    {
      "executionId": "string",
      "metadata": {},
      "workflowId": "string"
    }
  ]
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"type":"string"}'
```

Embed: Deny — `403` “This embed session cannot use this endpoint.”

## List the event types workflows listen for (`list-event-subscriptions`)

`GET /api/v1/events/subscriptions`

Lists the event types at least one active workflow of the workspace listens for. A host that raises many events, or whose events carry its customers' data, can keep this list for a short while and publish only what is on it. A type that is not listed would match nothing. A trigger filter can still drop an event of a listed type.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `EventSubscriptionsResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EventSubscriptionsResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `types` | yes | `array of string` | The event types with at least one listening workflow, each once, in alphabetical order. |

Response (skeleton — every field, placeholder values):

```json
{
  "types": [
    "string"
  ]
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/events/subscriptions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot use this endpoint.”
