---
title: The embedded editor
description: Put the workflow editor in your own pages for many customers, piece by piece.
---

You can put KilasFlow's workflow editor inside your own product, so that each of
your customers builds automations without leaving it. Three parts work together:

- **Your backend** holds one API key per customer. The key never reaches a
  browser.
- **Your page** shows the editor in an iframe. It opens with a short-lived token
  that your backend asks KilasFlow for.
- **KilasFlow** keeps each customer's workflows, credentials, runs and data
  tables in that customer's own [tenant](/concepts/tenancy-and-embedding/).

To see it run first, do the [Embed
quickstart](/guides/embed-quickstart/). It starts
`sdk/examples/reference-host`, a small app with two customers, and the code
below comes from that app. The [SaaS integration
playbook](/guides/saas-playbook/) has the whole integration in order, from
provisioning a tenant to going to production.

What a session may call, how long it lives and the exact refusal texts are in
[Embed sessions in depth](/guides/embed-sessions/), and the answer for each
operation is in the [embed permit table](/reference/api/embed-permits/).

## The mapping decision

Before any code: decide how your customers map onto KilasFlow tenants. It
is the one decision that is expensive to change later, because every stored
row carries the tenant it was written under.

**One KilasFlow tenant per customer.** Your backend holds one `kfa1_…` key
per customer and builds one client per key with `tenantClientFactory`.
Isolation is a `WHERE` clause on every repository call, so one customer's
workflows, credentials, executions, and datastores do not exist for
another: naming them answers 404, not 403. This is the model the
isolation tests prove, and the one this guide recommends.

**One shared tenant with host-side partitioning.** This is simpler on day one:
one key, with names or tags separating customers. It gives up every
isolation guarantee the product offers. Any key in the tenant lists every
workflow, resolves every credential, pages every execution, and reads
every datastore row. Partitioning becomes a convention each of your
handlers must remember rather than a clause the storage layer enforces.
Do this only for a single-customer deployment, where the tenant is yours
alone.

## One complete feature

A customer signs up in your product. Your operator has already provisioned
their KilasFlow tenant. Tenant rows are operator-managed: there is no
self-service signup endpoint. The operator also mints the first key per tenant,
through `POST /api/v1/tenants/{id}/api-keys`, because key creation
is scoped to the caller's own tenant (see
[Tenants, provisioning and identity](/operate/tenants/)). Your backend holds
that key; the end user never sees it.

### 1. Provision the workflow server-side

Import, rather than create, when the workflow starts from a trigger and you
want the address in the same call: the import response reports the minted
webhook address. Activation reports nothing and never changes the address. A
workflow made with `createWorkflow` gets the same address from
`GET /api/v1/workflows/{id}/webhooks` (`listWorkflowWebhooks`), which mints it
on first read, so the address is known before the workflow is active either way:

```js
const imported = await tenant.client.importWorkflow({
  format: 'n8n',
  name: `Reference ${tenant.label}`,
  workflow: {
    name: `Reference ${tenant.label}`,
    nodes: [
      {
        id: 'hook', name: 'Signup webhook', type: 'n8n-nodes-base.webhook', typeVersion: 2,
        position: [80, 80],
        parameters: { path: `reference-${slug}`, httpMethod: 'POST', responseMode: 'onReceived' }
      }
    ],
    connections: {}
  }
});
const workflowId = imported.workflow.id;
const webhookUrl = imported.webhooks?.[0]?.url; // e.g. "/webhook/<opaque route>"
```

The `path` is a label for the author to recognise, not the address: the
public URL is an opaque route minted per tenant, workflow, and trigger
node, stable across deactivation and reactivation, so two tenants
importing the same template never collide.

Nothing stops two active workflows of one tenant from using the same `path`:
each has its own route, and both answer. So when you provision a workflow
again, retire the previous one first (deactivate, then delete), or senders that
still hold the old address keep starting it. The reference host does that on
boot.

### 2. Store a credential, attach it to the trigger

Deliveries must authenticate, and the secret belongs in the credential
store, where it is sealed at rest, not in the workflow document. The trigger
names the credential by type, and the webhook boundary verifies the header
server-side. A delivery without it answers 401 and never becomes an
execution:

```js
const webhookSecret = randomBytes(24).toString('hex');
const credential = await tenant.client.createCredential({
  name: `Reference ${tenant.label} webhook`,
  type: 'httpHeaderAuth',
  fields: { name: 'X-Reference-Key', value: webhookSecret }
});

const document = (await tenant.client.getWorkflow(workflowId)).latestVersion.document;
const webhook = (document.nodes ?? []).find((node) => node.type === 'kilasflow.webhook');
webhook.parameters = { ...webhook.parameters, authentication: 'headerAuth' };
webhook.credentials = { httpHeaderAuth: credential.id };
// The whole document goes back minus its server-owned id, which the write
// schema refuses; listing fields one by one would drop the ones added later,
// such as tags.
const { id: _serverOwnedId, ...editable } = document;
await tenant.client.updateWorkflow(workflowId, editable);
await tenant.client.activateWorkflow(workflowId);
```

