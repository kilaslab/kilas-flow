---
title: Usage
description: "Metered executions, run time, node runs, and model tokens per tenant, for billing and quotas. Generated from the live OpenAPI document."
sidebar:
  order: 7
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Metered executions, run time, node runs, and model tokens per tenant, for billing and quotas.

## Get the workspace's usage (`get-usage`)

`GET /api/v1/usage`

Returns the caller's tenant's executions, node runs, run time, model calls and tokens over a range of UTC days, for showing a customer what they used or checking a quota. Every execution is metered once, in the same transaction that ends it, into a ledger kept apart from the executions: retention, deleting a run or deleting a workflow never changes what was metered. A day is the UTC date the execution ended on. Model calls and tokens are read from the call logs of the execution's AI nodes; a provider that reports no usage adds calls with zero tokens. Runs still queued, running or waiting are not in the ledger yet.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `from` | query | no | string | First UTC day, inclusive (YYYY-MM-DD). Defaults to the first day of the current month. |
| `to` | query | no | string | Last UTC day, inclusive (YYYY-MM-DD). Defaults to today. At most 400 days after from. |
| `granularity` | query | no | string | Group by UTC day, by UTC month, or into one total |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `UsageResource` |
| `default` | Error | `application/problem+json` |

Fields of the `UsageResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `executions` | yes | `array or null` | Executions by period, trigger and final status, ordered by period, then trigger, then status |
| `from` | yes | `string` | First day of the range, inclusive, as a UTC date |
| `granularity` | yes | `string` | How the rows are grouped |
| `models` | yes | `array or null` | Model calls by period and model name, ordered by period, then model |
| `to` | yes | `string` | Last day of the range, inclusive, as a UTC date |
| `totals` | yes | `UsageTotals` | The whole range summed |
| `totals.cancelled` | yes | `integer` | — |
| `totals.completionTokens` | yes | `integer` | — |
| `totals.durationMs` | yes | `integer` | Wall time of those executions, from queueing to their end, in milliseconds |
| `totals.executions` | yes | `integer` | Executions that ended in the range, in any final status |
| `totals.failed` | yes | `integer` | — |
| `totals.modelCalls` | yes | `integer` | — |
| `totals.nodeRuns` | yes | `integer` | Node runs those executions recorded |
| `totals.promptTokens` | yes | `integer` | — |
| `totals.succeeded` | yes | `integer` | — |
| `totals.totalTokens` | yes | `integer` | — |

Response (skeleton — every field, placeholder values):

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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/usage" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot read usage.”
