# @kilaslab/flow-sdk

Host integration SDK for KilasFlow: workflow management, embedded editor
sessions, and typed execution events.

The SDK is a convenience layer over the documented REST API — never an
alternate source of state or authorization. It holds no cache, makes no
decision the server would not make, and grants no permission the API does not.

## Two entry points

They are separate on purpose, and nothing imports across the boundary.

| Import | Runs on | Needs a credential |
| --- | --- | --- |
| `@kilaslab/flow-sdk/server` | your backend | yes — the host's API key |
| `@kilaslab/flow-sdk/browser` | the page | no |

A browser bundle built from `/browser` cannot carry a server credential even by
mistake, because there is no import path from it to the server client.

## Backend: manage workflows and mint a session

```ts
import { KilasFlowClient } from '@kilaslab/flow-sdk/server';

const kilasflow = new KilasFlowClient({
  baseUrl: 'https://flows.example',
  apiKey: process.env.KILASFLOW_API_KEY // a `kfa1_…` key, tenant-scoped
});

const workflow = await kilasflow.createWorkflow({
  schemaVersion: 1, name: 'Onboarding', nodes: [], connections: [], settings: {}
});

const session = await kilasflow.createEmbedSession({
  workflowId: workflow.id,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.acme.example', // exact; no wildcards
  branding: { name: 'Acme Flows', accent: '#0ea5e9' }
});
```

## Operation surface

