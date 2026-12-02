---
title: Overview
description: "One tenant’s counts in one request: workflows, schedules, credentials, and the last day of executions. Generated from the live OpenAPI document."
sidebar:
  order: 6
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

One tenant’s counts in one request: workflows, schedules, credentials, and the last day of executions.

## Get the workspace overview (`get-overview`)

`GET /api/v1/overview`

Returns the tenant's counts in one request: workflows and schedules with how many are active, credentials, and the executions that started in the last 24 hours by outcome, with the five newest failures. The counts are aggregates over the caller's tenant only. The execution figures cover a fixed window so the request costs the same however long the instance has been running.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `OverviewResource` |
| `default` | Error | `application/problem+json` |

Fields of the `OverviewResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `credentials` | yes | `OverviewCount` | — |
| `credentials.total` | yes | `integer` | — |
| `executions` | yes | `OverviewExecutions` | — |
| `executions.cancelled` | yes | `integer` | — |
| `executions.failed` | yes | `integer` | — |
| `executions.recentFailures` | yes | `array or null` | The newest failed executions of the window, newest first, at most five |
| `executions.running` | yes | `integer` | Queued, running or cancelling: not finished yet |
| `executions.since` | yes | `string` | Start of the window: executions that started at or after this instant are counted |
| `executions.succeeded` | yes | `integer` | — |
| `executions.total` | yes | `integer` | Every execution that started in the window, in any status |
| `executions.waiting` | yes | `integer` | Paused on a wait, an approval or a form |
| `executions.windowHours` | yes | `integer` | Length of the window in hours |
| `schedules` | yes | `OverviewActiveCount` | — |
| `schedules.active` | yes | `integer` | How many of them are active |
| `schedules.total` | yes | `integer` | — |
| `workflows` | yes | `OverviewActiveCount` | — |
| `workflows.active` | yes | `integer` | How many of them are active |
| `workflows.total` | yes | `integer` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "credentials": {
    "total": 0
  },
  "executions": {
    "cancelled": 0,
    "failed": 0,
    "recentFailures": [
      {
        "finishedAt": "2026-01-02T15:04:05Z",
        "id": "string",
        "startedAt": "2026-01-02T15:04:05Z",
        "trigger": "string",
        "workflowId": "string",
        "workflowName": "string"
      }
    ],
    "running": 0,
    "since": "2026-01-02T15:04:05Z",
    "succeeded": 0,
    "total": 0,
    "waiting": 0,
    "windowHours": 0
  },
  "schedules": {
    "active": 0,
    "total": 0
  },
  "workflows": {
    "active": 0,
    "total": 0
  }
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/overview" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot read the workspace overview.”
