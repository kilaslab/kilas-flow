---
title: Usage
description: "Executions, run time, node runs and model tokens of a tenant, for billing and quotas."
sidebar:
  order: 7
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Get the workspace's usage

`GET /api/v1/usage` (`get-usage`)

Returns the caller's tenant's executions, node runs, run time, model calls and tokens over a range of UTC days, for showing a customer what they used or checking a quota.

Every execution is metered once, in the same transaction that ends it, into a ledger kept apart from the executions: retention, deleting a run or deleting a workflow never changes what was metered. A day is the UTC date the execution ended on. Model calls and tokens are read from the call logs of the execution's AI nodes; a provider that reports no usage adds calls with zero tokens. Runs still queued, running or waiting are not in the ledger yet.

```sh
curl "$KILASFLOW_HOST/api/v1/usage" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `from` | query | string | First UTC day, inclusive (YYYY-MM-DD). Defaults to the first day of the current month. |
| `to` | query | string | Last UTC day, inclusive (YYYY-MM-DD). Defaults to today. At most 400 days after from. |
| `granularity` | query | string | Group by UTC day, by UTC month, or into one total. One of `day`, `month` or `total`. |

**Answers** `200`:

```json
{
  "executions": [
    {
      "durationMs": 0,
      "executions": 0,
      "nodeRuns": 0,
      "period": "string",
      "status": "string",
      "trigger": "string"
    }
  ],
  "from": "string",
  "granularity": "day",
  "models": [
    {
      "calls": 0,
      "completionTokens": 0,
      "model": "string",
      "period": "string",
      "promptTokens": 0,
      "totalTokens": 0
    }
  ],
  "monthlyLimit": {
    "limit": 0,
    "reached": false,
    "resetsAt": "2026-01-02T15:04:05Z",
    "used": 0
  },
  "to": "string",
  "totals": {
    "cancelled": 0,
    "completionTokens": 0,
    "durationMs": 0,
    "executions": 0,
    "failed": 0,
    "modelCalls": 0,
    "nodeRuns": 0,
    "promptTokens": 0,
    "succeeded": 0,
    "totalTokens": 0
  }
}
```

Can be missing: `monthlyLimit`.

| Field | Description |
| --- | --- |
| `executions` | Executions by period, trigger and final status, ordered by period, then trigger, then status. |
| `from` | First day of the range, inclusive, as a UTC date. |
| `granularity` | How the rows are grouped. One of `day`, `month` or `total`. |
| `models` | Model calls by period and model name, ordered by period, then model. |
| `monthlyLimit` | How much of limits.maxExecutionsPerMonth the tenant has used in the current UTC month, whatever range was asked for. Absent for a tenant without that limit. |
| `monthlyLimit.limit` | Runs the tenant may have in a UTC month. |
| `monthlyLimit.reached` | True while the tenant's workflows start no runs by themselves. |
| `monthlyLimit.resetsAt` | When the next month begins. |
| `monthlyLimit.used` | Runs of this month: those that ended in it, and those that began in it and have not ended. Every trigger counts but manual and subworkflow. |
| `to` | Last day of the range, inclusive, as a UTC date. |
| `totals` | The whole range summed. |
| `totals.durationMs` | Wall time of those executions, from queueing to their end, in milliseconds. |
| `totals.executions` | Executions that ended in the range, in any final status. |
| `totals.nodeRuns` | Node runs those executions recorded. |