One thin, typed method per API operation — all 133 under `/api/v1` that a
backend can drive (the one exception is below), grouped here the way the
[API contract](https://github.com/kilaslab/kilas-flow/blob/main/docs/src/content/docs/reference/api-contract.md)
groups them. Every method takes an `AbortSignal` last, resolves `Promise<void>`
for 204 responses, and surfaces failures as `KilasFlowError` (RFC 9457) — except
the writes that can be retried safely, which take an
`IdempotentWriteOptions` object instead ([Retrying safely](#retrying-safely)).

| Group | Methods |
| --- | --- |
| Workflows | `listWorkflows`, `getWorkflow`, `listWorkflowWebhooks`, `listWorkflowTriggers`, `listenForWebhookRequest`, `getWebhookListen`, `stopWebhookListen`, `getWorkflowContract`, `createWorkflow`, `updateWorkflow`, `setWorkflowMetadata`, `deleteWorkflow`, `runWorkflow`, `runWorkflowDraft`, `activateWorkflow`, `deactivateWorkflow`, `listWorkflowVersions`, `getWorkflowVersion`, `publishWorkflowVersion`, `restoreWorkflowVersion`, `getWorkflowStaging`, `stageWorkflow`, `unstageWorkflow`, `promoteWorkflowStaging`, `rollbackWorkflow`, `listWorkflowPublishEvents`, `getWorkflowDiagnostics`, `validateWorkflowDocument`, `duplicateWorkflow` |
| Executions | `listExecutions`, `getExecution`, `getExecutionDocument`, `cancelExecution`, `retryExecution`, `deleteExecution`, `evalExpression`, `getExecutionBinary`, `executionEventsUrl`, `iterateExecutions` |
| Credentials | `listCredentialTypes`, `listCredentials`, `createCredential`, `getCredential`, `updateCredential`, `deleteCredential`, `testCredential`, `testCredentialPayload` |
| Auth and keys | `login`, `logout`, `getMe`, `listApiKeys`, `createApiKey`, `revokeApiKey`, `createStreamTicket` |
| Schedules | `listSchedules`, `createSchedule`, `updateSchedule`, `deleteSchedule`, `previewSchedule`, `listScheduleTimezones` |
| Overview | `getOverview` |
| Usage | `getUsage` |
| Endpoints | `listEndpoints`, `getEndpointsOpenAPI`, `getEndpointStats`, `listEndpointRequests`, `getEndpointHost`, `setEndpointHost`, `deleteEndpointHost`, `listEndpointHosts`, `removeEndpointHost`, `listEndpointKeys`, `createEndpointKey`, `deleteEndpointKey` |
| Variables | `listVariables`, `createVariable`, `updateVariable`, `deleteVariable` |
| Notifications | `listNotificationDeliveries` |
| Host events | `publishEvent`, `listEventSubscriptions` |
| Tools | `listTools`, `callTool` |
| Node catalogue | `listNodeTypes`, `nodeIconUrl`, `loadNodePropertyOptions`, `loadNodePropertySchema`, `getExpressionGrammar` |
| Interop | `importWorkflow`, `importWorkflows`, `convertWorkflowFragment`, `exportWorkflow` |
| Datastores | `listDatastores`, `createDatastore`, `getDatastore`, `getDatastoreEndpointWorkflow`, `renameDatastore`, `deleteDatastore`, `clearDatastore`, `addDatastoreColumn`, `renameDatastoreColumn`, `setDatastoreColumnUnique`, `deleteDatastoreColumn`, `listDatastoreRows`, `countDatastoreRows`, `getDatastoreRow`, `insertDatastoreRow`, `updateDatastoreRows`, `deleteDatastoreRows`, `upsertDatastoreRow`, `incrementDatastoreRows`, `iterateDatastoreRows`, `exportDatastoreRows`, `importDatastoreRows`, `getDatastoreImport`, `uploadDatastoreFile`, `downloadDatastoreFile`, `clearDatastoreFile`, `datastoreFilter`, `paginateCursor` |
| Tenants and accounts | `listTenants`, `createTenant`, `getTenant`, `updateTenant`, `deleteTenant`, `listTenantUsers`, `createTenantUser`, `disableTenantUser`, `enableTenantUser`, `setTenantUserPassword`, `createTenantApiKey`, `getTenantUsage` |
| Embed | `createEmbedSession` |
| System | `getHealth`, `getReady`, `getUpdates`, `checkUpdates` |

The tenant group is the operator surface: every method in it needs an API key
scoped to the operator tenant and reaches across customers, so a tenant's own
key — and every embed session — is refused by the server. A host that provisions
its customers from its own control plane uses these; a host that provisions them
out of band, the way `examples/reference-host` does, never calls them.

The operations only a person's browser can use have no method: answering a test
chat (`reply-to-execution-chat`), the page a new server opens with (`get-setup`,
`create-owner`), and `start-credential-oauth` (`POST
/credentials/{id}/oauth/start`), the Google Connect popup. The sign-in is bound
to the browser that starts it — the response sets an `HttpOnly` cookie that the
OAuth callback requires, and a backend client would keep that cookie in the
server process instead of the customer's browser — so only a browser can
complete one, in practice the dashboard in its own session. `createCredential` still creates the credential
record; the Connect step happens in the dashboard.

`convertWorkflowFragment` is the translator `importWorkflow` uses, without the
save: it answers the converted nodes, connections and the import report for n8n
JSON a customer pasted, so a host can show what it would become before it calls
`createWorkflow` or `updateWorkflow`.

`setWorkflowMetadata` replaces a workflow's host metadata — the host's own
key/value labels, such as an external reference or a folder — which
`createWorkflow` also takes as `metadata`. Only the tenant's own key may set
it; an embed session or an agent token gets 403. `listWorkflows({ metadata: {
folder: 'sales' } })` filters by it (a value of `true` matches any value), and
`publishEvent` answers each matched or filtered workflow with its metadata.

Two operations stream rather than answer JSON, so they are URL builders
instead of request methods: `executionEventsUrl` for the live SSE stream
(spend a `createStreamTicket` ticket as `?ticket=` when the caller cannot set
an `Authorization` header) and `nodeIconUrl` for artwork served with an inert
content policy and a long immutable cache lifetime. `getExecutionBinary`
resolves a file a node produced as a `Blob` rather than text, so bytes that
are not UTF-8 arrive intact. `importWorkflow` takes the
n8n document as `unknown` inside a typed envelope — it is untrusted input —
while its diagnostics and minted webhook URLs are fully typed.

### Retrying safely

`runWorkflow`, `publishEvent`, `callTool`, `insertDatastoreRow` and `upsertDatastoreRow` take an
`IdempotentWriteOptions` object where the signal goes, so a retry after a
timeout repeats no side effect. `publishEvent` also falls back to the event's
own `eventId` when no key was sent, which is the idempotency the events API
promises on the field:

```ts
// One key per logical operation, persisted *before* the first attempt. A key
// generated per attempt would protect nothing.
const key = crypto.randomUUID();
await storeOperationKey(key);

const execution = await kilasflow.runWorkflow(workflow.id, { rows: 3 }, { idempotencyKey: key });

// The retry carries the SAME key, so it returns the first execution — the same
// record and id — instead of queueing a second run.
const again = await kilasflow.runWorkflow(workflow.id, { rows: 3 }, { idempotencyKey: key });
```

A key is unique per logical operation, never a constant: keys are shared by
every credential of the tenant, so one constant would make unrelated writes
collide. The same key with a different request is refused with a 409 whose
`problem.errors[0].value.code` is `idempotency_key_reused`. A 409 with
`idempotency_key_in_flight` means the first request is still running: wait
`error.retryAfterSeconds` and retry with the same key. The SDK generates no
keys and does not surface `Idempotent-Replayed` — it returns the body, and a
host that persisted its key before the first attempt needs no marker to be
correct. The whole contract is in
[Idempotent requests](../docs/src/content/docs/guides/idempotency.md).

## Datastores: embed reads versus backend management

Two halves, one API. A datastore-scoped session may reach the rows of one
datastore and nothing else. With `datastore:read` that is `getDatastore`,
`listDatastoreRows`, `countDatastoreRows`, `iterateDatastoreRows`, `getDatastoreRow`,
`exportDatastoreRows` and `downloadDatastoreFile`. With `datastore:write` it adds `insertDatastoreRow`,
`upsertDatastoreRow`, `incrementDatastoreRows`, `updateDatastoreRows`,
`deleteDatastoreRows`, `importDatastoreRows`, `getDatastoreImport`, `uploadDatastoreFile` and
`clearDatastoreFile`. Schema work — `listDatastores`,
`createDatastore`, `renameDatastore`, `deleteDatastore`, `clearDatastore` and the
four column methods — is the backend half: it sends the host's own tenant API
key, and an embed token cannot reach it. The exact permissions are
[Datastore sessions](../docs/src/content/docs/guides/embed-sessions.md#datastore-sessions).

```ts
// Provisioning from the backend: create, shape, fill.
const store = await kilasflow.createDatastore({
  name: 'Customers',
  columns: [{ name: 'email', type: 'string' }]
});
await kilasflow.addDatastoreColumn(store.id, { name: 'tier', type: 'string' });
await kilasflow.importDatastoreRows(store.id, 'email,tier\nada@example.com,pro\n');
```

Column types are closed — `string`, `number`, `boolean`, `date`, `integer`,
`decimal`, `dateOnly`, `options`, `json`, `reference` and `file` — and the
server normalises on read (numbers arrive as numbers, booleans as booleans,
dates and decimals as strings), so a host never branches on the driver. There is no
retype: a column's type is fixed at creation; rename or drop and re-add
instead.

### Filters are built, not written

The operator set is closed — `eq`, `neq`, `like`, `ilike`, `gt`, `gte`, `lt`,
`lte`, `isEmpty`, `isNotEmpty` — and an unrecognised operator is a server-side
refusal, so the builder holds the set and a misspelling fails to compile.
`isEmpty` and `isNotEmpty` take no value; the builder withholds the slot.

```ts
import { datastoreFilter } from '@kilaslab/flow-sdk/server';

const filter = datastoreFilter('and', [
  { columnName: 'tier', condition: 'eq', value: 'pro' },
  { columnName: 'email', condition: 'isNotEmpty' }
]);

await kilasflow.updateDatastoreRows(store.id, filter, { tier: 'vip' });
```

A filtered write cannot be expressed without a filter: the signature requires
one, and an empty filter is refused client-side — never sent — because on the
server it is a 422 that removes nothing, and must never read as "every row".
The refusal carries no row values, so a rejected write cannot leak its values
into logs. The server exposes no dry-run parameter on these endpoints; the
typed `matched`/`deleted`/`inserted` counts with the affected rows are the
whole answer.

### Paging without hand-rolled loops

`iterateDatastoreRows` pages to exhaustion on `nextCursor`, yielding one row
at a time; `iterateExecutions` does the same for executions through the shared
`paginateCursor` helper, so the two cursor surfaces cannot drift. Rows are
typed honestly: a datastore's columns are known at runtime, so hosts that
declare a schema pass it as `TRow` and hosts that do not take the permissive
default.

```ts
interface Customer { id: number; email: string; tier: string; [key: string]: unknown }

for await (const row of kilasflow.iterateDatastoreRows<Customer>(store.id, { limit: 200 })) {
  console.log(row.email, row.tier);
}
```

### Import and export

`exportDatastoreRows` resolves the file as text (`Accept: text/csv`,
`includeSystemColumns` adds `id`, `createdAt`, `updatedAt` around the user
columns); `importDatastoreRows` posts the file raw rather than
base64-in-JSON and resolves the per-line report — the server validates every
record before writing any row, so a file with a failed row imports nothing.
It takes a CSV string, or an array of row objects sent as JSON (or as NDJSON
with `format: 'ndjson'`). With `async: true` it resolves an import job
instead; `getDatastoreImport` reads the job until its `state` is `succeeded`
or `failed`, with the same per-row report. A file over 5 MiB goes async.

```ts
const job = await kilasflow.importDatastoreRows(store.id, rows, { async: true, upsertOn: 'externalId' });
let done = await kilasflow.getDatastoreImport(store.id, job.id);
while (done.state === 'queued' || done.state === 'running') {
  await new Promise((resolve) => setTimeout(resolve, 1000));
  done = await kilasflow.getDatastoreImport(store.id, job.id);
}
```

### File cells

A `file` column holds one uploaded file per row; rows carry its metadata
(`{ id, name, size, mimeType, sha256 }`), never its bytes, and a row write
cannot set it. `uploadDatastoreFile` puts the bytes (a `Blob`, `ArrayBuffer`
or typed array) into one row's cell, replacing any file it held;
`downloadDatastoreFile` resolves them as a `Blob`; `clearDatastoreFile`
empties the cell and deletes the file. The server decides the type from the
bytes, so `contentType` is only a hint for types the bytes cannot show.

```ts
const pdf = new Blob([bytes], { type: 'application/pdf' });
await kilasflow.uploadDatastoreFile(store.id, row.id, 'invoice', pdf, { name: 'invoice-0042.pdf' });
const saved = await kilasflow.downloadDatastoreFile(store.id, row.id, 'invoice');
```

A workflow SQL node can never read a datastore: the Datastore node and this
API are the only paths.

## Credentials

`apiKey` is a convenience layered on `headers`, never a replacement for it.
It sends the key as `Authorization: Bearer <key>`; when `headers` already
carries an `Authorization` entry, that explicit value wins, so gateway
headers, signed proxies and other shapes keep working exactly as before.
`headers` is a supported credential path, not a transitional one.

### One client per tenant

A host holds one API key per tenant — the server issues tenant-scoped keys
and offers no impersonation, so an operator key used "on behalf of" a tenant
is not a model anything supports. Build one client per key with
`tenantClientFactory`, which takes the shared base URL and options once and
returns a function from tenant key to client:

```ts
import { tenantClientFactory } from '@kilaslab/flow-sdk/server';

const forTenant = tenantClientFactory({ baseUrl: 'https://flows.example' });

// Per request, per tenant — never a shared client whose key is swapped.
const acme = forTenant(tenantKeyFor('acme'));
await acme.listWorkflows();
```

The rule is stated and tested: a client's credential is fixed for its
lifetime. There is no setter and no refresh callback, and the constructor
copies the headers it is given, so a key cannot be reassigned by a concurrent
request handler. Build a client per request, or cache one client per tenant
id; never mutate.

### Rotation

Mint the new key, build a new client with it, direct new work at the new
client. In-flight requests on the old client finish or fail on their own — a
request authorized when it started and revoked before it finished fails with
a 401 the caller already handles. There is deliberately no
credential-refresh callback: one invites a host to hold a single long-lived
client across a rotation, which is the shared-mutable-client bug wearing a
different hat.

### Telling 401 from 403

Every failure surfaces as `KilasFlowError` with a numeric `status` — no
message text to parse. `401` is "your key is wrong"; `403` is "your key is
fine and this is not yours". A host retries, re-authenticates, or pages on
the number, not the prose.

Nothing in this package reads the process environment or any ambient source.
The example above passes `process.env` explicitly because the host chose to;
the SDK never looks one up itself, and a caller that supplies no credential
gets an unauthenticated request rather than a surprise.

## Browser: mount the editor and watch a run

```ts
import { mountWorkflowEditor, subscribeExecutionEvents } from '@kilaslab/flow-sdk/browser';

const editor = mountWorkflowEditor({
  container: document.getElementById('editor')!,
  baseUrl: 'https://flows.example',
  session, // fetched from your own backend
  locale: 'id', // the language the editor's own chrome speaks
  onEvent(event) {
    if (event.type === 'execution-started') {
      // The backend minted a ticket for this execution (see below); the
      // page spends it without ever seeing the API key.
      subscribeExecutionEvents({
        baseUrl: 'https://flows.example',
        executionId: event.executionId,
        onEvent: (execution) => console.log(execution.type, execution.nodeId),
        ticket: () => fetchTicket(event.executionId)
      });
    }
  }
});

// Removes the iframe, its message listener, and its handshake timer.
editor.unmount();
```

The mount performs the verified handshake: the editor announces itself, and
only then is the token posted — to the editor's exact origin, never `'*'`.
Every message received is checked against `event.origin` and against the frame
it came from before its payload is read. `locale` rides along in that same
message: the editor checks it against the catalogs it ships and ignores one it
does not carry.

### Keeping a long session alive (protocol v2)

Embed tokens live minutes, not hours. The frame warns you sixty seconds
before expiry and tells you when the server has refused the one it holds; in
both cases mint a replacement on your backend and hand it over — the editor
is not reloaded, and the user's canvas, selection and viewport survive:

```ts
// Passed to mountWorkflowEditor as `onEvent`.
async function onEvent(event: EditorEvent) {
  if (event.type === 'session-expiring' || event.type === 'unauthorized') {
    const session = await fetch('/api/embed-session').then((r) => r.json());
    editor.setSession(session); // swaps the token in place, no reload
  }
  if (event.type === 'dirty-changed') {
    leaveGuard = event.dirty; // warn before navigating your page away
  }
}
```

The frame announces its protocol version with `embed-ready`; `EMBED_PROTOCOL_VERSION`
in this package is the version the SDK itself speaks. Commands are refused up
front (not left hanging) when the frame is older than version 2:

```ts
const save = await editor.save();   // { ok: true, saved, dirty, revision? }
const run = await editor.run();     // resolves at the run's terminal state
await editor.focusNode('webhook');  // selects the node and opens its inspector
```

`run()` resolves only when the run settles — however long the workflow takes —
so watch `execution-started` / `execution-finished` for progress. Replies are
origin-checked exactly like every other message.

### Execution history: the run list and a run's trace

`mountExecutions` frames the session workflow's run history: status, trigger,
start time and duration, newest first, with status and trigger filters and
"Load more" paging. Choosing a run opens its read-only trace in the same frame
and emits `execution-selected`. `mountWorkflowEditor({ executionId })` opens
that trace directly instead of the editor. Both use the same session, the
same handshake and the same branding as the editor; the session needs
`workflow:read` (or a scope that carries it).

```ts
import { mountExecutions } from '@kilaslab/flow-sdk/browser';

const runs = mountExecutions({
  container: document.getElementById('runs')!,
  baseUrl: 'https://flows.example',
  session,
  filters: { status: 'failed', trigger: 'webhook' }, // where the list opens
  onEvent(event) {
    if (event.type === 'execution-selected') console.log('opened', event.executionId);
    if (event.type === 'session-expiring' || event.type === 'unauthorized') {
      void fetch('/api/embed-session').then((r) => r.json()).then((next) => runs.setSession(next));
    }
  }
});
```

The server confines both to the session's own workflow: a run of another
workflow or tenant is reported as not found (HTTP 404), and the trace shows
a not-found card and emits `error` with `code: 'not-found'`. Neither frame can stop, retry or
delete a run, and both answer the editor's commands with
`{ ok: false, code: 'unavailable' }`.

### Watching a run on an authenticated server

`EventSource` cannot send an `Authorization` header, so the backend exchanges
its credential for a single-use ticket and the page spends it as `?ticket=`:

```ts
// Backend: mint adjacent to the subscribe, per execution.
const ticket = await kilasflow.createStreamTicket(executionId);
// => { ticket: '…', executionId, expiresAt }

// Page: hand the SDK a minter, not a string. A ticket is single-use and
// lives for seconds, so the SDK calls it before every connect — first and
// every reconnect — and resumes after the last event received. A fixed
// string is spent once and only suits a stream that never reconnects.
async function fetchTicket(executionId: string): Promise<string> {
  const response = await fetch(`/api/stream-ticket?executionId=${executionId}`);
  return (await response.json()).ticket as string;
}
```

## Install

There are two ways to install the package. This README ships inside the package
and never changes after a release, so it does not say which of them works today.
[Using the host SDK](https://github.com/kilaslab/kilas-flow/blob/main/docs/src/content/docs/guides/sdk.md)
does.

**From a release.** A release is cut from an `sdk-vX.Y.Z` tag. Once the version
you want has one:

```sh
npm install @kilaslab/flow-sdk
```

Pin the exact version in production. Releases carry attested npm provenance
(`npm audit signatures` verifies it), and every entry in
[CHANGELOG.md](./CHANGELOG.md) states whether it is additive, a fix, or
breaking.

**From a checkout.** Before a version is released, and whenever you need what
`main` has ahead of the latest release, build the package from a checkout of the
repository and install the tarball it produces:

```sh
cd sdk && pnpm install && npm pack --pack-destination <dir>
npm install <dir>/kilaslab-flow-sdk-X.Y.Z.tgz
```

### Requirements

ESM only — there is no CommonJS build — and three subpaths: `.`, `./server`
and `./browser`. The package is type-checked in CI under TypeScript 5.9 with
`moduleResolution` `bundler`, `node16` and `nodenext`; the `node10` setting
cannot see the subpaths' `exports` entries. At runtime it needs a global
`fetch`: Node 18 or later, or a current browser (CI runs Node 24).

What the type checker needs depends on the entry point:

- `@kilaslab/flow-sdk/server` on its own references `Headers` and `RequestInit` in
  `generated/models.d.ts`, so it needs fetch types — either `lib DOM` or
  `@types/node`. Without either, `tsc` reports TS2304 on those two; with
  `@types/node` it is clean.
- The root entry and `@kilaslab/flow-sdk/browser` additionally reference
  `HTMLElement`, `HTMLIFrameElement` and `Event` in `browser.d.ts`, so they
  need `lib DOM` even when `@types/node` is present — a root import with
  `@types/node` still fails with two TS2304.

A Node-only project should import from `@kilaslab/flow-sdk/server`, not the root.
`skipLibCheck: true` silences all of the above; `make sdk-package-check` runs
that variant as well.

## Versioning

`SDK_VERSION` (`sdk/src/version.ts`) follows semver for this package's
surface: major on a breaking change, minor on additive surface, patch on
fixes. `API_VERSION` is the API it targets, versioned by its `/api/v1` path,
and moves only when a new `/api/vN` path ships. A host can upgrade one
without the other.

The package stays on `0.x` until the server surface it targets is considered
stable: semver's pre-1.0 allowance is the honest description of an SDK whose
authentication story only just landed. No `1.0.0` is promised before then.

The two numbers in this package MUST agree: `SDK_VERSION` mirrors `version`
in `package.json`, and `make sdk-version-check` (run in CI, mirrored by
`test/version.test.mjs` under `pnpm test`) fails the build when they differ.
Which server build you are talking to is neither of these — it is
`info.version` in the OpenAPI document (and the binary's `-version` flag).
Pin that, not these two. Full contract:
`docs/src/content/docs/reference/api-contract.md`.

## Licence

Apache-2.0, matching the repository root `LICENSE` — one licence for the
whole project, with an explicit patent grant for hosts embedding this
package.

## Example

`examples/host-page` is a complete, runnable integration: backend mints a
session, page mounts the editor, page receives execution events. Its README
runs it against a pulled container image and the published package, with no
checkout of this repository.
