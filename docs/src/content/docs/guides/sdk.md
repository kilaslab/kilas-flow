---
title: JavaScript SDK
description: Call KilasFlow from your server and open the editor in your pages with @kilaslab/flow-sdk.
---

`@kilaslab/flow-sdk` is the TypeScript package for putting KilasFlow inside your
own product. It has two halves:

- **On your server**, a typed client with one method for each API operation:
  create a workflow, run it, read its executions.
- **In your page**, a function that opens the workflow editor in an iframe,
  hands it a session token and tells you what happens in it, including when the
  token needs renewing.

Your API key belongs to the server half only. The browser half gets a
short-lived session token instead. The package has no runtime dependencies and
is ESM only. Its types are generated from the server's own OpenAPI document. The
[Host SDK reference](/reference/sdk/) lists every method and type.

On React, Vue 3 or Svelte 5, the [component
packages](/guides/embedding/#react-vue-and-svelte-components) wrap the page half and
renew the token for you.

## Install

Install the released package and pin the exact version:

```sh
npm install --save-exact @kilaslab/flow-sdk
```

This takes the newest release. `npm view @kilaslab/flow-sdk versions` lists them
all; use the one with your server's version number. Each release comes from an
`sdk-vX.Y.Z` tag, with npm provenance attested (`npm audit signatures` checks
it).

This page describes the SDK on `main`. The
[SDK changelog](https://github.com/kilaslab/kilas-flow/blob/main/sdk/CHANGELOG.md)
says which version added what: `0.1.0`, the first release, mounts the editor but not
the run history or the data table grid. For anything newer than the release you can install, install from a
checkout.

### From a checkout

To use an SDK change that is on `main` but not yet released, install a tarball
packed from a checkout:

```sh
git clone https://github.com/kilaslab/kilas-flow.git
cd kilas-flow/sdk
pnpm install
pnpm pack --pack-destination /tmp
npm install /tmp/kilaslab-flow-sdk-*.tgz
```

The tarball carries the built output (`dist/`), the README and the licence.
`pnpm pack` runs the build first, so what you install is what `prepack`
produced. Re-pack after pulling: a checkout tracks `main`, and so do its
types.

## Two entry points, on purpose

The SDK's one design rule: **credentials live on the server, and the browser
half cannot even import them.** Hence two subpaths, and no import path from
the browser module back to the server one:

| Import | For | Carries |
| --- | --- | --- |
| `@kilaslab/flow-sdk/server` | your backend | the host's API key, every operation |
| `@kilaslab/flow-sdk/browser` | your page | no credential at all, only short-lived session tokens |
| `@kilaslab/flow-sdk` | both, when the bundle is not browser-restricted | re-exports the two plus the generated model types |

## The server client

```ts
import { KilasFlowClient, KilasFlowError } from "@kilaslab/flow-sdk/server";

const client = new KilasFlowClient({
  baseUrl: "https://flows.example", // no trailing path: the SDK adds /api/v1
  apiKey: process.env.KILASFLOW_API_KEY // sent as Authorization: Bearer …
});

const { id: executionId } = await client.runWorkflow(workflowId, input);
```

Constructor options are the full surface of configuration: `baseUrl`
(absolute), `apiKey` (a convenience over `headers.Authorization`, which wins
if both are set), `headers` for anything else, `fetch` for tests or tracing,
and `timeoutMs` (30 seconds by default). There is no retry loop and no
state to refresh. A client is one credential for its whole life, which is
what makes `tenantClientFactory` safe: build one fixed-credential client per
tenant key, never a client that swaps credentials.

Every non-success response is a `KilasFlowError` carrying `status`, the RFC
9457 `problem` document, and `retryAfterSeconds` when the server asked for a
wait (a `409` idempotency-in-flight). Branch on 401 versus 403 the way
[the tenants guide](/operate/tenants/#401-and-403) describes: 401 means get a
new credential, 403 means this credential may not, and no retry changes
either. The writes that accept an idempotency key take it as an option:
`client.runWorkflow(id, input, { idempotencyKey })`.
[Idempotency](/guides/idempotency/) explains when you want one.

### Which method for which job

| Job | Methods | Guide |
| --- | --- | --- |
| Open the editor, a table or a folder in a page | `createEmbedSession` | [Embed sessions](/guides/embed-sessions/) |
| Start workflows when something happens in your product | `publishEvent`, `listEventSubscriptions` | [Trigger workflows from your app](/guides/trigger-workflows/) |
| Give your own AI agent workflows as tools | `listTools`, `callTool` | [Workflows as tools](/guides/agent-tools/) |
| Run one workflow and read the result | `runWorkflow`, `getExecution`, `iterateExecutions` | [Get notified of results](/guides/get-notified/) |
| Label your customers' workflows and list them by label | `setWorkflowMetadata`, `listWorkflows` | [Host metadata](/guides/embedding/#host-metadata-your-own-labels-on-a-workflow) |
| Read and write data tables | `listDatastoreRows`, `upsertDatastoreRow`, `importDatastoreRows`, `uploadDatastoreFile` | [Data tables](/guides/data-tables/) |
| Bill a customer for what ran | `getUsage`, `getTenantUsage` | [Integration playbook](/guides/saas-playbook/#11-watch-it-in-production) |
| Create a customer and set their limits | `createTenant`, `createTenantApiKey`, `updateTenant` | [Tenants](/operate/tenants/) |

## The browser half: mount, handshake, refresh

The browser entry point mounts the embedded editor. It can also mount the run
history (`mountExecutions`) and a data table (`mountDatastore`):

```ts
import { mountWorkflowEditor } from "@kilaslab/flow-sdk/browser";

const editor = mountWorkflowEditor({
  container: document.getElementById("editor")!,
  baseUrl: "https://flows.example",
  session,                       // what createEmbedSession returned
  onEvent: (event) => { /* ready, saved, published, finished, … */ },
  onError: (error) => { /* handshake timeouts land here */ },
});

await editor.save();             // a command; resolves with the outcome
editor.unmount();                // removes the iframe and every listener
```

The handshake is the part worth understanding, because it is where the
security model lives. `mountWorkflowEditor` creates an iframe at
`${baseUrl}/embed/${workflowId}` with `sandbox="allow-scripts
allow-same-origin allow-forms"`, and then:

1. The frame posts `kilasflow:embed-ready` to the *exact origin it was
   framed from* (derived from its referrer, never `'*'`).
2. Only then does the host post `kilasflow:embed-session`, which carries the
   token, to the *editor's exact origin*. The token never travels in a URL.
3. The frame attaches the token as an `X-KilasFlow-Embed` header on every
   API request, plus `X-KilasFlow-Embed-Parent` naming the host origin it
   verified, which the server re-checks per request.
4. Every later message in both directions is checked against both `origin`
   and `source` before its payload is read.

A session token is short-lived (15 minutes by default, 30 at the cap), and
protocol v2 refreshes it without reloading the editor. Sixty seconds before
expiry the frame emits `session-expiring`, your page mints a fresh session
server-side and hands it over with `editor.setSession(session)`, and the
canvas, selection and viewport survive. A token that dies anyway latches a
single `unauthorized` event, and the only recoveries are `setSession` or
`unmount`.

The events a host receives (`ready`, `workflow-saved`,
`workflow-published`, `execution-started`, `execution-finished`,
`dirty-changed`, `session-expiring`, `unauthorized`, `execution-selected`,
`error`) and the
commands it may send (`save`, `run`, `focusNode`) are tabulated with their
payloads in the [generated reference](/reference/sdk/) and in the
[embedding guide](/guides/embedding/)'s protocol section.

The same handshake mounts the workflow's run history:
`mountExecutions({ container, baseUrl, session, filters })` frames the run
list (status and trigger filters, cursor paging), and
`mountWorkflowEditor({ …, executionId })` opens one run's read-only trace
instead of the editor. The [embedding guide](/guides/embedding/#execution-history-the-run-list-and-a-runs-trace)
shows both.

## Watching a run: stream tickets

The event stream is an SSE endpoint, and `EventSource` cannot send an
`Authorization` header. On an authenticated server the ticket is the answer:

```ts
import { subscribeExecutionEvents } from "@kilaslab/flow-sdk/browser";

const stop = subscribeExecutionEvents({
  baseUrl: "https://flows.example",
  executionId,
  onEvent: (event) => { /* node.started, node.completed, execution.* */ },
  onClose: () => { /* a terminal event closed the stream */ },
  ticket: async () => (await backendClient.createStreamTicket(executionId)).ticket,
});
```

The ticket mint is called before every (re)connect, because tickets are
single-use and live for seconds. The SDK resumes via `?from=<lastEventId>` after
its two-second reconnect delay. Terminal events (`execution.completed`,
`.failed`, `.cancelled`) close the stream and fire `onClose`; a client must
stop then.

## Datastores: the embed half

A datastore-scoped embed session (`createEmbedSession({ datastoreId,
scopes: ["datastore:read"] })`) may read its own datastore's definition and
rows, count them, export them as CSV and download the files in file cells. With
`datastore:write` it may also insert, upsert, increment, update, delete and
import rows, and upload or clear a file. Nothing else: the listing of every
datastore is denied to a session (it names sibling tables), schema work
(columns, clear, rename, drop) is denied, and another datastore's id reads as
`404` so ids cannot be probed. [Datastore
sessions](/guides/embed-sessions/#datastore-sessions) has the full list, and
`mountDatastore` shows the table [as a
grid](/guides/embedding/#the-embedded-data-table-grid).

## What the SDK does not do

- **No pagination of the header-cursor listings.** `listWorkflows()` and
  friends return one page; the body-cursor listings have
  `iterateExecutions` and `iterateDatastoreRows`. See
  [Pagination](/reference/api/pagination/).
- **No credential storage or refresh callbacks.** Rotation is mint, build a
  new client, move work to it.
- **No OAuth popup handling.** Google Connect is a browser flow the SDK
  deliberately leaves to the editor.
- **A few operations have no method**, because only a browser can use them:
  `start-credential-oauth` is bound to a nonce cookie,
  `reply-to-execution-chat` to a member's session, and `get-setup` and
  `create-owner` are the page a new server opens with.

The [examples in the SDK directory](https://github.com/kilaslab/kilas-flow/tree/main/sdk/examples)
are complete runnable hosts: `host-page` is the minimal loop, and
`reference-host` is a two-tenant integration with provisioning, webhooks and
isolated datastores.
