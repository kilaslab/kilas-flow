---
title: Tools
description: "Workflows as tools of the host's own AI agent: list what active workflows publish with a Tool Trigger, and call one by name. Generated from the live OpenAPI document."
sidebar:
  order: 12
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Workflows as tools of the host's own AI agent: list what active workflows publish with a Tool Trigger, and call one by name.

## List the tools the workspace's workflows publish (`list-tools`)

`GET /api/v1/tools`

Returns one entry for every Tool Trigger of an active workflow: the name to call, when to use it, and the JSON Schema of its input. The three are what a model API takes as a tool definition, so a host can offer them to its own agent as they are.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ToolListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ToolListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `tools` | yes | `array or null` | The published tools, by name. |

Response (skeleton — every field, placeholder values):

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

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/tools" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot use the workspace's tools.”

## Call a tool (`call-tool`)

`POST /api/v1/tools/{name}/call`

Runs the active revision of the workflow that publishes the tool and waits for its answer. Body.input is what the agent filled in, checked against the tool's schema before anything runs; a mismatch is refused with 422 and one error per field, under body.input. Body.context is what the host itself knows about the call, such as who the agent is talking to: the workflow reads it apart from the input, so it can trust one and not the other. The answer is the body of the first Respond to Webhook node that ran; a workflow that ends without one succeeds with no result. A call that has no answer within webhook.response_timeout, or 25 seconds if that is longer, is answered 202 with status running, and its workflow goes on. Send Idempotency-Key to make a retry safe: the same key never runs the workflow twice, and sending it again waits for the first call's answer. A repeat whose run is no longer kept is answered 410. 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The tool's name, as listed. |
| `Idempotency-Key` | header | no | string | 1-255 printable ASCII characters. A retry carrying the same key and the same request never runs the workflow again: it waits for the first call's answer, and is marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency. |

Request body: `application/json` — `CallToolInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `context` | no | `object` | What the host knows about the call and the agent did not choose, such as the customer it is talking to. Not checked; the workflow reads it as $json.context. |
| `input` | no | `object` | What the agent filled in, matching the tool's inputSchema. The workflow reads it as $json.input. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ToolCallResource` |
| `202` | The workflow was started and has not answered yet. |  |

Fields of the `ToolCallResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `error` | no | `string` | Set when the call failed. It is safe to show the agent and does not say what failed: the execution does. |
| `executionId` | yes | `string` | The run behind the call. |
| `result` | no |  | The workflow's answer: any JSON value, or text when a Respond to Webhook node answered with text. Absent when no Respond to Webhook node answered. |
| `status` | yes | `string` | succeeded with the result; failed when the workflow failed or was cancelled before it answered; running when it has not answered yet. |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

```json
{
  "error": "string",
  "executionId": "string",
  "result": null,
  "status": "succeeded"
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tools/{name}/call" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

Embed: Deny — `403` “This embed session cannot use the workspace's tools.”
