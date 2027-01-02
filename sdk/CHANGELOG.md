# Changelog

Every entry states whether it is **additive** (new surface, existing callers
unaffected), a **fix** (behavior brought in line with what was documented), or
**breaking** (an existing caller must change). The package stays on `0.x`
until the server surface it targets is considered stable; see `README.md`.

## Unreleased

## 0.2.0

- **Additive**: `allowPopups` on `mountWorkflowEditor`, `mountExecutions` and `mountDatastore`
  lets links in the frame open in a tab of their own. Off by default, as before.
- **Fix**: `editor.run()` waits until the run has ended, as documented. It rejected after 15
  seconds unless the host set `commandTimeoutMs`.
- **Fix**: the editor's frame gets `allow="clipboard-read; clipboard-write"`, so copying and
  pasting steps works in Chromium.
- **Fix**: `save()` resolves with `saved: false` when there was nothing to save.
- **Fix**: `unauthorized` may come more than once, at most every 10 seconds, while the session
  is not renewed.
- **Additive**: `error` can carry the code `session-refused`: the session given to
  `setSession` cannot be used.
- **Additive**: `updateTenant` accepts `limits.maxExecutionsPerMonth`, the runs a plan
  includes. `getUsage` and `getTenantUsage` answer `monthlyLimit` for such a tenant. Once it
  is used, `publishEvent`, `callTool` and `retryExecution` reject with a `429` whose
  `problem.errors[0].value.code` is `monthly_execution_limit_reached`, with `limit`, `used`
  and `resetsAt`, and `listWorkflowTriggers` lists every trigger with the problem
  `monthly_limit`.
- **Additive**: staging for a workflow's API endpoints. `stageWorkflow`, `unstageWorkflow`,
  `promoteWorkflowStaging` and `rollbackWorkflow` change it, and `getWorkflowStaging` reads
  it. `listEndpoints`, `getEndpointsOpenAPI`, `getEndpointStats`, `listEndpointRequests`
  and `listExecutions` take `environment: 'staging'`, and so does `createEndpointKey`.
- **Additive**: `setEndpointHost({ host })` serves a tenant's API endpoints at the root of a
  host of its own, and `deleteEndpointHost()` stops it.
- **Additive**: `publishEvent` and `callTool` take `customData`, labels that every run
  they start carries, such as the customer or the order.
- **Additive**: `activateWorkflow` and `publishWorkflowVersion` answer the workflow with
  `notices`, what to look at in a version that is now live.
- **Additive**: `listenForWebhookRequest`, `getWebhookListen` and `stopWebhookListen` let a
  webhook trigger take one real request while its workflow is being built.
- **Additive**: `listWorkflowTriggers` says how the triggers of an active workflow
  that poll or hold a connection open are doing, and what is wrong with one that
  starts nothing. `listWorkflows` counts those as `failingTriggers`.
- **Additive**: `listEventSubscriptions` lists the host event types at least one
  active workflow listens for, so a host can publish only those.
- **Additive**: `createEmbedSession` takes `testRuns`, which makes every run the
  embedded editor starts a test run, and `EmbedSessionHandle` carries it to the
  frame. A server older than the field refuses the mint with a 422.

- **Additive**: `listTools` and `callTool` read and call the tools a tenant's
  active workflows publish with a Tool Trigger, so a host can offer them to its
  own AI agent. `callTool(name, { input, context }, { idempotencyKey })` answers
  `succeeded` with the `result`, `failed` or `running`, and never runs the
  workflow twice for one key.

