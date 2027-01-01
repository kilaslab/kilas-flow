---
title: Get the results
description: The ways your backend can learn that a run finished or failed, and which one to use.
---

A run usually ends after the call that started it was answered. Use **tenant
notifications** to hear about it: you name one address for a tenant, and KilasFlow posts
a signed event there when a run fails or finishes. [Notifications](/operate/notifications/)
sets them up in two steps.

The other ways fit smaller jobs:

| You want | Use | Can it miss a run? |
| --- | --- | --- |
| Every failed or finished run, pushed to you | [Tenant notifications](/operate/notifications/) | Only if all 8 tries fail |
| Every failed or finished run, when you ask | [The list of runs](#poll-the-execution-list) | Only runs that the workflow [does not keep](/concepts/execution-model/#which-runs-are-kept) |
| Your own message when one workflow fails | [An error workflow](#an-error-workflow-that-calls-your-backend) | Yes, it is tried once |
| A call when one workflow succeeds | [A last HTTP Request node](#a-final-http-request-node) | Yes, if the run never gets there |
| Live progress of one run | [The event stream](#the-event-stream-of-a-run) | Yes |
| An update in the page that shows the editor | [The editor's events](#the-editors-events) | Yes, and only runs of that editor |

None of these calls your backend for a cancelled run. To find those, read the list.

## An error workflow that calls your backend

A workflow can name another workflow to run when it fails. That one starts with an
**Error Trigger**, gets the failure, and calls your backend.

In the editor, choose **Error workflow** in the workflow's settings.

![Workflow settings: 1, Error workflow. 2, Execution timeout](../../../assets/guides/workflow-settings-light.webp)

In the API, set
`settings.errorWorkflow` to the **id** of the error workflow:

```json
{
  "schemaVersion": 1,
  "name": "Customer automation",
  "settings": { "errorWorkflow": "wf_01a21bff-e4e4-7079-a3ad-9a2b70db6f7b" },
  "nodes": [],
  "connections": []
}
```

This error workflow posts the failure to your backend:

```json
{
  "schemaVersion": 1,
  "name": "Tell the host about failures",
  "settings": {},
  "nodes": [
    {
      "id": "trigger",
      "name": "Error Trigger",
      "type": "kilasflow.errorTrigger",
      "typeVersion": 1,
      "position": { "x": 0, "y": 0 },
      "parameters": {}
    },
    {
      "id": "notify",
      "name": "Notify host",
      "type": "kilasflow.httpRequest",
      "typeVersion": 1,
      "position": { "x": 240, "y": 0 },
      "parameters": {
        "method": "POST",
        "url": "https://app.example.com/kilasflow/execution-failed",
        "sendBody": true,
        "bodyType": "json",
        "bodyFields": {
          "executionId": { "mode": "expression", "value": "{{ $json.execution.id }}" },
          "workflowId": { "mode": "expression", "value": "{{ $json.workflow.id }}" },
          "workflowName": { "mode": "expression", "value": "{{ $json.workflow.name }}" },
          "node": { "mode": "expression", "value": "{{ $json.execution.lastNodeExecuted }}" },
          "message": { "mode": "expression", "value": "{{ $json.execution.error.message }}" }
        }
      }
    }
  ],
  "connections": [
    {
      "id": "c1",
      "kind": "main",
      "source": { "nodeId": "trigger", "port": "main" },
      "target": { "nodeId": "notify", "port": "main" }
    }
  ]
}
```

Your backend receives:

```json
{
  "executionId": "exec_01a21bff-e50f-7ebd-ba57-154e15c6238d",
  "workflowId": "wf_01a21bff-e4fd-7d9c-802d-113ec92b0a7e",
  "workflowName": "Customer automation",
  "node": "Fail on purpose",
  "message": "execute node \"Fail on purpose\": the CRM refused the contact"
}
```

To prove who is calling, attach an `httpHeaderAuth` or `httpBearerAuth`
[credential](/concepts/credentials/) to the HTTP Request node, and limit it to your host
with `allowedDomains`.

The Error Trigger passes on these fields:

| Field | Value |
| --- | --- |
| `execution.id` | The failed run's id |
| `execution.url` | A link to the run. It is a full address only if `server.public_url` is set. |
| `execution.mode`, `trigger.mode` | What started the run: `manual`, `webhook`, `schedule`, `hostEvent` and so on |
| `execution.lastNodeExecuted` | The name of the step that failed |
| `execution.error` | `message`, `stack`, `code`, `timestamp`, and `node` with its `id`, `name` and `type` |
| `workflow.id`, `workflow.name` | The workflow that failed |

### Limits of an error workflow

- **Each tenant needs its own.** A workflow can only name one in its own tenant, and
  never itself.
- **The latest saved version runs,** active or not.
- **It is tried once.** If it can't start, the failed run's `error` has
  `errorWorkflowError`. If it did start, `errorWorkflowId` and `errorExecutionId` name it.
- **Some failures don't start it.** A cancelled run doesn't, nor does a wait that passed
  its deadline, nor a run whose worker died too often. Notifications report the last two.
- **A private address is refused** with `request target is not allowed`. The operator can
  allow one with `outbound.allowed_private_endpoints`, for example
  `KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=127.0.0.1:19090`. See [Safety
  boundaries](/concepts/safety-boundaries/).
- **Whoever can edit the workflow can remove the setting.**

## A final HTTP Request node

To hear about success, end the workflow with an HTTP Request node that calls your
backend. A run that fails or is cancelled earlier never gets there.

If your backend may be down for a moment, set `retryOnFail` in the node's settings, with
`maxTries` up to 8 and `waitBetweenTries` up to 300000 milliseconds. To keep a good run
from failing because your backend answered with an error, turn on the parameter
`neverError`.

## Poll the execution list

`GET /api/v1/executions` has every stored run, and you can filter it:

```sh
curl "$KILASFLOW_URL/api/v1/executions?status=failed&limit=100" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Filter | Meaning |
| --- | --- |
| `status` | A run ends as `succeeded`, `failed` or `cancelled`. Repeat it to ask for more than one. |
| `startedAfter`, `startedBefore` | When the run started, as RFC 3339 times |
| `customData` | Runs with this [label](/concepts/execution-model/#custom-execution-data), such as `customData=orderId=A-7` |
| `limit` | At most 100. The answer's `nextCursor` gets the [next page](/reference/api/pagination/). |

The list is sorted by start time, newest first. A run can fail long after newer ones
ended, so don't stop at the first run you know. Read back further than your longest run
takes, and skip the runs you handled.

The list leaves out errors and output. This function finds new failures and reads each
one. `since` is a `Date`, for example two days ago, or eight if your workflows wait for
people:

```js
const { KILASFLOW_URL, KILASFLOW_API_KEY } = process.env;

async function api(path) {
  const response = await fetch(`${KILASFLOW_URL}/api/v1${path}`, {
    headers: { Authorization: `Bearer ${KILASFLOW_API_KEY}` }
  });
  if (!response.ok) throw new Error(`${path} answered ${response.status}`);
  return response.json();
}

export async function newFailures(seen, since) {
  const found = [];
  const query = new URLSearchParams({ status: 'failed', limit: '100', startedAfter: since.toISOString() });
  for (;;) {
    const page = await api(`/executions?${query}`);
    for (const summary of page.items ?? []) {
      if (seen.has(summary.id)) continue;
      // The list has no error text, so read each new failure once.
      const execution = await api(`/executions/${summary.id}`);
      found.push({ id: execution.id, workflowId: execution.workflowId, error: execution.error });
    }
    if (!page.nextCursor) return found;
    query.set('cursor', page.nextCursor);
  }
}
```

Call it on a timer, add each id to `seen`, and store `seen` so that a restart does not
alert twice. With the SDK, `client.iterateExecutions({ status: ['failed'], startedAfter })`
does the paging.

If you set `execution.retention`, old runs are deleted, so poll more often than that. A
workflow's own settings can also [drop its
runs](/concepts/execution-model/#which-runs-are-kept) five minutes after they end. Tenant
notifications still report those.

## The event stream of a run

`GET /api/v1/executions/{id}/events` streams one run as server-sent events. It replays
what happened so far, and closes after `execution.completed`, `execution.failed` or
`execution.cancelled`. A failed run's last event has `data.code` and `data.message`.
[Events](/reference/api/events/) lists them all.

```js
const TERMINAL = new Set(['execution.completed', 'execution.failed', 'execution.cancelled']);

async function waitForTerminalEvent(baseUrl, apiKey, executionId) {
  const response = await fetch(`${baseUrl}/api/v1/executions/${executionId}/events`, {
    headers: { Authorization: `Bearer ${apiKey}`, Accept: 'text/event-stream' }
  });
  if (!response.ok) throw new Error(`the event stream answered ${response.status}`);

  const decoder = new TextDecoder();
  let buffer = '';
  for await (const chunk of response.body) {
    buffer += decoder.decode(chunk, { stream: true });
    let end;
    while ((end = buffer.indexOf('\n\n')) !== -1) {
      const frame = buffer.slice(0, end);
      buffer = buffer.slice(end + 2);
      const line = frame.split('\n').find((candidate) => candidate.startsWith('data: '));
      if (!line) continue; // a heartbeat comment
      const event = JSON.parse(line.slice('data: '.length));
      if (TERMINAL.has(event.type)) return event;
    }
  }
  throw new Error('the stream closed before a terminal event');
}
```

You need the run's id first. The run API answers with it, and a webhook [can send
it](/guides/trigger-workflows/#what-the-caller-gets-back). In a browser, use the SDK's
`subscribeExecutionEvents`, which needs [a ticket from your
backend](/guides/sdk/#watching-a-run-stream-tickets) and reconnects by itself.

Use the stream for a person who watches one run. It takes a connection for each run and
can miss an event, so read the run itself for its data. A run whose worker died too often
never gets a last event.

## The editor's events

An embedded editor posts `execution-started` and `execution-finished
{ executionId, status }` to [the page around
it](/guides/embedding/#events-and-commands). They cover only runs that the user
started there. Use them to refresh a badge, not as a record.

## For whoever runs the server

The server writes one log line for each run that ends, for every tenant:

```text
level=WARN msg="execution finished" status=failed execution=exec_01a2… workflow=wf_01a2… workflowName="Customer automation" tenant=default trigger=manual durationMs=2 node=boom errorCode=execution.failed error="…"
```

The level is `WARN` for a failed run and `INFO` for any other. The line has the ids, the
failed step and the error, and no data from the run. Set `log.execution_level` to `info`
for every run, `warn` for failures only, or `off`.

The metric `kilasflow_executions_finished_total{trigger,status}` [counts the same
runs](/operate/metrics/).
