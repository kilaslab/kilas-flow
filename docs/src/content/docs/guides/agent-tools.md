---
title: Workflows as tools of your AI agent
description: Let the AI agent in your product run a workflow with fixed steps. The Tool Trigger, the two API calls behind it, and how to keep what the model says apart from what your backend knows.
---

Your product may have an AI agent of its own. Some of what it does should not be
left to a model: a registration that has to ask for five things and save them, a
status that has to come from a table. Build that part as a workflow, start it
with a **Tool Trigger**, and your agent can call it like any other tool.

The two sides stay apart. Your customer edits the workflow in the embedded
editor. Your backend asks KilasFlow what tools there are and calls the one the
model picked.

## Publish a workflow as a tool

Add a **Tool Trigger** (`kilasflow.toolTrigger`) and fill in three things:

- **Tool Name**, such as `check_order_status`: small letters, numbers and
  underscores, starting with a letter. The model calls it by this name, so it is unique in the workspace: activating a second workflow with the same
  name answers `409`.
- **When to Use It**. The model decides from this text, so say both what the
  tool does and when it applies.
- **Inputs**. Each has a name, a type (text, number, whole number, yes or no),
  whether it is required, a description, and the choices it is limited to, if
  any.

```json
{
  "id": "tool",
  "name": "Tool Trigger",
  "type": "kilasflow.toolTrigger",
  "typeVersion": 1,
  "position": { "x": 0, "y": 0 },
  "parameters": {
    "name": "check_order_status",
    "description": "Looks up a repair by its receipt number. Use it when the customer asks if their item is ready.",
    "inputs": {
      "values": [
        { "name": "receipt", "type": "string", "required": true, "description": "The number on the receipt, such as SRV-0012" }
      ]
    }
  }
}
```

The workflow answers with a **Respond to Webhook** node: the first one that runs
is the answer, and the rest of the workflow goes on behind it. Only its body
counts; a status code or header it sets is not passed on. A workflow that ends
without reaching one succeeds with no result. Nothing else it looked up or
produced is handed to the model, so a branch such as "not this customer's order"
needs a Respond node of its own to say so.

The tool exists while the workflow is active. Deactivating the workflow removes
it from the list in the same moment.

## Offer the tools to your model

```sh
curl "$KILASFLOW_URL/api/v1/tools" -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```json
{
  "tools": [
    {
      "name": "check_order_status",
      "description": "Looks up a repair by its receipt number. Use it when the customer asks if their item is ready.",
      "inputSchema": {
        "type": "object",
        "properties": { "receipt": { "type": "string", "description": "The number on the receipt, such as SRV-0012" } },
        "required": ["receipt"],
        "additionalProperties": false
      },
      "workflowId": "wf_…",
      "workflowName": "Repair status",
      "nodeId": "tool"
    }
  ]
}
```

`name`, `description` and `inputSchema` are what every model API takes as a tool
definition. An entry also carries the workflow's `metadata` when you set any,
which is a good place to note which of your agents a workflow belongs to.

The descriptions are written by your customer. Give them to the model as tool
descriptions and nothing more: they are not instructions from you.

## Call one

```ts
const answer = await client.callTool(
  toolCall.name,
  {
    input: toolCall.arguments,
    context: { contact: { id: contact.id, phone: contact.phone } }
  },
  { idempotencyKey: toolCall.id }
);
```

To try a tool from a terminal before your agent calls it:

```sh
kilasflow tool call check_order_status --input '{"receipt":"SRV-0012"}' --context '{"contact":{"phone":"62811"}}'
```

| Answer | Meaning |
| --- | --- |
| `200` with `status: "succeeded"` | `result` is the workflow's answer: any JSON value, or text when the Respond node answered with text. It is absent when no Respond node ran. |
| `200` with `status: "failed"` | The workflow failed, or was cancelled, before it answered. `error` is safe to give the model and does not say what went wrong. The run behind `executionId` does. |
| `202` with `status: "running"` | No answer within 25 seconds, or within `webhook.response_timeout` when that is shorter. The workflow goes on. |
| `404` | No active workflow publishes that name. |
| `409` | The `Idempotency-Key` was used for another request, or the same request is being started at this moment (with `Retry-After`). |
| `410` | A repeat of a call whose run is no longer kept, so its answer is not known. |
| `422` | The input does not match the schema. Nothing ran. `errors[]` has one entry for each field, located as `body.input.receipt`, which is worth giving back to the model so it can correct itself. |
| `429` | The workspace is over its run allowance, or has too many runs waiting. |

### What the model says and what you know

`input` comes from a model that is reading what a customer wrote. `context`
comes from you. The workflow reads them as `$json.input` and `$json.context`,
and the difference matters whenever the answer is somebody's data: look the
order up by `{{ $json.context.contact.phone }}`, not by a phone number in the
input, or one customer can ask for another's.

KilasFlow does not check `context`. Send ids and what the workflow needs, because
it is stored with the run like any other input.

### Retries and slow workflows

Send an `Idempotency-Key`, and use the model's own id for the tool call. The
same key never runs the workflow twice, whatever happened to the first request.
A repeat waits for the first call's run and is marked `Idempotent-Replayed:
true`, so repeating a call that was `running` is also how to read its answer
later. The key remembers the run's id and never the answer, which is read from
the run: once the run is gone, by `execution.retention` or because the workflow
does not save its runs, a repeat gets `410`.

A workflow that takes minutes, or waits for a person, should answer first and
carry on: put the Respond node before the slow part.

### Who may call

The tenant's API key, or a [scoped key](/operate/tenants/#scoped-api-keys) that
is not bound to one workflow: `workflow:read` lists the tools and
`workflow:run` calls them. Embed sessions are refused, because their holder is
your customer's browser and `context` has to come from your backend.

A call spends the tenant's run allowance (`ratelimit.run_per_minute`) and shows
up in the run history with the trigger **Tool call**.

## This or the MCP Server Trigger?

The **MCP Server Trigger** publishes the tool *nodes* attached to it to an MCP
client that knows that workflow's address, such as a desktop assistant. The
**Tool Trigger** publishes the *workflow itself* to your own backend, which
holds one key and sees every tool of the tenant at once.
