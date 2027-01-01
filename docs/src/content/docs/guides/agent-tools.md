---
title: Workflows as tools of your AI agent
description: Let the AI agent in your product run a workflow with fixed steps, and use its answer.
---

If your product has an AI agent of its own, that agent can call a KilasFlow workflow as
a tool. Use this for work a model should not make up as it goes, such as a registration
or an order status. Your customer builds the workflow in the editor, and your backend
offers it to the model.

## Publish a workflow as a tool

Start the workflow with a **Tool Trigger** and fill in three things:

- **Tool name**, such as `check_order_status`. Use small letters, numbers and
  underscores, and start with a letter. If two active workflows would have the same name,
  activating the second answers `409`.
- **When to use it**. The model decides from this text. Say what the tool does and when
  it applies.
- **Inputs**. Each has a name, a type (text, number, whole number, yes or no) and a
  description. It can be required, or limited to a list of choices.

![The settings of a Tool Trigger: 1, Tool name. 2, When to use it. 3, Inputs](../../../assets/guides/tool-trigger-light.webp)

The same node in a workflow's JSON:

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

Answer with a **Respond to Webhook** node. The first one that runs gives the answer, and
the steps after it go on. Only its body reaches the model, not its status code or
headers. A run that reaches no Respond node succeeds without a result. So give every
branch one, also a branch such as "not this customer's order".

Activate the workflow. The tool exists only while the workflow is active.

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

Pass `name`, `description` and `inputSchema` to your model's API as a tool definition.
An entry also has the workflow's `metadata`, if you set any. You can use it to say which
of your agents a tool belongs to.

Your customer writes the descriptions. Give them to the model as tool descriptions only,
never as your own instructions.

## Call a tool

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

To try a tool from a terminal:

```sh
kilasflow tool call check_order_status --input '{"receipt":"SRV-0012"}' --context '{"contact":{"phone":"62811"}}'
```

| Answer | Meaning |
| --- | --- |
| `200`, `status: "succeeded"` | `result` is the workflow's answer, as JSON or text. It is missing if no Respond node ran. |
| `200`, `status: "failed"` | The run failed or was cancelled. `error` is safe to show the model. The run in `executionId` has the reason. |
| `202`, `status: "running"` | No answer within 25 seconds, or within `webhook.response_timeout` if that is shorter. The run goes on. |
| `404` | No active workflow has that name. |
| `409` | The `Idempotency-Key` was used for another request. With `Retry-After`, the same request is still starting. |
| `410` | This repeats a call whose run is no longer kept. |
| `422` | The input does not match the schema, and nothing ran. `errors[]` names each field, such as `body.input.receipt`. Give it to the model so it can correct itself. |
| `429` | The workspace is over its rate or its [runs for the month](/operate/tenants/#runs-per-month), or has too many runs waiting. |

### Input and context

`input` comes from the model, and `context` comes from you. The workflow reads them as
`$json.input` and `$json.context`.

:::caution[Look up a customer's data by context]
Find the order with `{{ $json.context.contact.phone }}`, not with a phone number from the
input. Otherwise one customer can ask for another's data.
:::

KilasFlow does not check `context` and stores it with the run, so send only what the
workflow needs.

To see in the run history who each call was about, send `customData` beside them, such as
`{ customer: contact.name }`. These are [labels on the
run](/concepts/execution-model/#custom-execution-data), which the workflow does not see.

### Retries and slow workflows

Send the model's own id for the tool call as the `Idempotency-Key`. The same key never
starts the workflow twice. A repeat waits for the first run and reads its answer, so
repeat a call that was `running` to get its result later. Once that run is deleted, or if
the workflow does not save its runs, a repeat gets `410`.

If a workflow takes minutes or waits for a person, put the Respond node before the slow
part.

### Who may call

Use the tenant's API key, or a [scoped key](/operate/tenants/#scoped-api-keys) that is
not bound to one workflow. `workflow:read` lists the tools and `workflow:run` calls them.
Embed sessions are refused.

A call counts against `ratelimit.run_per_minute`. The run history shows it with the
trigger **Tool call**.

To offer tools to an MCP client, such as a desktop assistant, use the [MCP Server
Trigger](/concepts/webhooks/#mcp-server-trigger) instead.
