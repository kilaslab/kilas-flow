---
title: The embedded editor
description: Show the workflow editor, the run history or a data table inside your own pages.
---

You show the editor in three steps. Your backend asks KilasFlow for a short-lived
session, your page receives it, and the SDK opens the editor in an iframe with it. Your
API key never reaches the browser.

To see one running first, do the [Embed quickstart](/guides/embed-quickstart/). The
[Integration playbook](/guides/saas-playbook/) has the whole job, from a customer's
sign-up to production.

## Mint a session on your backend

Install the [SDK](/guides/sdk/) in your backend and your page:

```sh
npm install --save-exact @kilaslab/flow-sdk
```

Give your page a route that checks the user and asks for a session with the customer's own
key:

```js
// client has this customer's API key.
const session = await client.createEmbedSession({
  workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.example.com', // your page's origin, a constant in your code
  branding: { name: 'Acme Flows', accent: '#0ea5e9' },
  actor: { id: user.id, displayName: user.name }
});
return { ...session, baseUrl: 'https://flows.example.com' };
```

:::caution[Two checks that only your backend can make]
- **Check on every mint that this user may open this workflow.** KilasFlow only checks that
  the workflow belongs to the key's tenant. A session minted with the wrong customer's key
  opens the wrong customer's workflow.
- **Never copy `origin` from a request header.** Whoever sets that header would get your
  customer's token.
:::

Send your page the whole answer, because the editor reads its branding from it. Mint a new
session on each page load.

With these scopes a user can save and test drafts, but cannot change the version that is
live. [Embed sessions](/guides/embed-sessions/) lists every scope and field. It also says
which credentials and data tables the user can pick, and how to allow more.

## Mount the editor

```js
import { mountWorkflowEditor } from '@kilaslab/flow-sdk/browser';

const newSession = () => fetch('/my-backend/embed-session', { method: 'POST' }).then((r) => r.json());
const session = await newSession();

const editor = mountWorkflowEditor({
  container: document.getElementById('editor'), // give it a height, the iframe fills it
  baseUrl: session.baseUrl,
  session,
  async onEvent(event) {
    if (event.type === 'session-expiring' || event.type === 'unauthorized') {
      editor.setSession(await newSession());
    }
  },
  onError: (error) => console.error(error)
});
```

A session lasts 15 minutes. `setSession` swaps in the next one without a reload, so
unsaved edits stay. Call `editor.unmount()` when the page is done with the editor.

