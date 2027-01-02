---
title: Test runs
description: Tell a customer trying a workflow from a real run, so a test doesn’t send a real message.
---

When a person presses Execute to try a workflow, a node that calls your API can send a
real message to a real customer. With test mode on, the run is marked as a test. A
[node pack](/guides/build-nodes-for-your-api/) then sends that mark to your API in a
header, and your API decides what to do.

A run from the editor is real until somebody turns test mode on.

## Marking a run as a test

| Where | How |
| --- | --- |
| Editor | Turn on **Test mode** in the toolbar. It covers Execute, Execute step and the Chat panel. The switch is there when a run can tell the difference: the workflow has a node pack's step, reads `$execution.test`, or calls another workflow. |
| [Embedded editor](/guides/embed-sessions/) | Mint the session with `testRuns: true`. The editor says "Test mode", and the user can't turn it off. |
| API | Send `"test": true` to `POST /api/v1/workflows/{id}/run` or `/run-draft`. |
| SDK | `runWorkflow(id, input, { test: true })` or `runWorkflowDraft(id, document, { test: true })` |

![The toolbar, with the Test mode switch marked](../../../assets/guides/test-run-light.webp)

A run that a trigger starts is always real. A retry of a test run is a test too, and so
are the sub-workflows and the error workflow it starts.

`testRuns: true` covers every run that session starts, also a retry of a real run.

## Check it in your API

A node pack sends three headers with every request it makes during a run:

| Header | Value |
| --- | --- |
| `X-KilasFlow-Execution-Id` | The run's id |
| `X-KilasFlow-Execution-Mode` | What started it: `manual`, `webhook`, `schedule`, `poll`, `queue`, `hostEvent`, `tool` or `subworkflow` |
| `X-KilasFlow-Execution-Test` | `true` for a test run, `false` for any other |

```ts
const testRun = request.headers.get('x-kilasflow-execution-test') === 'true';
if (testRun) {
	return Response.json({ id: `test_${crypto.randomUUID()}`, status: 'queued', test: true }, { status: 201 });
}
```

Three answers fit most products:

1. **Check, then stop.** Check the request like a real one, answer like a real one, and
   send nothing.
2. **Use a sandbox.** Send the call to a test account.
3. **Refuse.** Answer `409` with a message such as "test runs cannot send messages". The
   node fails, and the person reads your message.

The server sets these headers itself, so a pack can't change them. Some requests carry
none of them:

- the built-in HTTP Request node
- a credential test
- a list that fills a picker in the editor
- a trigger that registers or removes itself when a workflow is switched on or off

## Check it inside a workflow

Use `$execution.test` for nodes that are not yours:

```text
{{ $execution.test ? 'sandbox@example.com' : $json.email }}
```

In an IF node, `{{ $execution.test }}` keeps a test run away from the branch that sends
mail. JavaScript code reads the same value:

```js
if ($execution.test) return items;
```

## Reading the run that calls you

Your API can read the run while its request waits, with the tenant's key and the id from
the header. `GET /api/v1/executions/{id}` answers with status `running`, `"test": true`
for a test, and the run's `input`. That is the event's `payload`, a tool call's `context`
or a webhook's body. So a node can act on "this conversation" without the author passing
an id.

- **Check whose id it is.** A person who runs a workflow by hand chooses its input. Make
  sure that an id you find there belongs to the tenant whose key you hold.
- **A sub-workflow has a run of its own.** `parentExecutionId` names the run that called
  it. If it was started in the background, `actorKind` is `"workflow"` and `actorId` is
  that run.
- **A [fast API endpoint](/concepts/api-endpoints/#durable-or-fast) is the exception.**
  Its run is stored only after it ended, so your API can't read it during the request.
