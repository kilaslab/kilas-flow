---
title: Idempotent requests
description: Send the same request twice without running a workflow twice.
---

To make a retry safe, send an `Idempotency-Key` header. Make up a value for the
operation, and send the same value with every retry. KilasFlow does the work once and
answers a retry with the first outcome.

```bash
curl -sS -X POST "https://your-host/api/v1/workflows/$WORKFLOW_ID/run" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 7a1c9f0e-2f5b-4c3d-9e10-4b2f8d6a1c33" \
  -d '{"input": {"rows": 3}}'
```

These calls take the header: [run a workflow](/reference/api/workflows/), [publish an
event](/reference/api/host-events/), [call a tool](/reference/api/tools/), and [insert
or upsert a row](/reference/api/datastores/). Publishing an event without it uses the
event's `eventId`.

The [API endpoints](/concepts/api-endpoints/#idempotent-requests) you build take the header too, by
rules of their own. This page is about KilasFlow's API.

## Choose the key

- Use 1 to 255 printable ASCII characters without spaces. Anything else answers `422`.
- Use one key for each operation, and store it before the first attempt. A new key for
  each attempt protects nothing.
- Never use one constant key. All keys and embed sessions of a tenant share the same
  list, so unrelated requests would collide. Another tenant can use the same key without
  noticing.
- Never send an empty header. The server treats it as no header.

The SDK makes no key for you:

```ts
const key = crypto.randomUUID();
await storeOperationKey(key); // before the first attempt

const execution = await kilasflow.runWorkflow(workflowId, { rows: 3 }, { idempotencyKey: key });

// The retry carries the SAME key and returns the first outcome.
const again = await kilasflow.runWorkflow(workflowId, { rows: 3 }, { idempotencyKey: key });

await kilasflow.insertDatastoreRow(storeId, { email: 'ada@example.com' }, { idempotencyKey: insertKey });
await kilasflow.upsertDatastoreRow(storeId, filter, { tier: 'pro' }, { idempotencyKey: upsertKey });
```

`publishEvent` and `callTool` take the same option.

## What a retry gets

The retry gets the status code and body of the first answer, and the header
`Idempotent-Replayed: true`. Three calls differ a little:

- **Running a workflow:** the retry's answer leaves out `input`.
- **Calling a tool:** the retry waits for the first run and reads its answer. Once that
  run is no longer kept, it gets `410`. See [retries of a tool
  call](/guides/agent-tools/#retries-and-slow-workflows).
- **A row whose answer was over 1 MiB:** an insert answers with the row's id and
  `Location` only. An upsert answers with `inserted` and `matched`, and an empty `rows`.

A repeated upsert still reports `inserted: true` if the first attempt inserted the row.

## When the server refuses

A key belongs to the first request that used it: the same call, the same workflow or
table, and the same JSON body. The order of the JSON keys does not matter.

| Status | `errors[0].value.code` | Meaning | What to do |
| --- | --- | --- | --- |
| `409` | `idempotency_key_reused` | The key was used for a different request. | Send a new key. |
| `409` | `idempotency_key_in_flight` | The first request is still running. | Wait for `Retry-After`, at most five seconds, and send the same key again. |
| `503` | none | This server process can't store keys. Nothing ran. | Send it to another one. |

```ts
try {
  return await kilasflow.runWorkflow(workflowId, input, { idempotencyKey: key });
} catch (error) {
  const failure = error as KilasFlowError;
  const issue = failure.problem?.errors?.[0]?.value as { code?: string } | undefined;
  if (issue?.code === 'idempotency_key_in_flight') {
    // Wait what the server asked for, then retry the SAME key.
    await new Promise((resolve) => setTimeout(resolve, (failure.retryAfterSeconds ?? 1) * 1000));
    return kilasflow.runWorkflow(workflowId, input, { idempotencyKey: key });
  }
  throw error;
}
```

## How long a key lasts

The server remembers a key for `idempotency.retention`: 24 hours by default, from one
minute to 720 hours. After that, the same key runs the request again.

If you set `execution.retention`, keep it at least as long. Otherwise a retry can answer
with the id of a run that is already deleted.

## What is not guaranteed

- **A failed request frees its key.** After a `4xx` or `5xx`, the same key runs the
  request again.
- **An upsert or a publish can repeat** if the server crashes halfway, or if the request
  takes longer than two minutes. A repeated upsert updates the row it wrote before, as
  long as the row still matches the filter. A repeated publish within five minutes
  reaches only the workflows that the first one missed.
- **A run, a tool call or an insert never repeats that way.** One that takes longer than
  two minutes can lose its key to a retry. It is then undone and answers `409`.
- **An event with the same `eventId` reaches a workflow once in five minutes,** even if you
  set a shorter retention.
- **Steps of a run can repeat.** The key protects the request. If a worker dies, the
  [run starts again](/concepts/execution-model/) from its first step.
- **Webhooks don't read this header.** They use the sender's [delivery
  id](/guides/app-events/#retries-and-the-delivery-id-header).
- **Other calls don't either.** If you repeat a CSV import or create a schedule twice, it
  happens twice.
