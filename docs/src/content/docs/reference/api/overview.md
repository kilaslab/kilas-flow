---
title: Overview
description: "The counts of a tenant in one request: workflows, schedules, credentials and the last day of executions."
sidebar:
  order: 6
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Get the workspace overview

`GET /api/v1/overview` (`get-overview`)

Returns the tenant's counts in one request: workflows and schedules with how many are active, credentials, and the executions that started in the last 24 hours by outcome, with the five newest failures.

The counts are aggregates over the caller's tenant only. The execution figures cover a fixed window so the request costs the same however long the instance has been running.

```sh
curl "$KILASFLOW_HOST/api/v1/overview" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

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
        "error": "string",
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

| Field | Description |
| --- | --- |
| `executions.recentFailures` | The newest failed executions of the window, newest first, at most five. |
| `executions.running` | Queued, running or cancelling: not finished yet. |
| `executions.since` | Start of the window: executions that started at or after this instant are counted. |
| `executions.total` | Every execution that started in the window, in any status. |
| `executions.waiting` | Paused on a wait, an approval or a form. |
| `executions.windowHours` | Length of the window in hours. |
| `schedules.active` | How many of them are active. |
| `workflows.active` | How many of them are active. |