- **Fix**: a frame that runs its handshake again (it reloaded, say from an
  error page's retry) is sent the newest session handed to it with
  `setSession`, not the token it was mounted with, which may have expired
  since. This holds for the editor, the run list and the data table grid.

- **Additive**: the `actor` of `createEmbedSession` now also lets the embedded
  editor's chat answer a question a Respond to Chat node asks: a session whose
  `actor.id` started the run may, across the tokens minted for that user, and a
  session with no actor may not. The option's shape is unchanged.

- **Fix**: `EmbedAllowSet` (the `allow` of `createEmbedSession`) types
  `nodeTypes`, the list of node types an embedded editor may place, which the
  server has taken since 0.2.0 and the embedding guide shows. A TypeScript
  host passing it no longer gets a type error.

- **Additive**: the generated `ImportIssue` carries `credentialTypes` on the
  issue saying a node was imported without its credential: the credential
  types this server registers that can hold what the n8n credential held, on
  the node type the import landed on.

- **Additive**: the generated `ConvertedFragmentResource` carries
  `workflowReferences` (new `WorkflowReference` and `WorkflowReferenceNode`
  types): each n8n workflow ID that the converted Execute Workflow nodes and
  workflow tools call, the nodes that call it, and the `workflowId` the
  request's `workflowIds` map sends it to, if any.

- **Additive**: `listExecutions` and `iterateExecutions` take
  `customData: { orderId: 'A-7', customer: true }`, sent as the repeated
  `customData` query parameter: a string keeps runs an Execution Data node
  tagged with that exact value, `true` any run that saved the key, and every
  key must match. A key holding `=` is refused before anything is sent. The
  generated `ExecutionSummary` and `ExecutionResource` carry the saved pairs as
  `customData`. Calls without the filter are unchanged.

- **Additive**: data table file cells. `DatastoreColumnType` gains `file`
  and `DatastoreColumn` gains `accept`. The new `uploadDatastoreFile(datastoreId,
  rowId, column, file, { name, contentType })` puts a `Blob`, `ArrayBuffer`
  or typed array into a row's file cell, `downloadDatastoreFile` resolves its
  bytes as a `Blob`, and `clearDatastoreFile` empties the cell. The
  transport sends a binary body as it is (as `application/octet-stream`
  unless a type is given) and can read an answer as a `Blob`; JSON and
  string bodies are unchanged.

- **Additive**: `importDatastoreRows` takes an array of row objects, sent
  as JSON, or as NDJSON with `format: 'ndjson'`; a string is still CSV
  unless `format` says otherwise. With `async: true` it resolves a
  `DatastoreImportJobResource`, and the new `getDatastoreImport(datastoreId,
  jobId)` reads the job's state, counts and per-row report. Existing calls
  with a CSV string, `{ upsertOn }` or a bare signal are unchanged.

- **Fix**: the row writes (`updateDatastoreRows`, `deleteDatastoreRows`,
  `upsertDatastoreRow`, `incrementDatastoreRows`) refused a filter whose
  conditions sit only in `groups` as empty, although the server accepts it.
  The client-side check now looks through groups, the way the server does; a
  filter of empty groups is still refused without being sent.

- **Additive**: data table column types and constraints.
  `DatastoreColumnType` gains `integer`, `decimal`, `dateOnly`, `options`,
  `json` and `reference`, and `DatastoreColumn` gains `required`, `default`,
  `options` and `references`; the generated `DatastoreColumnInput` and
  `DatastoreColumnResource` carry them, so `createDatastore`,
  `addDatastoreColumn` and `getDatastore` send and read them. A decimal reads
  back as a string, a `dateOnly` as `YYYY-MM-DD`, a `json` cell as the
  document, a reference as a row id.

- **Additive**: `getExecutionBinary(executionId, binaryId, { download })`
  downloads a file a node produced or received during an execution and
  resolves it as a `Blob`, bytes intact, typed with the media type the server
  answered (`application/octet-stream` for any type not safe to show inline).
- **Additive**: `getEndpointStats({ window? })` reads `GET /endpoints/stats`,
  each API endpoint route's requests, `4xx`/`5xx` counts and p50/p95 time to
  answer over `1h`, `24h` (default) or `7d`; `listEndpointRequests({ method?,
  pattern?, outcome?, before?, limit? })` reads `GET /endpoints/requests`, the
  newest requests they answered, paged by `next`.
- **Additive**: `getDatastoreEndpointWorkflow(datastoreId, { resource?,
  version?, authentication?, operations? })` reads `GET
  /datastores/{id}/endpoint-workflow`, a workflow draft that serves the data
  table as a REST resource (list, get, create, update, delete). It saves
  nothing: pass `document` to `createWorkflow`, then `activateWorkflow`.
- **Additive**: `mountDatastore({ container, baseUrl, session })` mounts one
  data table as a grid in an iframe at `/embed/datastores/{id}`, for a
  datastore session (`datastore:read` read-only, `datastore:write` editable).
  It emits `DatastoreEvent`s (`ready`, `rows-changed`, `error`,
  `session-expiring`, `unauthorized`, each naming `datastoreId`), swaps tokens
  with `setSession`, rereads the table with `refresh()`, and adds
  `allow-downloads` to the sandbox for the CSV export. A workflow or workspace
  session, or a `datastoreId` the session is not for, is refused before an
  iframe exists.
- **Fix**: a datastore session's `embedUrl` is now `/embed/datastores/{id}`
  rather than empty. `mountWorkflowEditor` and `mountExecutions` refuse a
  datastore session outright, even with a `workflowId`, and their
  `setSession` refuses a datastore or workspace session the same way, and
  they never read the grid URL as a workflow named `datastores` (nor do the
  React and Vue components' frame keys).
- **Additive**: `listEndpoints()` reads `GET /endpoints`, the workspace's active
  API endpoints with their method, pattern, version, path parameters and URL
  (`EndpointListResource`).
- **Additive**: `listEndpointKeys()`, `createEndpointKey({ name, endpoints?,
  rateLimitPerMinute? })` and `deleteEndpointKey(id)` manage the keys an API
  Endpoint node with API key authentication accepts. The create answer
  (`CreatedEndpointKeyResource`) is the only place the token appears.
- **Additive**: `getEndpointsOpenAPI()` reads `GET /endpoints/openapi.json`,
  the workspace's API as an OpenAPI 3.1 document.
- **Additive**: the generated `AICall` type gains `purpose` (`AICallPurpose`:
  `step`, `answer` or `repair`), why a model call in a node run's `aiLog` was
  made.
- **Additive**: `createEmbedSession({ workspace: { key, value } })` mints a
  workspace session for one host metadata folder: it lists, reads, creates
  and duplicates the workflows filed under `key=value`, with `workflow:read`
  and `workflow:write` only, and opens no frame (`embedUrl` is empty). The
  resource and `EmbedSessionHandle` carry `workspace`. `mountWorkflowEditor`
  and `mountExecutions` refuse such a session up front, even with a
  `workflowId`: open a workflow with a workflow session minted for it.

- **Additive**: `importDatastoreRows(id, csv, { upsertOn })` keys the import on
  a unique column; the third argument still accepts a bare `AbortSignal`.
  `CSVImportReport` gains `updated`.
- **Additive**: nested filter groups. `datastoreFilter(type, conditions,
  groups)` takes an optional list of nested filters, and `listDatastoreRows`,
  `countDatastoreRows` and `iterateDatastoreRows` take `filter`, a `Filter`
  object (sent as JSON) or its JSON text, instead of the flat triples. The
  generated `Filter` type gains `groups`.
- **Additive**: `setDatastoreColumnUnique(id, column, unique)` makes a column
  refuse repeated values or allow them again, and `addDatastoreColumn` /
  `createDatastore` take `unique: true` on a column. Column resources carry
  `unique: true` when it is set. A repeat rejects with `409`.
- **Additive**: `createEmbedSession({ allow: { nodeTypes } })` limits the
  node types an embedded editor offers and accepts (exact types or a prefix
  ending in `*`). Omit it for the whole catalogue, as before.
- **Additive**: `countDatastoreRows(id, filter?)` answers how many rows
  match the same flat filter triples `listDatastoreRows` takes, or the whole
  table without a filter, so a host can show "41 of 1,200" without paging.
- **Additive**: `listDatastoreRows(id, { select })` returns only the named
  columns plus `id`, `createdAt` and `updatedAt`; an unknown column is
  refused with `422`. Paging and sort are unchanged.
- **Additive**: `listDatastoreRows(id, { sort })` orders rows by up to five
  keys (`'column'`, `'column:asc'`, `'column:desc'`), with id as the final
  tiebreaker and NULL first ascending, last descending. Paging stays keyset;
  a cursor replayed under another sort is refused with `400`.
- **Fix**: repeated filter triples on `listDatastoreRows` all apply. The
  server read `columnName`, `condition` and `value` as comma-separated
  values, so a second repeat was silently dropped and a value holding a
  comma was split. The SDK already sent them repeated; no caller changes.

- **Additive**: test runs, the dry-run contract for host APIs.
  `runWorkflow(id, input, { test: true })` and `runWorkflowDraft(id, doc,
  { test: true })` queue a run marked as a trial; `ExecutionResource` and
  `ExecutionRequestResource` gain `test?: boolean`. Every request a node pack
  makes for a run now carries `X-KilasFlow-Execution-Id`,
  `X-KilasFlow-Execution-Mode` and `X-KilasFlow-Execution-Test` (`true` or
  `false`), and expressions read `$execution.test`. Retries and sub-workflow
  runs of a test run stay test runs.
- **Additive**: `updateTenant` accepts a `limits` settings section,
  `{ maxActiveWorkflows?, maxConcurrentExecutions? }` (0 or absent is no
  limit), on a server that registers it; the settings body stays untyped, so
  no generated type changes beyond the operation descriptions. An
  `activateWorkflow` or `publishWorkflowVersion` past `maxActiveWorkflows`
  rejects with a `409` whose `problem.errors[0].value.code` is
  `active_workflow_limit_reached` (with `limit` and `active`). A run past
  `maxConcurrentExecutions` is still accepted and stays `queued`.
- **Additive**: `mountExecutions({ session, filters?, … })` frames the
  session workflow's run history — status and trigger filters, cursor
  paging, and a read-only trace of the run the reader opens — and returns
  `{ iframe, setSession, unmount }`. `mountWorkflowEditor` accepts
  `executionId` to open that trace instead of the editor. `EditorEvent`
  gains `execution-selected { executionId }`; new exported types
  `MountExecutionsOptions`, `MountedExecutions` and `ExecutionListFilters`.
  The postMessage protocol stays at version 2: the trace and list are new
  frames on the same handshake, and they answer commands with
  `code: 'unavailable'`.
- **Additive**: host metadata on workflows. `setWorkflowMetadata(workflowId,
  metadata)` — `PUT /api/v1/workflows/{id}/metadata`, which replaces a
  workflow's host-owned key/value labels (`{}` clears them) without appending a
  revision; only the tenant's own key may call it (`403` for an embed session
  or a scoped key). `createWorkflow` takes the new generated
  `WorkflowCreateInput`, which is `WorkflowDocumentInput` plus an optional
  `metadata`. `listWorkflows` accepts a `WorkflowListQuery` (`limit`, `cursor`,
  `tag`, `metadata`) in place of the bare `AbortSignal`, which still works.
  `WorkflowResource`, `WorkflowSummary`, `PublishEventMatch` and
  `PublishEventFilter` gain `metadata`; a server without it leaves the field
  out.

## 0.1.0

First published release.

- **Additive**: the generated types gain `AICallLog`, `AICall`,
  `AICallMessage`, `AICallToolRequest` and `AICallUsage`, and
  `ExecutionNodeRunResource` gains `aiLog`: the model and tool calls an AI
  node made during the run. A server without it leaves the field out.
- **Additive**: `getOverview()` — `GET /api/v1/overview`, the caller's
  tenant in counts: workflows and schedules with how many are active,
  credentials, and the executions that started in the last 24 hours by
  outcome with the five newest failures. The generated types gain
  `OverviewResource` and its parts.
- **Additive**: `previewSchedule({ cron, locale?, count? })` —
  `GET /api/v1/schedules/preview`, how the scheduler reads a cron expression
  without storing it: its `timezone`, a plain-language `description` (`en`
  or `id`) and its `nextRuns`. `listScheduleTimezones()` —
  `GET /api/v1/schedules/timezones`, the IANA zones a `TZ=` prefix may name
  on that instance. The generated types gain `SchedulePreviewResource`,
  `PreviewScheduleParams` and `ScheduleTimezonesResource`.
- **Additive**: `deleteExecution(executionId)` — `DELETE
  /api/v1/executions/{id}`, which permanently removes a finished execution
  (`409` for one that has not finished, `403` for an embed session or a scoped
  key). `retryExecution` accepts `{ useCurrentRevision?, signal? }` in place of
  the bare `AbortSignal`, which still works; new exported type
  `RetryExecutionOptions`. `ExecutionListQuery` gains `startedAfter` and
  `startedBefore`. The generated types gain `retryOf` on `ExecutionResource`
  and `ExecutionSummary`, `RetryExecutionInputBody`, and the two start bounds
  on `ListExecutionsParams`. A server without them ignores the body and the
  bounds and answers `404`/`405` for the delete.
- **Additive**: the generated types follow the credential catalogue. `Field`
  gains `kind` (`FieldKind`: `string`, `number`, `boolean`, `options`,
  `json`, `multiline`) and `options`; `CredentialTypeResource` gains
  `oauthRedirectUrl` for the OAuth types; `CredentialResource` gains
  `connected` for a credential of an OAuth type. A server without them
  leaves the fields out.
- **Additive**: `runWorkflow` options accept `destinationNodeId` and
  `destinationMode` (`inclusive`, the default, or `exclusive`), which run only
  up to one node and feed the nodes above it from the workflow's last manual
  run where their output still holds. New `runWorkflowDraft(workflowId,
  document, options?)` — `POST /api/v1/workflows/{id}/run-draft` — queues a
  manual run of an unsaved document without creating a revision; a scoped key
  or an embed session needs both `workflow:write` and `workflow:run`. New
  `getExecutionDocument(executionId)` —
  `GET /api/v1/executions/{id}/document` — reads the document an execution
  ran, which for a draft run no revision holds. The generated types gain
  `RunWorkflowDraftInputBody`, `ExecutionDocumentResource`, and
  `destinationNodeId`, `destinationMode`, `reusedExecutionId` and `draft` on
  execution records. New exported type `RunWorkflowDraftOptions`. A node run
  may now read `reused`.
- **Additive**: `listNotificationDeliveries({ status?, limit? })` —
  `GET /api/v1/notifications/deliveries`, the caller's tenant's log of
  signed outbound notifications: each event's id, type, endpoint, `status`
  (`pending`, `delivered`, `dead`), `attempts`, `lastStatusCode`,
  `lastError`, `nextAttemptAt` and exact `payload`. The generated types gain
  `NotificationDeliveryResource` and `ListNotificationDeliveriesParams`. A
  server without notifications answers `404`.
- **Additive**: `createEmbedSession` accepts an optional
  `allow: { credentials?, datastores?, workflows? }`, each a list of ids or
  `'tenant'`, so a workflow session's document may use resources the host
  provisioned beyond what the published revision references. The server
  checks every id against the minting tenant (an unknown or foreign id is a
  `404`) and accepts `'tenant'` only from a tenant-wide key. New exported
  types `EmbedAllowSet` and `EmbedAllowList`; the generated types gain
  `EmbedAllow`. A server without the field refuses it with a `422`.
- **Additive**: `createEmbedSession` accepts an optional
  `actor: { id, displayName? }` naming the host user the session acts for.
  The server signs it into the token and records it on the revisions, publish
  events and manual runs the session causes. It is host-asserted, not verified. A server without actor
  support refuses the field with a `422`. The generated types gain `actorId`
  on versions and publish events, `embed` as an actor kind, and actor fields
  on executions.
- **Additive**: `updateTenant(tenantId, { settings })` — `PATCH
  /api/v1/tenants/{id}`, the operator's per-tenant settings. `settings`
  is a merge patch over the stored document, section by section, with `null`
  removing a field or a section. Refusals are 422 problems whose `errors[]`
  carry `value.code` `tenant_settings_unknown_key` or
  `tenant_settings_invalid` and a `location` naming the key. The first section
  is `rateLimit` (`runPerMinute`, `webhookPerMinute`, `eventsPerMinute`).
  `TenantResource` gains `settings` (an object, `{}` when unset) and
  `settingsVersion`; a client that builds a `TenantResource` literal in
  TypeScript must add both.
- **Breaking**: `deleteCredential` now rejects with a `409` problem when a
  workflow's draft or published version still attaches the credential,
  instead of deleting it. The method's signature is unchanged; the server's
  behaviour is what changed.
  The problem's `errors` carry one entry per workflow, with `location`
  `workflows/<id>` and a message naming the workflow and its nodes. A caller
  that relied on the delete always succeeding must detach the credential first,
  or send `DELETE /api/v1/credentials/{id}?force=true` through the transport
  until the method gains a `force` option.
- **Additive**: `CredentialResource.usedBy` — on `getCredential`, the workflows
  whose draft or published version attaches the credential, each with its name,
  whether it is active, and the nodes involved. It is absent when nothing uses
  the credential, when the caller's API key is scoped, and on
  `listCredentials`.
- **Additive**: workflow tags. `Document` and `WorkflowDocumentInput` take an
  optional `tags` list (at most 20, each 1 to 24 characters, unique ignoring
  case; a save without `tags` clears them, so a client that rewrites a document
  must send back the `tags` it read), and every `WorkflowSummary` carries
  `tags`, an array that is empty when the workflow has none. The list endpoint
  takes a `tag` filter. A client that builds a `WorkflowSummary` literal in
  TypeScript must add `tags: []`.
- **Additive**: `convertWorkflowFragment`, covering `POST /api/v1/workflows/convert`.
  It translates n8n JSON — nodes copied from an n8n canvas, or a whole export —
  into KilasFlow nodes and connections with the translator `importWorkflow`
  uses, answers them with the import report, and saves nothing. It needs only
  read authority, so a host can preview what a customer's paste would become
  before writing it with `createWorkflow` or `updateWorkflow`.
- **Additive**: `deleteTenant`, covering `DELETE /api/v1/tenants/{id}`. It
  deletes a customer and everything it owns — executions and their payload
  files, workflows and versions, credentials, schedules, webhook deliveries,
  datastores and their physical tables, accounts, keys, and the tenant row —
  and answers with the counts it removed, per table. It needs the operator
  credential, it is irreversible, and it is idempotent: send it again until it
  reports zeros.
- **Additive**: `locale` on `MountOptions` — the language tag the embedded
  editor renders its own chrome in, posted with the session in the handshake.
  The editor validates it against the catalog list it ships and ignores a tag
  it does not carry, so an unknown locale leaves the editor in its base locale
  rather than failing the handshake.

- **Additive**: the full operation surface — workflows and versions (including
  diagnostics), executions, credentials, API keys, schedules, node catalogue,
  interop, datastores, tenants and accounts (the operator surface), embed
  sessions, system — across `@kilaslab/flow-sdk`, `@kilaslab/flow-sdk/server` and
  `@kilaslab/flow-sdk/browser`.
- **Additive**: `apiKey` on `TransportOptions`, a convenience sending
  `Authorization: Bearer <key>` beside the existing `headers` escape hatch,
  which remains supported and wins on conflict.
- **Additive**: `tenantClientFactory` for one fixed-credential client per
  tenant, and a single-use stream-ticket handshake in
  `subscribeExecutionEvents` with mint-per-connect reconnect and resume.
- **Additive**: `idempotencyKey` on `runWorkflow`, `insertDatastoreRow` and
  `upsertDatastoreRow` — one key per logical operation, sent as
  `Idempotency-Key` so a retry is answered with the first outcome instead of a
  second side effect. Those three methods take an `IdempotentWriteOptions`
  object or, as before, a bare `AbortSignal`. `KilasFlowError` gains
  `retryAfterSeconds`, the in-flight 409's retry hint.
- **Fix**: the manifest licence is Apache-2.0, matching the repository root
  `LICENSE`.
- **Additive**: `incrementDatastoreRows`, the atomic counter write. It adds an
  amount to a number column on every row matching the filter in one statement —
  atomic per row on SQLite and PostgreSQL alike — and resolves the rows as that
  statement left them, where a read-then-`updateDatastoreRows` loses a write to
  a concurrent caller.