| Option | What it does |
| --- | --- |
| `locale` | The editor's [language](/guides/white-label/#languages), `en` or `id`. |
| `executionId` | Opens [one past run](#show-the-run-history) in place of the editor. |
| `workflowId` | The workflow to open. The session's own by default. |
| `title`, `className` | Set on the iframe. |
| `allowPopups` | `true` lets links in the editor and its chat open in a tab of their own, which is not sandboxed. Without it a click on one does nothing. Off by default, so an SDK update never lets the frame open windows on your page that it could not open before. Your own page cannot be navigated either way. |
| `handshakeTimeoutMs` | How long the editor may take to answer before `onError` is called. 15 seconds. The iframe stays until you unmount it. |
| `commandTimeoutMs` | How long a [command](#events-and-commands) may take. 15 seconds, and no limit for `run` unless you set one. |

If your page has a Content-Security-Policy, add KilasFlow's address to `frame-src`.

To show a run live beside the editor, [subscribe to its
events](/guides/sdk/#watching-a-run-stream-tickets) with the id from
`execution-started`.

## React, Vue and Svelte components

These packages wrap the mount calls and renew the session for you:

| Framework | Package |
| --- | --- |
| React | `@kilaslab/flow-react` |
| Vue 3 | `@kilaslab/flow-vue` |
| Svelte 5 | `@kilaslab/flow-svelte` |

Their first version is `0.2.0`. `npm view @kilaslab/flow-react version` prints the newest
one on npm. If npm answers `E404`, or you need a change that has no release yet, install
from a checkout. Run `pnpm install && pnpm build` in `sdk/` and then in the package's
folder, and in your app:

```sh
npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-react
```

Each package has `<KilasFlowEditor>`, `<KilasFlowExecutions>` and `<KilasFlowDatastore>`:

```tsx
import { useRef } from 'react';
import { KilasFlowEditor, type KilasFlowEditorHandle } from '@kilaslab/flow-react';

export function WorkflowPage({ session, newSession }) {
  const editor = useRef<KilasFlowEditorHandle>(null);
  return (
    <>
      <button onClick={() => editor.current?.save()}>Save</button>
      <KilasFlowEditor
        ref={editor}
        baseUrl={session.baseUrl}
        session={session}
        refreshSession={newSession}
        onExecutionFinished={(event) => console.log(event.executionId, event.status)}
        onError={(error) => console.error(error)}
        style={{ height: 640 }}
      />
    </>
  );
}
```

```vue
<script setup lang="ts">
import { ref } from 'vue';
import { KilasFlowEditor, type EmbedSessionHandle, type KilasFlowEditorExposed } from '@kilaslab/flow-vue';

const props = defineProps<{ session: EmbedSessionHandle & { baseUrl: string }; newSession: () => Promise<EmbedSessionHandle> }>();
const editor = ref<KilasFlowEditorExposed | null>(null);
</script>

<template>
  <button @click="editor?.save()">Save</button>
  <KilasFlowEditor
    ref="editor"
    :base-url="props.session.baseUrl"
    :session="props.session"
    :refresh-session="props.newSession"
    @execution-finished="(event) => console.log(event.executionId, event.status)"
    @error="(error) => console.error(error)"
    style="height: 640px"
  />
</template>
```

```svelte
<script lang="ts">
  import { KilasFlowEditor, type EmbedSessionHandle } from '@kilaslab/flow-svelte';

  let { session, newSession }: { session: EmbedSessionHandle & { baseUrl: string }; newSession: () => Promise<EmbedSessionHandle> } = $props();
  let editor: KilasFlowEditor | undefined = $state();
</script>

<button onclick={() => editor?.save()}>Save</button>
<KilasFlowEditor
  bind:this={editor}
  baseUrl={session.baseUrl}
  {session}
  refreshSession={newSession}
  onExecutionFinished={(event) => console.log(event.executionId, event.status)}
  onError={(error) => console.error(error)}
  style="height: 640px"
/>
```

- **Props** are the mount options, and `refreshSession`. The component calls that function
  shortly before the session ends, and hands the result to the open editor.
- **Events** are callbacks in React and Svelte, such as `onWorkflowSaved`, and Vue events,
  such as `@workflow-saved`. For `dirty-changed` the callback is `onDirtyChange`. `onEvent`
  or `@event` gets all of them.
- **Two kinds of error.** `onError` or `@error` is the component's own failure, such as a
  refused mount or a `refreshSession` that threw. `onEditorError` or `@editor-error` is the
  editor's `error` event.
- **A new `session`** for the same workflow goes to the open editor without a reload. In
  React and Vue, pass a new object: a change inside the old one is not seen. A change to
  the workflow, `baseUrl`, `executionId`, `locale` or `filters` opens a new frame.

## Events and commands

`onEvent` receives these:

| Event | When |
| --- | --- |
| `ready { protocol }` | The editor has loaded. |
| `workflow-saved { revision }` | A save or a restore stored a revision. |
| `workflow-published { versionId, revision }` | The user published a revision. The on/off switch does not send this. |
| `execution-started { executionId }` | A run was queued. |
| `execution-finished { executionId, status }` | A run ended. A chat run that waits for an answer has not ended. |
| `dirty-changed { dirty }` | The canvas gained or lost unsaved edits. Use it to warn a user who leaves. |
| `session-expiring { expiresAt }` | The session ends in 60 seconds. |
| `unauthorized` | The server refused the session. Only a new one helps. Until it comes, later refusals are sent too, at most one in 10 seconds. |
| `execution-selected { executionId }` | The user opened a run in the run list. |
| `error { code, message }` | A load, a save or a run failed. The code `session-refused` says that the frame could not use the session given to `setSession` and keeps the one it has. |

Your page can also send commands. Each returns a promise:

| Command | Answer |
| --- | --- |
| `editor.save()` | `{ ok: true, saved, dirty, revision? }` |
| `editor.run()` | `{ ok: true, executionId, status }` when the run has ended. `executionId` is null for a workflow that starts with a chat, because `run` opens the Chat panel. |
| `editor.focusNode(nodeId)` | `{ ok: true }` |

A refused command answers `{ ok: false, code, message }`, with a code such as `forbidden`,
`conflict` or `unknown-node`. `run` is refused with `not-ready` while
another run goes on or the user looks at an earlier version. A command without a reply in time rejects.

If you write your own client, open the session's `embedUrl` in an iframe with
`allow="clipboard-read; clipboard-write"`, which copying and pasting steps needs. The frame posts
`kilasflow:embed-ready`, and you answer `kilasflow:embed-session` with the session's `token`,
`scopes`, `expiresAt` and `branding`, and for a data table its `datastoreId`. A later
`kilasflow:embed-session` renews the session. A command is
`kilasflow:command` with a `requestId`, answered by `kilasflow:command-result`. Post only to
KilasFlow's exact origin, never `'*'`, and check `event.origin` and `event.source` on every
message you receive.

## Show the run history

The same session can list the workflow's past runs:

```js
import { mountExecutions, mountWorkflowEditor } from '@kilaslab/flow-sdk/browser';

const runs = mountExecutions({
  container: document.getElementById('runs'),
  baseUrl: session.baseUrl,
  session,
  filters: { status: 'failed' }
});

// One run, read-only.
const run = mountWorkflowEditor({
  container: document.getElementById('run'),
  baseUrl: session.baseUrl,
  session,
  executionId: 'exec_…'
});
```

`filters` is how the list opens, and the user can change it:

- `status`: `queued`, `running`, `cancelling`, `waiting`, `succeeded`, `failed` or
  `cancelled`.
- `trigger`: `manual`, `webhook`, `schedule`, `poll`, `queue`, `hostEvent`, `tool` or
  `subworkflow`.

A click on a run opens it in the same frame, with each node's input and output. Neither
view can stop, retry or delete a run, and commands answer `code: 'unavailable'`. For a run
of another workflow, the frame shows that it is not found and sends `error` with the code
`not-found`.

## Show a data table

Mint a session for the table instead of a workflow, with `datastore:read` to look or
`datastore:write` to edit:

```js
const session = await client.createEmbedSession({
  datastoreId,
  scopes: ['datastore:read', 'datastore:write'],
  origin: 'https://app.example.com'
});
```

```js
import { mountDatastore } from '@kilaslab/flow-sdk/browser';

const grid = mountDatastore({
  container: document.getElementById('table'),
  baseUrl: 'https://flows.example.com',
  session,
  async onEvent(event) {
    if (event.type === 'rows-changed') console.log(event.change, event.count);
    if (event.type === 'session-expiring' || event.type === 'unauthorized') {
      grid.setSession(await newSession());
    }
  }
});

// After your backend changed rows:
await grid.refresh();
```

Users can search, filter, sort and export to CSV. With `datastore:write` they can also edit
cells, add and delete rows and import a CSV. Nobody can change columns here.

- **Events** are `ready`, `rows-changed`, `error`, `session-expiring` and `unauthorized`,
  each with the table's `datastoreId`. `change` is `inserted`, `updated`, `deleted` or
  `imported`. The code of an `error` is `not-found`, `load-failed`, `write-failed` or
  `session-refused`.
- **`refresh()`** keeps the user's filters and answers `{ ok: true }`, or `{ ok: false }` with
  the code `refresh-failed`.
- **The component** is `<KilasFlowDatastore>`. It adds `onRowsChanged` and `onGridError`, in
  Vue `@rows-changed` and `@grid-error`.

## Create a workflow with a protected webhook

Your backend can prepare a workflow before the user first opens it. This one has a webhook
that asks each caller for a secret header:

```js
const credential = await client.createCredential({
  name: 'Signup webhook',
  type: 'httpHeaderAuth',
  fields: { name: 'X-Reference-Key', value: webhookSecret }
});

const workflow = await client.createWorkflow({
  schemaVersion: 1,
  name: 'New signups',
  nodes: [
    {
      id: 'hook', name: 'Signup webhook', type: 'kilasflow.webhook', typeVersion: 1,
      position: { x: 80, y: 80 },
      parameters: { path: 'signup', httpMethod: 'POST', authentication: 'headerAuth', responseMode: 'immediate' },
      credentials: { httpHeaderAuth: credential.id }
    }
  ],
  connections: [],
  settings: {}
});
await client.activateWorkflow(workflow.id);

const [webhook] = await client.listWorkflowWebhooks(workflow.id);
// webhook.url is "/webhook/…". Put KilasFlow's address in front of it.
```

A call without the header gets `401` and starts nothing. Keep the secret on your backend
and deliver from there. `path` is only a label: the address is minted once for each
trigger, and stays the same when you switch the workflow off and on.

Before you replace a workflow with a new one, deactivate the old one. Its address goes on
starting it until you do.

[Start a workflow](/guides/trigger-workflows/) says what the caller gets back, and how one
event can start every workflow that listens for it.

## Put your own labels on a workflow

Metadata is a map of strings that KilasFlow stores with a workflow and never interprets. Use
it for a folder, or for the id of a rule in your product:

```js
const workflow = await client.createWorkflow({
  ...document,
  metadata: { folder: 'sales', 'acme:ruleId': rule.id }
});
await client.setWorkflowMetadata(workflow.id, { folder: 'archive' }); // replaces the whole map
const sales = await client.listWorkflows({ metadata: { folder: 'sales' } });
```

- **Who can use it.** Only the tenant's own key, or somebody in the dashboard, can set it.
  A scoped key can read it. An embed session can do neither.
- **What keeps it.** Saving or restoring a revision does not change it. A duplicate copies
  it. An export to n8n does not have it.
- **Filtering** compares the exact value, case included. Over HTTP it is
  `GET /api/v1/workflows?metadata=folder=sales`. `?metadata=folder` finds every workflow
  with that key, and a repeated parameter must match each time.
- **Events.** Each workflow that `publishEvent` names in its answer has its `metadata` beside
  it.
- **Limits.** At most 32 keys and 8 KiB as JSON. A key has 1 to 64 characters from
  `A-Z a-z 0-9 _ . : -`, a value at most 512 bytes. Beyond that the answer is `422` and
  names the key.

To let the browser list the workflows of one folder, mint a [workspace
session](/guides/embed-sessions/#workspace-sessions).

## Operator checklist

What the server needs before it can serve the editor:

| Setting | What to set |
| --- | --- |
| An owner account | [Create it](/start/install/#start-it-with-docker) first. Without a sign-in every request belongs to the tenant `default`, and your customers' keys do nothing. `KILASFLOW_AUTH_ENABLED=true` always asks. |
| `KILASFLOW_AUTH_OPERATOR_KEY` | A key like `kfa1_<hex>_<secret>`, if your product [creates tenants](/operate/tenants/#the-operator-credential) through the API. |
| `KILASFLOW_ENCRYPTION_KEY` | Protects stored credentials. Without it nobody can store one. |
| `KILASFLOW_EMBED_SIGNING_KEY` | Exactly 32 bytes, as base64, hex or raw. Without it embedding answers `503`. |
| `KILASFLOW_EMBED_ALLOWED_ORIGINS` | Every origin that shows the editor, exactly as the browser writes it, with no wildcard. If it is empty, no page can. |
| `KILASFLOW_SERVER_PUBLIC_URL` | The address browsers use for KilasFlow. |

:::caution[Set the public URL on every real server]
Without it, a proxy that rewrites `Host` breaks the editor. It loads, but every save and run
answers `403`, with "This embed session is not allowed from that origin."

Set it on a private network too. It stops another site from passing as KilasFlow by
pointing its own domain at your server.
:::

Run the SDK and the server at the [same
version](/operate/deploy-for-saas/#backups-and-upgrades).