Activation is an owner action by default: it publishes a deployment-wide
endpoint, so no scope an editor session carries day to day grants it. A host
that wants its own customers to turn workflows on and off, or to publish a
revision, says so when it mints the session: see
[publish and activate authority](#publish-and-activate-authority).

The webhook credential above needs no allowed domains: the trigger only checks
it against arriving requests. A credential a node *sends* is different. If the
workflow an end user edits calls out (an HTTP Request node, a chat model),
scope every credential it sends to the hosts it is for, with `allowedDomains`
on `createCredential`. An embed session may not save or run a document that
attaches an unscoped credential to a node that calls out, because a guest who
may edit the URL could otherwise aim the secret at a host of their own. OpenAI,
OpenRouter, Google, Telegram and WAHA credentials are scoped by default. See
[credentials in a confined caller's document](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document).

A Supabase account (`supabaseOAuth2Api`) gives whoever edits the workflow every
project the account can see, not only the one a node names. For an embedded
workspace use a `supabaseApi` credential, which is one project's key, or an
account with a single project.

### 3. Mint an embed session for the end user

The page holds no key. It asks its own backend, and the backend decides.
`EmbedSessions.Create` verifies the workflow exists in the tenant, but it
cannot know whether the user in front of this browser is entitled to it.
That check is yours, and in the reference host it is a registry lookup:
an unknown tenant slug answers 404 before any token exists.

```js
// The slug comes from your session, not from the request path alone —
// whoever maps "this user" to "this tenant" is the authorization check.
const session = await tenant.client.createEmbedSession({
  workflowId: tenant.workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin, // a server-side constant, never taken from request headers
  branding: tenant.branding,
  actor: { id: user.id, displayName: user.name } // optional: who is editing; the chat's questions need it
});
```

Minting is cheap, so mint per page load and re-check entitlement each
time. A default-length (fifteen-minute) token is also the point at which a
long editing session re-verifies the user is still allowed. Since
protocol v2 it does so without losing the user's work: sixty seconds before
expiry the editor posts `session-expiring`, the host mints a replacement and
hands it over with the SDK's `setSession`, and the editor swaps the token in
place instead of reloading (see
[the postMessage protocol](#the-postmessage-protocol-v2)).

#### Naming the user who acts

`actor` is optional. When the host names its user, KilasFlow signs the
actor into the token and records it as an `embed` actor on every revision
the session saves, every publish event it causes, and every manual run or
retry it queues. The version panel's revision list and publish timeline show
the name as "Ada Lovelace (embedded)", and the API returns it as
`actorKind: "embed"`, `actorLabel` (the display name) and `actorId` (your
identifier) on workflow versions, publish events and executions.

- `id` is your own stable identifier for the user: 1 to 128 letters, digits
  and `. _ - : @ | + / =`. Use an opaque identifier, such as a provider
  subject like `auth0|abc` or your own user id, not an email address. The API
  returns `actorId` to anyone who can read the workflow's history or
  executions, and the token's payload is signed but not encrypted, so
  whoever holds the token can read the id too. The editor never displays it.
- `displayName` is optional: at most 64 letters, digits, spaces and simple
  punctuation, without leading or trailing spaces. Anything outside those
  limits is refused with a 422 at minting, never truncated.
- A session minted without a display name, or without an actor at all, shows
  as "Embedded editor". Without an actor it still records `embed`, with no
  label: the trail says an embedded editor acted and invents no name.
- Read `actorKind` to tell who acted. The older `createdBy` field on versions
  and `actor` field on publish events carry the bare display name with no
  kind, so on their own they cannot tell a host's user from a KilasFlow
  user or an API key with the same name.
- The actor is host-asserted. KilasFlow signs it so the browser cannot change
  it, but never verifies it against an identity provider: it is attribution
  for the audit trail, not authentication, and it adds no scope. Your
  backend's entitlement check is still the authorization.
- The editor's Chat panel needs it for one thing: only the actor who started a
  chat run can answer the question a
  [Respond to Chat](/concepts/chat-trigger/#in-the-embedded-editor) node asks
  in it, and a session with no actor cannot answer any. Keep `id` the same in
  every token you mint for one user, or a refresh loses the open question.
- Mint a fresh session for each user. A token shared between two users
  attributes both users' work to whoever it names, and lets each answer the
  other's chat questions.
- A server older than this field refuses a mint body that carries `actor`
  with a 422, so upgrade KilasFlow before your host starts sending it.

#### Making every run from the editor a test run

`testRuns: true` in the mint makes every run the session queues a
[test run](/guides/test-runs/). Your node pack's requests then carry
`X-KilasFlow-Execution-Test: true`, and your API can refuse or fake what would
reach a customer. Only your own pack's requests are yours to stop: a built-in
node, such as HTTP Request or Data table, does its real work in a test run too,
so leave out of `allow.nodeTypes` what a trial must not touch. The person in the editor sees test mode on and cannot turn it
off. Workflow sessions only. A server older than this field refuses the mint
with a 422.

#### Publish and activate authority

What a session may do to the version production traffic runs is three
levels, each its own scope. None implies another, so the scopes above (read,
write, run) give an editor that saves and tests drafts and cannot change
what is live.

| Level | Scope | What the editor shows | What the server allows |
| --- | --- | --- | --- |
| Draft | `workflow:write` | Save, restore an older revision | Saving drafts and restoring. Publishing a revision is refused: "This embed session cannot publish a revision without the workflow:publish scope." |
| Publish | `workflow:publish` | Publish in the version panel, and Publish changes when an active workflow has a newer saved revision | Pinning a named revision as the version production traffic runs, which also turns the workflow on if it was off. It cannot take the workflow offline again. |
| Activate | `workflow:activate` | The activate/deactivate switch, Publish changes, and Unpublish in the version panel | Activating the latest saved revision and deactivating. Without the scope: "This embed session cannot change activation." |

Both `workflow:publish` and `workflow:activate` imply `workflow:read`, the way
write and run do, and neither implies write: a session minted with only one
of them can load the workflow and act on what is saved, but not edit it.
Activating from the embed reaches the same handler the dashboard's switch
does, so a workflow that uses a node the tenant may not use is refused with
the same `node.not_available` problem, and the latest revision is held to the
session's [confinement](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document)
first, exactly as a publish or a run is.

```js
// An editor whose user may also put their changes live.
await tenant.client.createEmbedSession({
  workflowId: tenant.workflowId,
  scopes: ['workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'],
  origin
});
```

Saving never changes what production traffic runs. While an active workflow's
latest revision is not the one it runs, the editor says so under its toolbar,
to every session; one with either scope also gets **Publish changes** there,
which saves first when there are unsaved edits and sends your page
`workflow-published`. To show the same in a list of your own, compare
`activeVersion.id` with `latestVersion.id` of a workflow that is `active`.

The two scopes are for embed sessions only. A scoped API key cannot be minted
with them: publishing and activation stay with the tenant-wide key.

#### What the editor may reference: confinement and `allow`

Scopes bound which endpoints a session may call. Its **confinement** bounds
what the document it saves or runs may reference: the credentials its nodes
attach, the data tables a Data table node addresses, and the workflows an
Execute Sub-workflow or Workflow Tool node calls. The document is checked
against it on every save, publish, activation, restore, run and retry.

By default the confinement is derived at mint from the revision the
workflow's owner published, or the latest draft if nothing was ever
published: whatever that revision uses, plus the workflow itself so it may
call itself. A blank workflow references nothing, so an end user who builds a
new automation inside the embed cannot pick the credential or data table you
provisioned for their organisation. `allow` widens it:

```js
await tenant.client.createEmbedSession({
  workflowId: tenant.workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin,
  allow: {
    credentials: [tenant.crmCredentialId], // these ids...
    datastores: [tenant.contactsTableId],
    workflows: 'tenant' // ...or every one of the tenant's
  }
});
```

- Each kind is optional and is either a list of ids or the string
  `"tenant"`. The token carries the union of the derived set and what you
  declared. Leave `allow` out and the session gets exactly the derived set,
  as before.
- Every id is checked against the minting tenant before a token exists. An
  id the tenant does not own answers `404`, whether nobody stored it or
  another tenant did, and nothing is minted.
- `"tenant"` opens that whole kind of this tenant. It travels in the token as
  a flag, not as a list of ids, so it also covers resources created after the
  mint. Only a tenant-wide key or a dashboard user may declare it. A caller
  confined to part of the tenant, such as a scoped key or a key bound to one
  workflow, is refused with a `403`.
- At most 50 ids per kind, because the ids travel in the token on every
  request. For more than that, use `"tenant"`.
- A declared data table is granted by its id and by the name it has at mint,
  so a node that addresses it By Name passes too.
- `allow` is for workflow and [workspace](#a-customers-folder-in-the-browser-workspace-sessions)
  sessions. On a datastore session it is a `422`.
- The embedded credential picker lists exactly the credentials the
  confinement grants: the derived ones plus the declared ones, or every
  credential in the tenant under `"tenant"`. A new node that needs a credential
  starts with it when only one of them fits.
- The embedded data table picker, and the column list of the table chosen, work
  the same way for a session with `workflow:write`. Any other session is shown
  no table.
- `allow.nodeTypes` works the other way round: it narrows the node picker to
  the types you list (exact types or a prefix ending in `*`, at most 100), and
  a document with any other type is refused. The published revision's own
  types and the sticky note are always added. Leave it out for the whole
  catalogue. See [Limiting which nodes the editor
  offers](/guides/embed-sessions/#limiting-which-nodes-the-editor-offers).
- A server older than this field refuses a mint body that carries `allow`
  with a `422`, so upgrade KilasFlow before your host starts sending it.

What `allow` does not change:

- No session may create, list, rename, clear or drop a data table, and no
  node may choose its data table or sub-workflow with an expression.
- No session may use a KilasFlow node, which reaches the whole workspace, or a
  [Coding Agent](/guides/coding-agent/) node, which starts a program on the
  server's machine. That holds even when the published revision has one.
- A credential with no allowed domains is still refused on a node that sends
  requests, whatever the grant, because the guest can edit the URL. See
  [credentials in a confined caller's document](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document).
- A workflow that a granted Execute Sub-workflow or Workflow Tool node calls
  runs with its own document, so it uses whatever credentials and data tables
  that workflow uses. Granting `workflows: 'tenant'` lends the guest every
  workflow in the tenant as a building block. List ids when that is too much.
- A declared grant can outlive its session. Later sessions derive their
  confinement from the published revision, or from the latest draft while
  nothing has been published. So a revision that uses a declared credential
  becomes the source of the next session's grant once it is published (with
  `workflow:publish` or `workflow:activate`), or as soon as it is saved on a
  workflow that has never been published. If several of your users share one
  workflow but are entitled to different resources, give each user their own
  workflow instead.

A document that reaches outside the confinement is refused with a `403`
problem, and its `detail` names every offending node, separated by `; `:

```text
this embed session cannot use that workflow document: node "Collect" attaches credential cred_8f2c, which this embed session was not granted
```

The other lines it can carry name a data table (`node "Lookup" addresses
data table ds_41, which this embed session was not granted`, or `addresses
the data table named "Leads"` for a By Name locator), a called workflow
(`node "Delegate" calls workflow wf_17, which this embed session was not
granted`), a table operation (`performs the data table operation "list", and
an embed session cannot manage data tables`), an expression target, or an
unscoped credential. A `403` on a save means the session's grant is narrower
than your editor assumed. Mint the next session with the resource in
`allow`, or publish a revision that uses it.

### 4. Mount the editor, watch the run

Install the SDK in the host with `npm install @kilaslab/flow-sdk`. The install
options, entry points and protocol are [Using the host SDK](/guides/sdk/).

```js
import { mountWorkflowEditor, subscribeExecutionEvents } from '@kilaslab/flow-sdk/browser';

const editor = mountWorkflowEditor({
  container: document.getElementById('editor'),
  baseUrl: session.baseUrl,
  session, // fetched from your own backend
  onEvent(event) {
    if (event.type === 'execution-started') {
      subscribeExecutionEvents({
        baseUrl: session.baseUrl,
        executionId: event.executionId,
        onEvent: (execution) => console.log(execution.type, execution.nodeId),
        // A minter, not a string: tickets are single-use and live for
        // seconds, so the SDK calls it before every connect and resumes
        // after the last event received.
        ticket: async () => (await (await fetch(`/api/${slug}/stream-ticket?executionId=${event.executionId}`)).json()).ticket
      });
    }
  }
});
```

The iframe fills its container, so give the container a height. The other
options are `workflowId` (the session's own by default), `executionId`
([a past run instead of the editor](#execution-history-the-run-list-and-a-runs-trace)),
`locale` ([the editor's language](/guides/white-label/#localisation)), `title` and
`className` for the iframe, `onError`, and the two timeouts
`handshakeTimeoutMs` and `commandTimeoutMs`, 15 seconds each. Call
`editor.unmount()` when the page is done with the editor.

The handshake is origin-checked both ways: the editor announces itself,
and only then is the token posted, to the editor's exact origin and never
to `'*'`. A handshake that does not complete in fifteen seconds calls
`onError`; tearing the iframe down is the host's decision.

#### React, Vue and Svelte components

Most hosts write the same wrapper around `mountWorkflowEditor`: mount on
effect, unmount on cleanup, forward events, swap the token before it expires.
The repository ships that wrapper for React (`sdk-react/`,
`@kilaslab/flow-react`), Vue 3 (`sdk-vue/`, `@kilaslab/flow-vue`) and Svelte 5
(`sdk-svelte/`, `@kilaslab/flow-svelte`). Each is released to npm on its own, and
`0.2.0` is the first version of all three: `npm view @kilaslab/flow-react version`
prints the newest one on npm. If npm answers `E404`, or you need what `main` has
ahead of it, install from a checkout: run `pnpm install && pnpm build` in `sdk/`
and then in the wrapper's directory, and in your app
`npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-react`.

All three take the mount options as props, and all three have `refreshSession`: a
function that mints a new session on your backend. The component calls it on
`session-expiring` and `unauthorized` and hands the result to the open frame,
so the reader's canvas survives the token's expiry with no other host code. A
new `session` prop for the same workflow is handed over the same way; a session
for another workflow, or a change to `baseUrl`, `workflowId`, `executionId`,
`locale` or the list's `filters`, remounts the frame. The frame is always
handed a plain copy of the session, so one kept in Vue `reactive()`/`ref()` or
Svelte `$state` works; the Svelte component also hands over a write into a
`$state` session in place (`session.token = fresh`), while React and Vue hand
over only a new session object.

```tsx
import { useRef } from 'react';
import { KilasFlowEditor, type KilasFlowEditorHandle } from '@kilaslab/flow-react';

export function WorkflowPage({ session }) {
  const editor = useRef<KilasFlowEditorHandle>(null);
  return (
    <>
      <button onClick={() => editor.current?.save()}>Save</button>
      <KilasFlowEditor
        ref={editor}
        baseUrl={session.baseUrl}
        session={session}
        refreshSession={() => fetch(`/api/${slug}/embed-session`, { method: 'POST' }).then((r) => r.json())}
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
import { KilasFlowExecutions, type EmbedSessionHandle } from '@kilaslab/flow-vue';

const props = defineProps<{ session: EmbedSessionHandle & { baseUrl: string } }>();
const selected = ref<string | null>(null);
const refresh = () => fetch(`/api/${slug}/embed-session`, { method: 'POST' }).then((r) => r.json());
</script>

<template>
  <KilasFlowExecutions
    :base-url="props.session.baseUrl"
    :session="props.session"
    :filters="{ status: 'failed' }"
    :refresh-session="refresh"
    @execution-selected="(event) => (selected = event.executionId)"
    style="height: 480px"
  />
</template>
```

React takes one callback per event (`onReady`, `onWorkflowSaved`,
`onWorkflowPublished`, `onExecutionStarted`, `onExecutionFinished`,
`onDirtyChange`, `onSessionExpiring`, `onUnauthorized`, `onExecutionSelected`,
`onEditorError` for the frame's own `error` event) plus `onEvent` for all of
them; Vue emits the same events under the SDK's names (`@workflow-saved`,
`@dirty-changed`, `@editor-error` and so on) plus `@event`. `onError` /
`@error` is the component's own failure: a refused mount (a datastore session),
a handshake timeout, or a `refreshSession` that threw. A `ref` on the editor
reaches `save()`, `run()` and `focusNode(id)`. Under React's StrictMode the
double mount leaves exactly one frame and one message listener.

Svelte takes React's callback names as callback props (`onWorkflowSaved`,
`onError` and so on), as Svelte 5 components do, and `bind:this` on the editor
reaches `getIframe()`, `save()`, `run()` and `focusNode(id)`. The package
ships `.svelte` sources under the `svelte` export condition, compiled by your
SvelteKit or Vite build.

```svelte
<script lang="ts">
  import { KilasFlowEditor, type EmbedSessionHandle } from '@kilaslab/flow-svelte';

  let { session }: { session: EmbedSessionHandle & { baseUrl: string } } = $props();
  let editor: KilasFlowEditor | undefined = $state();
  const refresh = () => fetch(`/api/${slug}/embed-session`, { method: 'POST' }).then((r) => r.json());
</script>

<button onclick={() => editor?.save()}>Save</button>
<KilasFlowEditor
  bind:this={editor}
  baseUrl={session.baseUrl}
  {session}
  refreshSession={refresh}
  onExecutionFinished={(event) => console.log(event.executionId, event.status)}
  onError={(error) => console.error(error)}
  style="height: 640px"
/>
```

#### The postMessage protocol, v2

The channel between host and frame is a versioned protocol. The frame
announces its version with `kilasflow:embed-ready` (`protocol: 2`), and the
SDK exports `EMBED_PROTOCOL_VERSION` for the version it speaks. Every
message in both directions names an exact target origin, and every message
received is checked against `event.origin` (and, on the host side, that it
came from the iframe itself) before its payload is read.

Frame → host events:

| Message | When |
| --- | --- |
| `ready { protocol }` | the frame loaded and completed the handshake |
| `workflow-saved { revision }` | a save (or restore) stored a revision |
| `workflow-published { versionId, revision }` | a revision was pinned as the one production traffic runs |
| `execution-started { executionId }` | a run was queued |
| `execution-finished { executionId, status }` | a run the editor follows reached a terminal state. A chat run waiting for the user's answer is not over: this comes after the answer, or with `cancelled` when the user resets the chat. A question that ends at its own time limit is not followed further |
| `dirty-changed { dirty }` | the canvas gained or lost unsaved edits; a host's leave-guard reads this |
| `session-expiring { expiresAt }` | sixty seconds before the token expires |
| `unauthorized` | the server refused the token; only a new session recovers |
| `execution-selected { executionId }` | the reader opened a run in the embedded run list |
| `error { code, message }` | a load, save or run failed (`code` names the family) |

Host → frame, beyond the one `kilasflow:embed-session` of the handshake:

- **A second `kilasflow:embed-session`** is a token refresh. The frame
  re-attaches the token in place: the editor is not reloaded, and the
  canvas, selection and viewport survive. The mount message carries
  `expiresAt`, which is what the frame's `session-expiring` warning is
  scheduled from; the SDK's `editor.setSession(newSession)` posts it.
- **Commands** (`editor.save()`, `editor.run()` and
  `editor.focusNode(nodeId)`) post `kilasflow:command { requestId, command }`,
  and the frame answers `kilasflow:command-result { requestId, … }` to the
  host's verified origin. The SDK resolves the promise on that reply:
  `{ ok: true, saved, dirty, revision? }` from `save`,
  `{ ok: true, executionId, status }` from `run` (which settles at the run's
  terminal state; watch the events for progress), and a refusal carries
  `{ ok: false, code, message }` (`forbidden`, `conflict`, `unknown-node`,
  …). When the graph starts at a chat, `run` opens the Chat panel instead and
  its `executionId` is null, as it is when `branding.hideRun` is set. `save` and `focusNode` reject after 15 seconds
  without a reply; `run` waits as long as the run does, unless you set
  `commandTimeoutMs`. Commands sent to a frame that announced protocol 1 are
  rejected by the SDK immediately rather than left hanging.

An older host against a newer frame keeps working: the frame ignores fields
it does not read, and everything version 2 added is additive.

**Language.** `mountWorkflowEditor({ locale })` decides which language the
editor's own chrome renders in, and the frame stamps `<html lang>` from it.
The tag is checked against the catalogs the editor ships, so one it does not
carry is ignored and the editor stays in its base locale rather than failing
the handshake: naming a language the deployment does not have cannot break
the host's page. It also outranks whatever language a reader previously picked
on the editor's origin, which matters because the embed frame shares that
origin with the dashboard.

#### Execution history: the run list and a run's trace

The same session can show the workflow's past runs, so a host does not have to
build its own history page:

```js
import { mountExecutions, mountWorkflowEditor } from '@kilaslab/flow-sdk/browser';

// The run list: status and trigger filters, "Load more" paging, newest first.
const runs = mountExecutions({
  container: document.getElementById('runs'),
  baseUrl: session.baseUrl,
  session,
  filters: { status: 'failed' },
  onEvent(event) {
    if (event.type === 'execution-selected') console.log('opened', event.executionId);
  }
});

// Or one run's trace on its own, read-only, in place of the editor.
const trace = mountWorkflowEditor({
  container: document.getElementById('trace'),
  baseUrl: session.baseUrl,
  session,
  executionId: 'exec_…'
});
```

`filters` is where the list opens; the reader can change it. `status` is one of
`queued`, `running`, `cancelling`, `waiting`, `succeeded`, `failed` and
`cancelled`, and `trigger` one of `manual`, `webhook`, `schedule`, `poll`,
`hostEvent`, `tool` and `subworkflow`.

`mountExecutions` loads `/embed/{workflowId}/executions`; choosing a run opens
its trace in the same frame and emits `execution-selected`. The trace, at
`/embed/{workflowId}?execution={id}`, shows the run's status, trigger and
timing, the graph it ran with the run drawn over it, and each node's input and
output, AI calls and console. Both carry the host's branding and locale, and
neither offers Stop, Retry or Delete; they answer the editor's commands with
`{ ok: false, code: 'unavailable' }`.

The confinement is the server's, not the frame's. A session may list only its
own workflow's runs, and a run of another workflow or tenant answers 404: the
trace shows a not-found card and emits `error` with `code: 'not-found'`. A run
that is still going is re-read every two seconds until it finishes, because the
live event stream cannot carry the embed token.

### 5. Fire the webhook, observe the execution

The browser never touches the webhook secret. The page calls the
backend, the backend delivers server-to-server, waits for the run to
finish, and answers with the outcome:

```js
const delivery = await fetch(kilasflowUrl + tenant.webhookUrl, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', 'X-Reference-Key': tenant.webhookSecret },
  body: JSON.stringify({ email, plan: 'trial' })
});
const receipt = await delivery.json();
// Immediate mode (the default) acknowledges with n8n's own body and no run id:
// {"message":"Workflow was started"}. The one answer that does carry one is a
// repeat of the same delivery: { executionId, status, duplicate: true }.
```

The host then finds the run. The better way is to have the trigger answer from
its graph: set the Webhook node's `responseMode` to `responseNode` and put a
Respond to Webhook node first that returns `{{ $execution.id }}`, so the
delivery answers with the run id and the workflow carries on
([Trigger workflows from your app](/guides/trigger-workflows/#what-the-caller-gets-back)).
The fallback, which the reference host uses, is to list the workflow's
executions through the tenant's own client and take the newest. That can pick
the wrong run when two deliveries land together. With the id, the host polls
`getExecution` until the status is terminal, or follows the stream
([Get notified of results](/guides/get-notified/)). Ticket minting and execution
polling both re-check that the execution belongs to the tenant's workflow
first, because a ticket for another customer's run would be a cross-tenant read.

### Host events: one publish, every listening workflow

The webhook above is the right shape when one workflow owns one endpoint. Some
hosts raise **domain events** (a message received, a contact tagged, a
booking created) and want *every* workflow listening for one to run. They have a
better path: publish the event, let KilasFlow fan it out.

```js
const outcome = await tenantClient.publishEvent(
  { eventId: message.id, type: 'message.received', payload: message },
  { idempotencyKey: `message:${message.id}` }
);
// outcome.matched: [{workflowId, executionId}] — what ran
// outcome.filtered: [{workflowId, reason}] — duplicates and deactivations
```

This is the recommended host → workflow path, for three reasons a webhook
cannot match (the full comparison with webhooks and the run API is [Trigger
workflows from your app](/guides/trigger-workflows/)). One request reaches every
active workflow whose event trigger lists the type, where a webhook route is per
workflow and `POST /workflows/{id}/run` is per workflow too. A run call also
executes the latest revision, ignoring activation, which is not what production
traffic should do. Each matched workflow runs its **active** revision, started
from the trigger that heard the event. And the publish is idempotent: an
`Idempotency-Key` (or the event's own `eventId`) answers a retry with the
first outcome, and per workflow the `eventId` collapses a retried publish
within a five-minute window even when the two carries different keys.

Before you publish, you can ask which event types anyone listens for, with
`listEventSubscriptions` ([publish only what someone listens
for](/guides/trigger-workflows/#publish-only-what-someone-listens-for)).

Workflows subscribe with the built-in **Host Event** trigger, whose picker
lists the event types a node pack on the server declares. The host's own
product pack is the usual author, and [the pack
guide](/guides/node-authoring/) shows the catalogue that also gives the
editor a schema and a sample per event. The pack can also be [a trigger with your
product's name](/guides/node-authoring/#a-trigger-for-your-own-product), or opt a
webhook trigger's events in with the same catalogue. The trigger item is the event document,
`{type, payload, occurredAt, eventId}`, so a workflow branches on
`{{ $json.type }}` and reads `{{ $json.payload }}`.

### Host metadata: your own labels on a workflow

A host usually needs to tie a workflow back to something of its own: the
rule in its product that the workflow implements, the folder a customer filed
it in, a flag such as "this workflow takes over the reply". Keep that on the
workflow as **host metadata**, a string-to-string map that KilasFlow stores
and hands back but never interprets:

```js
const workflow = await tenantClient.createWorkflow({
  ...document,
  metadata: { externalRef: rule.id, folder: 'sales', 'acme:takesOverReply': 'true' }
});

await tenantClient.setWorkflowMetadata(workflow.id, { externalRef: rule.id, folder: 'archive' });

const sales = await tenantClient.listWorkflows({ metadata: { folder: 'sales' } });
const takeovers = await tenantClient.listWorkflows({ metadata: { 'acme:takesOverReply': true } });
```

- **Where it is set.** In the create body, or with `PUT
  /workflows/{id}/metadata` (`setWorkflowMetadata`), which replaces the whole
  map; `{}` clears it. Only the tenant's own key, or the dashboard, may set
  it. An embed session and a scoped key (an agent token) are refused with
  `403`, on that route and on a create body that carries `metadata`: the
  host may route its own traffic by these labels, and a credential handed to
  a customer's browser or to an agent must not be able to re-route it.
- **Who sees it.** Every workflow read and list row with the tenant's key or
  a scoped key carries `metadata`. An embed session never sees it: the map is
  the host's, and the session is its customer's.
- **Not part of the document.** A save neither carries nor changes it,
  setting it appends no revision, and restoring an old revision does not roll
  it back. Duplicating a workflow copies it; importing and exporting n8n JSON
  do not carry it.
- **Filtering.** `GET /workflows?metadata=key=value` keeps the workflows whose
  key holds exactly that value, and `?metadata=key` the ones that have the key
  at all. Repeat the parameter to require several; all must match. Keys and
  values compare exactly, case included.
- **Events.** Each entry of a `publishEvent` answer, matched or filtered,
  carries that workflow's `metadata`, so a host acts on its own labels
  without a second lookup.
- **Limits.** At most 32 keys; each key 1 to 64 characters from `A-Z a-z 0-9
  _ . : -`; each value at most 512 bytes; at most 8 KiB as JSON. A breach is
  a `422` whose `errors[].location` names the key, such as
  `body.metadata.folder`. Prefix your own keys (`acme:…`) if more than one
  system writes them.

### A customer's folder in the browser: workspace sessions

When your product shows a customer the folder of workflows they own and lets
them add to it, mint a **workspace session** for that folder instead of
listing the folder from your backend. It names one metadata key and one exact
value, and reaches only the workflows whose metadata holds that pair:

```js
// Backend: after checking this user may see this customer's folder.
const session = await tenantClient.createEmbedSession({
  workspace: { key: 'folder', value: customer.folderId },
  scopes: ['workflow:read', 'workflow:write'],
  origin,
  allow: { nodeTypes: customerNodeTypes } // the same list as the editor sessions
});

// Browser: the page calls the API with the token itself.
const headers = { 'X-KilasFlow-Embed': session.token, 'Content-Type': 'application/json' };
const list = await fetch(`${baseUrl}/api/v1/workflows`, { headers }).then((r) => r.json());
```

- It may **list** and **read** the folder's workflows (`workflow:read`), and
  **create** a workflow and **duplicate** one of the folder's
  (`workflow:write`). Nothing else: no save, run, publish, activate, delete,
  import, executions or node catalogue.
- A workflow outside the folder answers `404`, the same as one that does not
  exist. A `?metadata=` filter is refused; the folder is the filter.
- A create is filed in the folder by the server, and its document is held to
  the session's `allow`, like a save. A create body that carries `metadata` is
  refused, and a duplicate keeps only the folder's pair, not your other labels.
- Its `embedUrl` is empty. To open a workflow of the folder, your backend mints
  a workflow session for that id and mounts the editor with it.

The full contract, with the refusal texts, is [workspace
sessions](/guides/embed-sessions/#workspace-sessions).

## What runs where

Backend calls carry the tenant key; browser calls carry the embed token.
The middleware enforces the split, and anything not listed for the token
is refused by default: a route added tomorrow is denied
until somebody deliberately permits it.

| Call | Credential | Notes |
| --- | --- | --- |
| Create / update workflow | API key | Provisioning is a backend action |
| Set host metadata | API key | Refused to embed sessions and scoped keys; an embed session does not see it either |
| Store / manage credentials | API key | Values are never returned to a picker beyond names |
| Activate / deactivate | API key, or embed token | An embed token needs `workflow:activate`, minted on purpose; no other scope grants it |
| Publish a revision | API key, or embed token | An embed token needs `workflow:publish`; `workflow:write` alone is refused |
| Import workflow | API key | Refused to embed sessions outright |
| Delete workflow | API key | Refused to embed sessions outright |
| Mint embed session | API key | The backend's authorization decision |
| Mint stream ticket | API key | After checking the execution is yours |
| Manage datastores | API key | Provisioning and schema stay with the backend key. No embed scope grants them, ever |
| Load / save the one workflow | Embed token | Needs `workflow:read` / `workflow:write` |
| List, read, create and duplicate in one folder | Workspace embed token | Needs `workflow:read` / `workflow:write`; no save, run or editor |
| Run the one workflow | Embed token | Needs `workflow:run` |
| List and call [tools](/guides/agent-tools/) | API key | Your backend calls them for your AI agent; refused to embed sessions |
| Publish a host event | API key | Fans out across the tenant's workflows, so it is backend work; refused to embed sessions and scoped keys |
| List executions of the one workflow | Embed token | Needs `workflow:read`, with `workflowId` equal to the session's |
| Read one datastore's rows | Embed token | Needs `datastore:read` on a session minted for that datastore |
| Write one datastore's rows | Embed token | Needs `datastore:write`, which implies `datastore:read` |
| Watch an execution stream | Stream ticket | Single-use, seconds-lived, spent as `?ticket=` |
| Deliver to a webhook | Webhook credential | The trigger's header or basic check, no KilasFlow identity |

## What the embed token is not

- **One subject: a workflow, a datastore or a folder.** A workflow session reaches
  only its workflow. Every request outside it is refused as scoped to a
  different workflow, including listing all workflows, which would
  otherwise enumerate the tenant. A datastore session reaches only its
  datastore's definition and rows, and reads any other datastore as
  unknown (404) rather than as forbidden, so it never learns siblings
  exist. A workspace session reaches only the workflows of its metadata
  folder, the same way. Mint a session per subject; a token never names
  two.
- **One exact origin.** `scheme://host[:port]`, no wildcards, no suffix
  match: trusting "anything under this domain" is the loophole a
  subdomain takeover walks through. The origin is re-checked on every
  request, not only at mint, so a host serving from two domains lists
  both. The editor iframe is the one other caller: KilasFlow serves it,
  so its saves and runs carry KilasFlow's own origin. Those pass only
  with the `X-KilasFlow-Embed-Parent` header the frame sets from the
  host origin it verified during the handshake, and only when that is
  the origin the token was minted for. The frame sends that header on
  every request, its reads included, and a header naming any other
  origin is refused whether or not the request carries an `Origin`, so
  an editor that another page frames and hands your token can neither
  read, save nor run with it. A request with neither an `Origin` nor an
  `X-KilasFlow-Embed-Parent` header skips the per-request check:
  browsers leave `Origin` off same-origin reads, and a non-browser
  client can leave both off anything.
- **Minutes, not hours.** Fifteen by default (an operator changes the
  default with `embed.session_ttl`), thirty maximum; a longer request is
  clamped, not refused. The setting is a default, not a ceiling: a host
  that passes `ttlSeconds` still gets the lifetime it asked for, up to the
  thirty-minute cap, which no configuration raises. A configured default
  outside one second to thirty minutes is refused at startup rather than
  clamped. A leaked token stays useful only briefly, and minting another
  is the re-authorization point.
- **No delete, no import, and no publish or activate unless minted.**
  Deletion destroys the tenant's data and import creates workflows
  outside the session's single-workflow authority, so no scope grants
  either. Publishing and activation make a revision live, so each needs
  a scope the host mints on purpose (`workflow:publish`,
  `workflow:activate`). Each refusal names the reason rather than
  answering 404, because the caller is the host's own page and deserves
  a diagnostic.
- **Never a session cookie.** A request with no token at all passes the
  embed middleware untouched. Embedding confines a browser to one
  workflow; anything reachable by your users sits behind your own
  authentication first.

Two traps fail silently. `embed.allowed_origins`
is exact matching with no wildcards, and **an empty list disables
embedding entirely**. If an iframe never loads, check that setting first.
And sessions are bound at mint to
the tenant of the key that minted them: minting with the wrong
customer's client is a cross-tenant grant no browser check can undo.

## Branding: values, never markup

The editor renders inside your customer's page, so branding is a
validated value set the editor renders into elements it controls. There
is deliberately no way to pass CSS, HTML, or a script. What is
themeable, exactly:

| Field | Accepted | Rejected, and why |
| --- | --- | --- |
| `name` | Letters, digits, spaces, and `.,'&()-_` up to 60 characters | Anything else could escape its element |
| `logoUrl` | Absolute `https` URL | `data:` and `javascript:` URLs are the classic injection through a "safe" string field |
| `accent` | Hex, `oklch()`, `rgb()`, or a plain colour name | Anything that is not a colour literal |
| `hideRun`, `hideSave` | Booleans | They are presentation only: the server still enforces scopes, so hiding a control can never be the thing that stops an action |
| `theme` | `light`, `dark`, or `system` | Anything else. `system` follows the viewer's `prefers-color-scheme` and keeps following it while the editor is open. Omitted, the editor is dark, unless the viewer chose a theme in the KilasFlow dashboard in the same browser, in which case it follows that choice. A theme you name always wins over the viewer's |
| `fontFamily` | `default` (Atkinson Hyperlegible Next, served by KilasFlow), `system`, or `serif` | A font name or URL: a free-form family is how a remote font, and a request to a third party from inside the frame, would arrive |
| `radius` | Whole pixels from 0 to 16 | Anything else. It sets the corners of cards, nodes, menus and dialogs; controls get 60% of it and chips 40% |

`theme` switches the whole editor, the canvas included: its background, grid,
edges and ports read the same colour tokens as the rest of the interface, and
dialogs that open over the editor take the same palette. Both palettes pass
the product's contrast checks, and an `accent` is re-derived for the palette
it lands in.

`accent` is one colour, and the editor derives every accent use from it:
the primary button with its hover and pressed shades, links, the keyboard
focus ring, and the selection of canvas nodes and list rows. The text on an
accent-filled button flips between near-black ink and white depending on how
light the accent is, so it stays readable on any colour you pass. Status
colours (success, warning, error, running) never take the accent.

### Deployment defaults

An operator may set `branding.name` and `branding.logo` to the values an
embedded editor carries when the session that opens it names none. Values the
host passes win field by field; an empty value cannot blank a deployment
default, so a deployment hosting more than one brand leaves both settings empty
and passes everything per session.

Both sets of values pass the same validation, the deployment's at boot and the
host's at mint. So a logo the editor could never render stops the server
instead of refusing every session a host asks for. The merged values come back
in the mint response's `branding` field, which means the host has to forward
that response to its page the way the [reference host](https://github.com/kilaslab/kilas-flow/blob/main/sdk/examples/reference-host/server.mjs)
does; a session handle built by hand carries no branding. The operator
dashboard does not read these settings: it keeps its own name, logo and icon,
and only the embedded editor a host's end users see is white-labelled.

## The datastore path

Each tenant provisions its own datastore with its own key. The catalogue
lookup clauses on tenant and id together, so naming another tenant's
datastore answers 404. The host relies on that isolation rather than
reimplementing it:

The SDK has a method for every datastore operation, from `createDatastore`
and `addDatastoreColumn` to `listDatastoreRows`, `insertDatastoreRow` and
`upsertDatastoreRow` ([Using the host SDK](/guides/sdk/)). The calls below use
the REST endpoints so the wire shape is visible. The backend key provisions
and writes with full authority. A browser never holds it: to
let an embedded surface touch rows, the backend mints a datastore session
instead of a workflow one:

```js
const session = await tenant.client.createEmbedSession({
  datastoreId: id,
  scopes: ['datastore:read', 'datastore:write'],
  origin // a server-side constant, never taken from request headers
});
// -> 201 { token, embedUrl: '/embed/datastores/<id>', datastoreId, scopes, origin }
// A datastore session opens the data table grid (mountDatastore, below) and
// never the editor: mountWorkflowEditor refuses it outright.
```

That token reads the one datastore's definition and rows (the CSV export
included), writes rows with `datastore:write` (insert, upsert, increment,
update, delete, imports and the files of file cells), and reaches nothing else:
other datastores read as unknown, workflow routes stay forbidden, and listing,
creating, renaming, dropping or clearing a table, or changing its columns,
stays with the backend key. The full list is
[Datastore sessions](/guides/embed-sessions/#datastore-sessions).

### The embedded data table grid

A host that would rather not build its own grid mounts the table instead. The
grid is the dashboard's own data table view, inside the embed frame and under
the session's branding:

```js
import { mountDatastore } from '@kilaslab/flow-sdk/browser';

const grid = mountDatastore({
  container: document.getElementById('table'),
  baseUrl: 'https://flows.example',
  session, // the datastore session above, as the browser received it
  locale: 'id',
  onEvent(event) {
    if (event.type === 'rows-changed') refreshMyCounts(event.change, event.count);
    if (event.type === 'session-expiring') fetchNewSession().then(grid.setSession);
    if (event.type === 'error') console.warn(event.code, event.message);
  }
});
// After the backend changed rows through the API:
await grid.refresh();
```

- **What it shows.** The table's columns (`id`, the user columns, `createdAt`,
  `updatedAt`) under readable titles, so `full_name` is "Full name" and
  `createdAt` is "Created" in the reader's language. A UUID is cut to its first
  eight characters with the whole value on hover. Rows are paged by the server's cursor with
  "Load more" and the matching total, a search box over the text columns,
  condition filters, sort by a column header, and CSV export.
- **Filters** are the API's own filter model: each condition is a column, an
  operator (`eq`, `neq`, `ilike` and `like` as "contains", `gt`, `gte`, `lt`,
  `lte`, `isEmpty`, `isNotEmpty`, offered by the column's type) and a value,
  joined by all or any. The search box joins them as a nested OR group, so the
  request carries one `filter` JSON parameter. Filters on several levels of
  groups are an API feature the grid does not draw.
- **Writes** need `datastore:write`: editing a cell inline, adding a row,
  deleting the selected rows and importing CSV. With `datastore:read` alone the
  grid is read-only, and its brand bar, when it has one, says so. Column changes are never
  offered: no embed session may change a table's schema.
- **Confinement.** The frame accepts only a datastore session for exactly the
  table its URL names. A workflow session, a workspace session or a session
  for another table is refused with an error card before the grid mounts, and
  `mountDatastore` refuses the same mistakes before it creates an iframe. The
  server's datastore confinement is what holds either way: every other
  table reads as unknown.
- **Branding** is the editor's: `name` and `logoUrl` in the brand bar,
  `accent`, `theme`, `radius` and `fontFamily` across the grid and its dialogs,
  with the deployment's defaults filling what the session leaves blank.
- **Events** (`DatastoreEvent`): `ready`, `rows-changed` with `change`
  (`inserted`, `updated`, `deleted`, `imported`) and `count` after the server
  accepted a change, `error` with `code` (`not-found`, `load-failed`,
  `write-failed`), and the session's `session-expiring` and `unauthorized`.
  Every event names the table as `datastoreId`.
- **Commands:** `refresh()` rereads the table, keeping the reader's filters
  and sort, and answers `{ ok: true }`, or `{ ok: false, code:
  'refresh-failed' }` when the table could not be reread (the grid shows
  why). A condition on a column that has since been renamed or dropped is
  dropped from the query rather than failing it. The handshake is protocol v2's, with `datastoreId` where the
  editor carries `workflowId`.
- **Sandbox.** The iframe gets the editor's sandbox plus `allow-downloads`,
  because the CSV export is a download.

The React, Vue and Svelte packages wrap the grid as `<KilasFlowDatastore>`,
beside the editor and the run list: the same session refresh (`refreshSession`),
the events as callbacks (`onRowsChanged`, `onGridError` for the grid's own
`error` event; `@rows-changed` and `@grid-error` in Vue) and `refresh()` on the
component's handle.

### The datastore API from the backend

```js
const created = await api('POST', '/datastores', {
  name: `reference-${slug}`,
  columns: [
    { name: 'email', type: 'string' },
    { name: 'plan', type: 'string' }
  ]
}); // -> 201 { id, name, columns } + Location

await api('POST', `/datastores/${id}/rows`, { values: { email, plan: 'trial' } });

await api('GET', `/datastores/${id}/rows?limit=25&columnName=email&condition=eq&value=${email}`);
```

Rows carry `id`, `createdAt`, and `updatedAt` beside the user columns.
Filters come in two spellings of one model: the query string zips
repeated `columnName` / `condition` / `value` triples (`match=any|all`),
while bulk update, delete, and upsert take the JSON envelope
`{type, filters: [{columnName, condition, value}]}`. Conditions are `eq`,
`neq`, `like`, `ilike`, `gt`, `gte`, `lt`, `lte`, `isEmpty`,
`isNotEmpty`. Column types are `string`, `number`, `boolean`, `date`, `integer`,
`decimal`, `dateOnly`, `options`, `json`, `reference` and `file`; what each one
stores and which conditions it takes is in [Data
tables](/guides/data-tables/#column-types).

Writing from inside a workflow uses the Data table node
(`kilasflow.datastore`) rather than the service API. An insert names the
table by id and maps the columns:

```json
{ "resource": "row", "operation": "insert",
  "dataTableId": { "__rl": true, "mode": "id", "value": "<datastore-id>" },
  "columns": { "mappingMode": "autoMapInputData" } }
```

Manual mapping sets `mappingMode` to `defineBelow` with the column values
as the object. The node exists today. The reference host writes its signup row
from the host side with the service API, which is the other valid choice, and
either way the table id is the per-tenant datastore the backend provisioned.

## The two failure modes that matter

1. **Minting for a workflow the user does not own.** The server checks
   the workflow exists in the tenant; only your backend knows the user
   is entitled to it. Do the lookup against your own session data on
   every mint. The reference host's registry check is the whole
   pattern, three lines, and there is no SDK flag that replaces it.
2. **Sending a token to an origin you did not verify.** The mint origin
   and the iframe target are both exact constants in backend code.
   Never reflect a request `Origin` header into either: whoever
   controls that header receives your customer's token.

## Operator checklist

- An owner account, so that the server asks for a sign-in: created in the
  browser, with `kilasflow -create-owner`, or by the bootstrap variables. On a
  server without a sign-in every request resolves to the shared `default` tenant
  and the keys below are theatre. `KILASFLOW_AUTH_ENABLED=true` makes sure of it
  whatever the database says.
- `KILASFLOW_AUTH_OPERATOR_KEY` set to a `kfa1_<hex>_<secret>` key, if your
  product provisions tenants itself. Tenant rows, their users and their
  first API keys are minted through it, and without it there is no API path
  to any of the three ([provisioning](/operate/tenants/)). Registration
  happens at boot and the log names it.
- `KILASFLOW_EMBED_SIGNING_KEY` exactly 32 bytes (base64, hex, or raw),
  or embedding answers 503.
- `KILASFLOW_EMBED_ALLOWED_ORIGINS` listing every origin that frames
  the editor, exactly. Empty fails closed, and same-app-different-domain
  needs every domain listed.
- `KILASFLOW_SERVER_PUBLIC_URL` set to the address browsers load
  KilasFlow from, whenever KilasFlow sits behind a proxy that rewrites
  `Host`. The editor iframe's saves and runs carry that origin. With the
  setting empty, KilasFlow works out its own origin from the request's
  `Host` and scheme (TLS or `X-Forwarded-Proto`), so a rewritten `Host`
  makes every save and run answer 403 "This embed session is not allowed
  from that origin." while loading still works.
- `KILASFLOW_SERVER_PUBLIC_URL` also set for any deployment that browsers
  reach but the internet does not. With it empty, KilasFlow takes its own
  origin from the request's `Host`, and a page that rebinds its own
  domain name to KilasFlow's private address sends that domain as `Host`,
  so its own requests read as the editor's.
- One `kfa1_…` key per customer, stored as hashes server-side, shown in
  full exactly once at creation. Rotate by minting the new key, building
  a new client with it, and directing new work at the new client;
  in-flight requests on the old client finish or fail with a 401 the
  caller already handles.
- Pin the server image tag and the SDK version together; the reference
  host's README shows the exact four-file setup with no repository
  checkout.
