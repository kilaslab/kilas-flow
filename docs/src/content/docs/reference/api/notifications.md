---
title: Notifications
description: "The log of the notifications sent to a tenant."
sidebar:
  order: 10
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List notification deliveries

`GET /api/v1/notifications/deliveries` (`list-notification-deliveries`)

Returns the newest outbound notification events of the caller's tenant with their delivery state: attempts made, the last response status and error, and when the next attempt is due. Events are kept for notifications.retention.

```sh
curl "$KILASFLOW_HOST/api/v1/notifications/deliveries" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `status` | query | string | Only events in this state. One of `pending`, `delivered` or `dead`. |
| `limit` | query | integer | Maximum events to return (default 50). |

**Answers** `200`:

```json
[
  {
    "attempts": 0,
    "createdAt": "2026-01-02T15:04:05Z",
    "deliveredAt": "2026-01-02T15:04:05Z",
    "endpoint": "string",
    "id": "string",
    "lastError": "string",
    "lastStatusCode": 0,
    "nextAttemptAt": "2026-01-02T15:04:05Z",
    "payload": null,
    "status": "pending",
    "subjectId": "string",
    "type": "string",
    "updatedAt": "2026-01-02T15:04:05Z"
  }
]
```

Can be missing: `deliveredAt`, `lastError`, `lastStatusCode`, `nextAttemptAt`, `subjectId`.

| Field | Description |
| --- | --- |
| `attempts` | Attempts made so far. |
| `endpoint` | Scheme and host of where the event is sent, as it was when the event was written; the path and query are withheld. |
| `id` | Stable event id, sent as the webhook-id header on every attempt. |
| `lastError` | Why the last attempt failed. |
| `lastStatusCode` | HTTP status of the last attempt; absent when no response arrived. |
| `nextAttemptAt` | When the next attempt is due; absent once delivered or dead. |
| `payload` | The exact body every attempt sends. |
| `status` | pending until a 2xx, delivered after one, dead once its attempts ran out. One of `pending`, `delivered` or `dead`. |
| `subjectId` | The execution or workflow the event is about. |
| `type` | Event type, such as execution.failed. |
