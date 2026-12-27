---
title: Tools
description: "List the workflows that your own AI agent can use as tools, and call one by name."
sidebar:
  order: 12
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List the tools the workspace's workflows publish

`GET /api/v1/tools` (`list-tools`)

Returns one entry for every Tool Trigger of an active workflow: the name to call, when to use it, and the JSON Schema of its input. The three are what a model API takes as a tool definition, so a host can offer them to its own agent as they are.

```sh
curl "$KILASFLOW_HOST/api/v1/tools" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "tools": [
    {
      "description": "string",
      "inputSchema": {},
      "metadata": {},
      "name": "string",
      "nodeId": "string",
      "workflowId": "string",
      "workflowName": "string"
    }
  ]
}
```

| Field | Description |
| --- | --- |
| `tools` | The published tools, by name. |

## Call a tool

`POST /api/v1/tools/{name}/call` (`call-tool`)

Runs the active revision of the workflow that publishes the tool and waits for its answer.

Body.input is what the agent filled in, checked against the tool's schema before anything runs; a mismatch is refused with 422 and one error per field, under body.input. Body.context is what the host itself knows about the call, such as who the agent is talking to: the workflow reads it apart from the input, so it can trust one and not the other. The answer is the body of the first Respond to Webhook node that ran; a workflow that ends without one succeeds with no result. A call that has no answer within webhook.response_timeout, or 25 seconds if that is longer, is answered 202 with status running, and its workflow goes on. Send Idempotency-Key to make a retry safe: the same key never runs the workflow twice, and sending it again waits for the first call's answer. A repeat whose run is no longer kept is answered 410. Refused with 429 and `monthly_execution_limit_reached` (with `limit`, `used` and `resetsAt` beside the code, and without a Retry-After) when the tenant has used its limits.maxExecutionsPerMonth; nothing is started then.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tools/{name}/call" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"input":{"orderId":42}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `name` | path | string, required | The tool's name, as listed. |
| `Idempotency-Key` | header | string | Makes a retry safe. See [Idempotent requests](/guides/idempotency/). |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `context` | object | What the host knows about the call and the agent did not choose, such as the customer it is talking to. Not checked; the workflow reads it as $json.context. |
| `customData` | object | Labels for the run this call starts, such as the customer it is about: at most 10, with keys of 1 to 50 characters from A-Z, a-z, 0-9 and _, and values cut to 255 characters. They are the run's customData: the run history shows them and GET /executions filters by them. The workflow does not see them. Absent when there is nothing to say. |
| `input` | object | What the agent filled in, matching the tool's inputSchema. The workflow reads it as $json.input. |

**Answers** `200`:

```json
{
  "error": "string",
  "executionId": "string",
  "result": null,
  "status": "succeeded"
}
```

Can be missing: `error`, `result`.

| Field | Description |
| --- | --- |
| `error` | Set when the call failed. It is safe to show the agent and does not say what failed: the execution does. |
| `executionId` | The run behind the call. |
| `result` | The workflow's answer: any JSON value, or text when a Respond to Webhook node answered with text. Absent when no Respond to Webhook node answered. |
| `status` | succeeded with the result; failed when the workflow failed or was cancelled before it answered; running when it has not answered yet. One of `succeeded`, `failed` or `running`. |

**Answers** `202`. The workflow was started and has not answered yet.
