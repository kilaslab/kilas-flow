---
title: Host events
description: "Publish an event from your app, and every active workflow that listens for it runs."
sidebar:
  order: 11
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Publish a host event

`POST /api/v1/events` (`publish-event`)

Publishes one event and queues an execution for every active workflow whose event trigger lists the event's type, running each workflow's active revision.

This is the recommended host → workflow path: one request reaches every listening workflow, where a webhook route is per workflow and POST /workflows/{id}/run runs the latest revision and ignores activation. The response names what ran. An event nobody listens for is accepted and matches nothing. Send Idempotency-Key to make a retry safe; without one, an eventId in the body is the idempotency key, and deduplicates per workflow either way. Refused with 429 and `monthly_execution_limit_reached` (with `limit`, `used` and `resetsAt` beside the code, and without a Retry-After) when the tenant has used its limits.maxExecutionsPerMonth; nothing is started then.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"type":"order.created","payload":{"orderId":42}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `Idempotency-Key` | header | string | Makes a retry safe. See [Idempotent requests](/guides/idempotency/). |

| Body field | Type | Description |
| --- | --- | --- |
| `customData` | object | Labels for each run this event starts, such as the customer it is about: at most 10, with keys of 1 to 50 characters from A-Z, a-z, 0-9 and _, and values cut to 255 characters. They are the run's customData: the run history shows them and GET /executions filters by them. The workflow does not see them. Absent when there is nothing to say. |
| `eventId` | string | The host's own identifier for this event. When Idempotency-Key is absent it is the idempotency key, and it deduplicates per workflow either way: publishing the same eventId again reaches each workflow once within a five-minute window. |
| `occurredAt` | string | When the event happened on the host's clock. Absent means the server stamps the publish time. |
| `payload` | any | The event's body, carried through to each workflow as the trigger item's payload. |
| `type` | string, required | The event type, exactly as triggers subscribe to it. |

**Answers** `202`:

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

| Field | Description |
| --- | --- |
| `filtered` | Workflows that were considered and did not run, with the reason. |
| `matched` | One entry per workflow that queued an execution. |

## List the event types workflows listen for

`GET /api/v1/events/subscriptions` (`list-event-subscriptions`)

Lists the event types at least one active workflow of the workspace listens for.

A host that raises many events, or whose events carry its customers' data, can keep this list for a short while and publish only what is on it. A type that is not listed would match nothing. A trigger filter can still drop an event of a listed type.

```sh
curl "$KILASFLOW_HOST/api/v1/events/subscriptions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "types": [
    "string"
  ]
}
```

| Field | Description |
| --- | --- |
| `types` | The event types with at least one listening workflow, each once, in alphabetical order. |
