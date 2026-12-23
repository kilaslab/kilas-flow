---
title: JavaScript SDK
description: Call KilasFlow from your server and open the editor in your pages with @kilaslab/flow-sdk.
---

`@kilaslab/flow-sdk` has a typed client for your server, and functions that open the
editor in your page.

## Install

```sh
npm install --save-exact @kilaslab/flow-sdk
```

Use the version of your KilasFlow server. `npm view @kilaslab/flow-sdk versions` lists them
all. The package is ESM only, and has no dependencies.

These pages describe the SDK on `main`. `0.1.0` opens the editor, but not the run history or
a data table. The [changelog](https://github.com/kilaslab/kilas-flow/blob/main/sdk/CHANGELOG.md)
says what each version added.

### From a checkout

For a change that has no release yet, pack the SDK yourself:

```sh
git clone https://github.com/kilaslab/kilas-flow.git
cd kilas-flow/sdk
pnpm install
pnpm pack --pack-destination /tmp
```

Then run `npm install /tmp/kilaslab-flow-sdk-*.tgz` in your app. Pack it again after you
pull.

## Call the API from your server

```ts
import { KilasFlowClient } from "@kilaslab/flow-sdk/server";

const client = new KilasFlowClient({
  baseUrl: "https://flows.example.com", // the SDK adds /api/v1
  apiKey: process.env.KILASFLOW_API_KEY
});

const { id: executionId } = await client.runWorkflow(workflowId, { customerId: "c_42" });
```

| Option | What it does |
| --- | --- |
| `baseUrl` | The address of KilasFlow. Required. |
| `apiKey` | Sent as `Authorization: Bearer …`. |
| `headers` | More headers. An `Authorization` here wins over `apiKey`. |
| `timeoutMs` | 30 seconds by default. |
| `fetch` | Your own `fetch`, for tests or tracing. |

A client keeps one key for its whole life. With many customers, make [a client for
each](/guides/saas-playbook/#2-store-the-tenant-key). To change a key, make a new client.

The API key belongs on your server. `@kilaslab/flow-sdk/browser` takes no key at all, so
import only that one in a page.

### Which method for which job

| Job | Methods |
| --- | --- |
| [Open the editor](/guides/embedding/), a table or a folder in a page | `createEmbedSession` |
| [Start workflows](/guides/trigger-workflows/) when something happens in your product | `publishEvent`, `listEventSubscriptions` |
| [Give your AI agent workflows as tools](/guides/agent-tools/) | `listTools`, `callTool` |
| Run one workflow and [read the result](/guides/get-notified/) | `runWorkflow`, `getExecution`, `iterateExecutions` |
| [Label workflows](/guides/embedding/#put-your-own-labels-on-a-workflow) and list them by label | `setWorkflowMetadata`, `listWorkflows` |
| Make and change [data tables](/guides/data-tables/) | `createDatastore`, `addDatastoreColumn` |
| Read and write their rows | `listDatastoreRows`, `insertDatastoreRow`, `upsertDatastoreRow`, `importDatastoreRows`, `uploadDatastoreFile` |
| [Bill a customer](/guides/saas-playbook/#11-watch-it-in-production) for what ran | `getUsage`, `getTenantUsage` |
| [Create a customer](/operate/tenants/) and set their limits | `createTenant`, `createTenantApiKey`, `updateTenant` |

The [SDK reference](/reference/sdk/) has every method and type.

### Errors

A call that fails throws a `KilasFlowError`, with `status`, the server's `problem` document
and, if the server asked you to wait, `retryAfterSeconds`. A `401` needs a new key. A `403`
means that this key may not do it, so do not retry.

The client never retries by itself. Send an [idempotency key](/guides/idempotency/) with a
call that you may repeat:

```ts
await client.runWorkflow(workflowId, input, { idempotencyKey });
```

### Lists

`listWorkflows()` and most other lists return one page. `iterateExecutions` and
`iterateDatastoreRows` go through all of them. For the rest, see
[Pagination](/reference/api/pagination/).

## Open the editor in a page

```ts
import { mountWorkflowEditor } from "@kilaslab/flow-sdk/browser";

const editor = mountWorkflowEditor({
  container: document.getElementById("editor")!,
  baseUrl: "https://flows.example.com",
  session // what createEmbedSession returned
});
```

`mountExecutions` opens the run history and `mountDatastore` a data table. [The embedded
editor](/guides/embedding/) has the options, the events, and components for React, Vue and
Svelte.

## Watching a run: stream tickets

Your page can follow a run while it goes:

```ts
import { subscribeExecutionEvents } from "@kilaslab/flow-sdk/browser";

const stop = subscribeExecutionEvents({
  baseUrl: "https://flows.example.com",
  executionId,
  onEvent: (event) => console.log(event.type, event.nodeId),
  onClose: () => console.log("the run has ended"),
  ticket: async () => (await (await fetch(`/my-backend/stream-ticket?run=${executionId}`)).json()).ticket
});
```

`ticket` asks your backend, which calls `client.createStreamTicket(executionId)`. **First
check that the run belongs to this user's customer.** A ticket works once and only for
seconds, so the SDK asks for a new one each time it connects.

After a lost connection the SDK waits two seconds and goes on after the last event it had.
The stream closes after `execution.completed`, `execution.failed` or
`execution.cancelled`. Call `stop()` to leave earlier.

## What has no method

The two calls of a new server's setup page, the **Connect** popup for Google and other
accounts, and a reply in the editor's own chat need a person in KilasFlow's own pages.

[`sdk/examples`](https://github.com/kilaslab/kilas-flow/tree/main/sdk/examples) has two
complete apps. `host-page` is the smallest one, and `reference-host` has two customers.
