---
title: Host SDK
description: The @kilaslab/flow-sdk API reference, generated from the SDK's own source — every export of the server and browser entry points, with the JSDoc that documents them.
sidebar:
  order: 6
---

<!-- Generated from sdk/src and sdk/package.json by scripts/generate-sdk-reference.mjs — do not edit by hand. -->

> **Generated reference — `@kilaslab/flow-sdk` `0.2.0`.** Produced from the SDK's committed source (JSDoc included), not hand-written. To regenerate, run `make generate-sdk-reference`. The guide is [Using the host SDK](/guides/sdk/).

The SDK is ESM-only, with no runtime dependencies. Install it with `npm install @kilaslab/flow-sdk`; the [install instructions](/guides/sdk/#install) cover the other paths.

## Entry points

The `exports` map in `sdk/package.json` is the authority; both current subpaths, as this page was generated:

| Import | Module |
| --- | --- |
| `@kilaslab/flow-sdk` | `./dist/index.js` |
| `@kilaslab/flow-sdk/server` | `./dist/server.js` |
| `@kilaslab/flow-sdk/browser` | `./dist/browser.js` |

## Server entry point (`@kilaslab/flow-sdk/server`)

The backend client. It carries the host's API credentials, so it must never be bundled into a browser. Construct once per credential: `new KilasFlowClient({ baseUrl, apiKey })`.


### Exports

#### `EmbedScope`

```ts
export type EmbedScope = | 'workflow:read' | 'workflow:write' | 'workflow:run' | 'workflow:publish' | 'workflow:activate' | 'datastore:read' | 'datastore:write'
```

Scopes an embed session may carry.

#### `EmbedSessionRequest`

```ts
export interface EmbedSessionRequest
```

#### `EmbedAllowList`

```ts
export type EmbedAllowList = string[] | 'tenant'
```

One kind of an embed session's `allow` set: ids, or the whole tenant.

#### `EmbedAllowSet`

```ts
export interface EmbedAllowSet
```

The host-declared half of an embed session's confinement.

#### `ExecutionListQuery`

```ts
export interface ExecutionListQuery
```

#### `RetryExecutionOptions`

```ts
export interface RetryExecutionOptions
```

Options for retrying an execution.

#### `WorkflowVersionListQuery`

```ts
export interface WorkflowVersionListQuery
```

#### `WorkflowListQuery`

```ts
export interface WorkflowListQuery
```

What `listWorkflows` keeps. `metadata` filters by the host's own labels: a string value keeps workflows whose key holds exactly that value, `true` keeps any workflow that has the key at all, and several keys must all match.

#### `DatastoreColumnType`

```ts
export type DatastoreColumnType = | 'string' | 'number' | 'boolean' | 'date' | 'integer' | 'decimal' | 'dateOnly' | 'options' | 'json' | 'reference' | 'file'
```

A datastore column's declared type: n8n's four wire values, then the seven typed columns KilasFlow adds.

#### `DatastoreColumn`

```ts
export interface DatastoreColumn
```

One column of a datastore create or add-column call.

#### `DatastoreRow`

```ts
export type DatastoreRow = Record<string, unknown>
```

One datastore row as the API returns it: the system `id`, `createdAt` and `updatedAt` beside one entry per user column.

#### `DatastoreFilterOperator`

```ts
export type DatastoreFilterOperator = | 'eq' | 'neq' | 'like' | 'ilike' | 'gt' | 'gte' | 'lt' | 'lte' | 'isEmpty' | 'isNotEmpty'
```

Closed operator set for row filters, matching the server's ten supported conditions.

#### `DatastoreFilterCondition`

```ts
export type DatastoreFilterCondition = | { columnName: string; condition: 'isEmpty' | 'isNotEmpty' } | { columnName: string; condition: Exclude<DatastoreFilterOperator, 'isEmpty' | 'isNotEmpty'>; value: unknown }
```

One filter predicate. `isEmpty` and `isNotEmpty` take no value — they test for the absence of one — so the union withholds the slot rather than leaving a caller to guess what to put in it.

#### `datastoreFilter`

```ts
export function datastoreFilter( type: 'and' | 'or', conditions: DatastoreFilterCondition[], groups: Filter[] = [] ): Filter
```

Builds the wire filter `{type, filters: [{columnName, condition, value}]}` verbatim — the server is the authority on the shape, so the builder produces it rather than inventing a friendlier dialect.

#### `DatastoreImportFormat`

```ts
export type DatastoreImportFormat = 'csv' | 'json' | 'ndjson'
```

The formats importDatastoreRows sends, by the media type the server reads.

#### `DatastoreImportOptions`

```ts
export interface DatastoreImportOptions
```

Options for {@link KilasFlowClient.importDatastoreRows}.

#### `CursorPage`

```ts
export interface CursorPage<T>
```

One page of a cursor-paged listing: items plus the cursor for the next.

#### `paginateCursor`

```ts
export async function* paginateCursor<T>( fetchPage: (cursor?: string) => Promise<CursorPage<T>> ): AsyncGenerator<T, void, void>
```

Pages a cursor listing to exhaustion, yielding items across every page.

#### `MAX_IDEMPOTENCY_KEY_LENGTH`

```ts
export const MAX_IDEMPOTENCY_KEY_LENGTH = 255
```

The longest key the `Idempotency-Key` header accepts: 255 characters, the column width the server stores it in.

#### `IdempotentWriteOptions`

```ts
export interface IdempotentWriteOptions
```

Options for the writes that can be made idempotent: a manual run and the two datastore row writes.

#### `RunWorkflowOptions`

```ts
export interface RunWorkflowOptions extends IdempotentWriteOptions
```

Options for a manual run: the idempotency key every retryable write takes, and the revision to run.

#### `RunWorkflowDraftOptions`

```ts
export interface RunWorkflowDraftOptions
```

What a run of an unsaved draft may name beside the document itself.

#### `ToolCall`

```ts
export interface ToolCall
```

One call of a tool a workflow publishes.

#### `PublishEvent`

```ts
export interface PublishEvent
```

One host event to publish: the recommended host → workflow path.

#### `TenantClientPoolOptions`

```ts
export interface TenantClientPoolOptions
```

Shared configuration for every tenant client a host builds.

#### `tenantClientFactory`

```ts
export function tenantClientFactory(shared: TenantClientPoolOptions): (tenantApiKey: string) => KilasFlowClient
```

Builds one fixed-credential client per tenant.


### Classes

#### `KilasFlowClient`

```ts
export class KilasFlowClient
```

The host-facing client.


### Methods

#### `constructor`

```ts
constructor(options: TransportOptions)
```


### Workflows

#### `listWorkflows`

```ts
listWorkflows(query?: WorkflowListQuery | AbortSignal, signal?: AbortSignal): Promise<WorkflowSummary[]>
```

Lists the tenant's workflows, newest first.

#### `getWorkflow`

```ts
getWorkflow(workflowId: string, signal?: AbortSignal): Promise<WorkflowResource>
```

#### `createWorkflow`

```ts
createWorkflow(document: WorkflowCreateInput, signal?: AbortSignal): Promise<WorkflowResource>
```

Creates a workflow. `document.metadata` is optional host metadata the workflow starts with; only the tenant's own key may set it (an agent token is refused with 403).

#### `updateWorkflow`

```ts
updateWorkflow(workflowId: string, document: WorkflowDocumentInput, signal?: AbortSignal): Promise<WorkflowResource>
```

#### `setWorkflowMetadata`

```ts
setWorkflowMetadata( workflowId: string, metadata: Record<string, string>, signal?: AbortSignal ): Promise<WorkflowResource>
```

Replaces a workflow's host metadata — the host's own key/value labels, such as an external reference or a folder — with `metadata`; `{}` clears it.

#### `deleteWorkflow`

```ts
deleteWorkflow(workflowId: string, signal?: AbortSignal): Promise<void>
```

#### `getWorkflowVersion`

```ts
getWorkflowVersion(workflowId: string, versionId: string, signal?: AbortSignal): Promise<WorkflowVersionResource>
```

Reads one immutable revision, such as the one an execution pinned.

#### `listWorkflowVersions`

```ts
listWorkflowVersions( workflowId: string, query: WorkflowVersionListQuery = {}, signal?: AbortSignal ): Promise<WorkflowVersionListResource>
```

Lists one workflow's revisions, newest first.

#### `publishWorkflowVersion`

```ts
publishWorkflowVersion( workflowId: string, versionId: string, reason?: string, signal?: AbortSignal ): Promise<WorkflowResource>
```

Publishes a revision so production traffic runs it.

#### `restoreWorkflowVersion`

```ts
restoreWorkflowVersion( workflowId: string, versionId: string, reason?: string, signal?: AbortSignal ): Promise<WorkflowResource>
```

Restores a revision's document into a new draft.

#### `listWorkflowPublishEvents`

```ts
listWorkflowPublishEvents(workflowId: string, signal?: AbortSignal): Promise<WorkflowPublishEventResource[]>
```

Reads a workflow's publish audit trail: what was published, unpublished, or restored.

#### `getWorkflowDiagnostics`

```ts
getWorkflowDiagnostics( workflowId: string, options: { versionId?: string } = {}, signal?: AbortSignal ): Promise<WorkflowDiagnosticsResource>
```

Reads the import report stored with a revision: what the n8n translation could not carry faithfully, per node and per field.

#### `listWorkflowWebhooks`

```ts
listWorkflowWebhooks(workflowId: string, signal?: AbortSignal): Promise<WebhookRouteResource[]>
```

Lists every webhook trigger's public address: the URL a sender is configured with, minted on the first read (or the first import) and reused forever, so it is known before activation and unchanged by it.

#### `getWorkflowContract`

```ts
getWorkflowContract(workflowId: string, signal?: AbortSignal): Promise<WorkflowContract>
```

Describes the workflow as something to call: the JSON Schema of the input its sub-workflow trigger declares and of the output in `settings.outputSchema`, for the revision a call would run (the active one, or the latest draft).

#### `activateWorkflow`

```ts
activateWorkflow(workflowId: string, signal?: AbortSignal): Promise<WorkflowResource>
```

#### `deactivateWorkflow`

```ts
deactivateWorkflow(workflowId: string, signal?: AbortSignal): Promise<WorkflowResource>
```

#### `runWorkflow`

```ts
async runWorkflow( workflowId: string, input?: unknown, options?: AbortSignal | RunWorkflowOptions ): Promise<{ id: string; status: string }>
```

Queues a manual run and returns immediately with the execution record.

#### `runWorkflowDraft`

```ts
runWorkflowDraft( workflowId: string, document: WorkflowDocumentInput, options: RunWorkflowDraftOptions = {} ): Promise<ExecutionRequestResource>
```

Queues a manual run of a document that is not saved: the workflow as an editor holds it, with its unsaved edits.

#### `validateWorkflowDocument`

```ts
validateWorkflowDocument(document: WorkflowDocumentInput, signal?: AbortSignal): Promise<ValidateWorkflowResource>
```

Compiles a document without saving it.

#### `duplicateWorkflow`

```ts
duplicateWorkflow( workflowId: string, options: { name?: string } = {}, signal?: AbortSignal ): Promise<WorkflowResource>
```

Copies a workflow's newest revision into a new workflow under the same tenant, named `<name> (copy)` unless one is given.


### Host events

#### `publishEvent`

```ts
async publishEvent( event: PublishEvent, options?: AbortSignal | IdempotentWriteOptions ): Promise<PublishEventResult>
```

Publishes one host event: the recommended host → workflow path.

#### `listEventSubscriptions`

```ts
async listEventSubscriptions(signal?: AbortSignal): Promise<string[]>
```

Lists the event types at least one active workflow of the tenant listens for.


### Tools

#### `listTools`

```ts
async listTools(signal?: AbortSignal): Promise<ToolResource[]>
```

Lists the tools the tenant's active workflows publish with a Tool Trigger. `name`, `description` and `inputSchema` are what a model API takes as a tool definition.

#### `callTool`

```ts
async callTool( name: string, call: ToolCall = {}, options?: AbortSignal | IdempotentWriteOptions ): Promise<ToolCallResource>
```

Calls a tool and waits for its answer: `succeeded` with the `result`, `failed`, or `running` when the workflow has not answered within 25 seconds.


### Executions

#### `listExecutions`

```ts
async listExecutions(query: ExecutionListQuery = {}, signal?: AbortSignal): Promise<ExecutionListResource>
```

#### `getExecution`

```ts
getExecution(executionId: string, signal?: AbortSignal): Promise<ExecutionResource>
```

#### `getExecutionDocument`

```ts
getExecutionDocument(executionId: string, signal?: AbortSignal): Promise<ExecutionDocumentResource>
```

Reads the workflow document an execution ran: the revision its `workflowVersionId` names, or, for a run of an unsaved draft (`draft: true`), the draft itself, which no revision holds.

#### `cancelExecution`

```ts
cancelExecution(executionId: string, signal?: AbortSignal): Promise<{ id: string; status: string }>
```

#### `retryExecution`

```ts
retryExecution(executionId: string, options?: AbortSignal | RetryExecutionOptions): Promise<ExecutionResource>
```

Queues a finished execution again, carrying its workflow, its revision and its input — the same queue path a manual run takes, with the revision named instead of resolved.

#### `deleteExecution`

```ts
deleteExecution(executionId: string, signal?: AbortSignal): Promise<void>
```

Permanently deletes a finished execution, with its node-run trace and the binary payloads it stored.

#### `evalExpression`

```ts
evalExpression( executionId: string, expression: string, options: { nodeId?: string } = {}, signal?: AbortSignal ): Promise<EvalExpressionResource>
```

Evaluates one expression against a finished execution's stored node outputs, exactly as the runtime would have evaluated it during the run.

#### `getExecutionBinary`

```ts
getExecutionBinary( executionId: string, binaryId: string, options: { download?: boolean } = {}, signal?: AbortSignal ): Promise<Blob>
```

Downloads a file a node produced or received during an execution, by the id on the item's `binary` reference.

#### `executionEventsUrl`

```ts
executionEventsUrl(executionId: string): string
```

Absolute URL of an execution's live event stream.


### Credentials

#### `listCredentialTypes`

```ts
listCredentialTypes(signal?: AbortSignal): Promise<CredentialTypeResource[]>
```

Lists the credential types a host can render a form for.

#### `listCredentials`

```ts
listCredentials(signal?: AbortSignal): Promise<CredentialResource[]>
```

#### `createCredential`

```ts
createCredential(body: CredentialBody, signal?: AbortSignal): Promise<CredentialResource>
```

#### `getCredential`

```ts
getCredential(credentialId: string, signal?: AbortSignal): Promise<CredentialResource>
```

#### `updateCredential`

```ts
updateCredential(credentialId: string, body: CredentialBody, signal?: AbortSignal): Promise<CredentialResource>
```

#### `deleteCredential`

```ts
deleteCredential(credentialId: string, signal?: AbortSignal): Promise<void>
```

#### `testCredential`

```ts
testCredential(credentialId: string, signal?: AbortSignal): Promise<TestCredentialResource>
```

Probes a stored credential and reports whether it actually works.

#### `testCredentialPayload`

```ts
testCredentialPayload(type: string, body: TestPayloadBody, signal?: AbortSignal): Promise<TestCredentialResource>
```

Probes an unsaved credential payload, e.g. to validate a form before storing it.


### Authentication and keys

#### `login`

```ts
login(credentials: LoginInputBody, signal?: AbortSignal): Promise<PrincipalResource>
```

Signs in with email and password.

#### `logout`

```ts
logout(signal?: AbortSignal): Promise<void>
```

#### `getMe`

```ts
getMe(signal?: AbortSignal): Promise<PrincipalResource>
```

Describes the tenant and identity this request authenticated as.

#### `listApiKeys`

```ts
listApiKeys(signal?: AbortSignal): Promise<ListAPIKeysOutputBody>
```

Lists this tenant's keys.

#### `createApiKey`

```ts
createApiKey(label: string, signal?: AbortSignal): Promise<CreatedAPIKeyResource>
```

Mints a key and returns it in full exactly once.

#### `revokeApiKey`

```ts
revokeApiKey(keyId: string, signal?: AbortSignal): Promise<APIKeyResource>
```

Revokes a key immediately and permanently, keeping the row for audit.

#### `createStreamTicket`

```ts
createStreamTicket(executionId: string, signal?: AbortSignal): Promise<StreamTicketResource>
```

Mints a single-use ticket for one execution's event stream.


### Tenants (operator surface)

#### `listTenants`

```ts
listTenants(signal?: AbortSignal): Promise<ListTenantsOutputBody>
```

Lists every tenant in the deployment, oldest first, with its account count.

#### `createTenant`

```ts
createTenant(input: CreateTenantInputBody, signal?: AbortSignal): Promise<TenantResource>
```

Adds a tenant.

#### `getTenant`

```ts
getTenant(tenantId: string, signal?: AbortSignal): Promise<TenantResource>
```

Reads one tenant, such as the resource a create answered with.

#### `getTenantUsage`

```ts
getTenantUsage(tenantId: string, params: GetTenantUsageParams = {}, signal?: AbortSignal): Promise<UsageResource>
```

One tenant's metered usage, the same report as `getUsage`, so a host can bill every customer from the operator key.

#### `updateTenant`

```ts
updateTenant(tenantId: string, input: UpdateTenantInputBody, signal?: AbortSignal): Promise<TenantResource>
```

Changes a tenant's settings and answers with the tenant as stored.

#### `deleteTenant`

```ts
deleteTenant(tenantId: string, signal?: AbortSignal): Promise<TenantDeletionResource>
```

Deletes a tenant and everything it owns — executions and their payload files, workflows and versions, credentials, schedules, webhook deliveries, datastores and their physical tables, accounts, keys, and finally the tenant row — and answers with what was removed, per table.

#### `createTenantApiKey`

```ts
createTenantApiKey( tenantId: string, input: CreateTenantAPIKeyInputBody, signal?: AbortSignal ): Promise<CreatedAPIKeyResource>
```

Mints a key on another tenant's behalf and returns it in full exactly once.

#### `listTenantUsers`

```ts
listTenantUsers(tenantId: string, signal?: AbortSignal): Promise<ListTenantUsersOutputBody>
```

Lists one tenant's accounts.

#### `createTenantUser`

```ts
createTenantUser(tenantId: string, input: CreateTenantUserInputBody, signal?: AbortSignal): Promise<UserResource>
```

Creates an account that can sign in immediately with the password it was given.

#### `disableTenantUser`

```ts
disableTenantUser(tenantId: string, userId: string, signal?: AbortSignal): Promise<UserResource>
```

Stops an account signing in from the next request onwards.

#### `enableTenantUser`

```ts
enableTenantUser(tenantId: string, userId: string, signal?: AbortSignal): Promise<UserResource>
```

Clears the offboarding marker, so the account signs in with the password it already had.

#### `setTenantUserPassword`

```ts
setTenantUserPassword( tenantId: string, userId: string, input: SetUserPasswordInputBody, signal?: AbortSignal ): Promise<UserResource>
```

Sets a new password: the operator's reset.


### Schedules

#### `listSchedules`

```ts
listSchedules(signal?: AbortSignal): Promise<ScheduleResource[]>
```

#### `createSchedule`

```ts
createSchedule(schedule: ScheduleBody, signal?: AbortSignal): Promise<ScheduleResource>
```

#### `updateSchedule`

```ts
updateSchedule(scheduleId: string, schedule: ScheduleBody, signal?: AbortSignal): Promise<ScheduleResource>
```

#### `deleteSchedule`

```ts
deleteSchedule(scheduleId: string, signal?: AbortSignal): Promise<void>
```

#### `previewSchedule`

```ts
previewSchedule(params: PreviewScheduleParams, signal?: AbortSignal): Promise<SchedulePreviewResource>
```

Reads a cron expression the way the scheduler will, without storing anything: its zone, its plain-language description and its next fire times.

#### `listScheduleTimezones`

```ts
listScheduleTimezones(signal?: AbortSignal): Promise<ScheduleTimezonesResource>
```

The IANA zones a `TZ=` prefix may name on this instance, UTC first.


### Overview

#### `getOverview`

```ts
getOverview(signal?: AbortSignal): Promise<OverviewResource>
```

The tenant in counts: workflows and schedules with how many are active, credentials, and the last 24 hours of executions by outcome with the five newest failures.


### Usage

#### `getUsage`

```ts
getUsage(params: GetUsageParams = {}, signal?: AbortSignal): Promise<UsageResource>
```

The caller's tenant's metered usage over a range of UTC days: executions by trigger and final status, their run time and node runs, and model calls and tokens per model. `from` defaults to the first day of the current month and `to` to today; `granularity` groups by `day`, `month` or into one `total`.


### Endpoints

#### `listEndpoints`

```ts
listEndpoints(signal?: AbortSignal): Promise<EndpointListResource>
```

Lists every API Endpoint the caller's tenant has published, sorted by path and method, with the public URL each answers at.

#### `getEndpointsOpenAPI`

```ts
getEndpointsOpenAPI(signal?: AbortSignal): Promise<Record<string, unknown>>
```

Returns the tenant's API as an OpenAPI 3.1 document: every endpoint, its parameters and request schemas, how callers authenticate, and the answers given before a run.

#### `getEndpointStats`

```ts
getEndpointStats(params: GetEndpointStatsParams = {}, signal?: AbortSignal): Promise<EndpointStatsListResource>
```

Counts each route's requests over a window (`1h`, `24h` or `7d`, default `24h`): how many, how many got a 4xx or a 5xx, and the median and 95th percentile time to answer.

#### `listEndpointRequests`

```ts
listEndpointRequests(params: ListEndpointRequestsParams = {}, signal?: AbortSignal): Promise<EndpointRequestListResource>
```

Lists requests the tenant's endpoints answered, newest first: route, status, time to answer, key prefix and run.

#### `listEndpointKeys`

```ts
listEndpointKeys(signal?: AbortSignal): Promise<EndpointKeyResource[]>
```

Lists the keys the tenant's endpoints accept, newest first, without their secrets.

#### `createEndpointKey`

```ts
createEndpointKey(key: EndpointKeyBody, signal?: AbortSignal): Promise<CreatedEndpointKeyResource>
```

Mints a key for the callers of the tenant's API endpoints.

#### `deleteEndpointKey`

```ts
deleteEndpointKey(keyId: string, signal?: AbortSignal): Promise<void>
```

Revokes a key: its holder is refused from the next request on.


### Variables

#### `listVariables`

```ts
listVariables(signal?: AbortSignal): Promise<VariableResource[]>
```

#### `createVariable`

```ts
createVariable(variable: VariableBody, signal?: AbortSignal): Promise<VariableResource>
```

Adds a variable.

#### `updateVariable`

```ts
updateVariable(variableId: string, variable: VariableBody, signal?: AbortSignal): Promise<VariableResource>
```

Replaces a variable's key and value.

#### `deleteVariable`

```ts
deleteVariable(variableId: string, signal?: AbortSignal): Promise<void>
```


### Notifications

#### `listNotificationDeliveries`

```ts
listNotificationDeliveries( query: ListNotificationDeliveriesParams = {}, signal?: AbortSignal ): Promise<NotificationDeliveryResource[]>
```

The caller's tenant's notification delivery log, newest first: each signed event with its attempts, the last response status and error, and when the next attempt is due. `status` narrows it to `pending`, `delivered` or `dead`; `limit` bounds it (1 to 200, default 50).


### Node catalogue

#### `listNodeTypes`

```ts
listNodeTypes(signal?: AbortSignal): Promise<Definition[]>
```

Lists the registered node types.

#### `nodeIconUrl`

```ts
nodeIconUrl(nodeType: string, options: { version?: string; theme?: GetNodeIconTheme } = {}): string
```

Absolute URL of a node's artwork, for an `<img src>`.

#### `loadNodePropertyOptions`

```ts
loadNodePropertyOptions( nodeType: string, input: LoadOptionsInputBody, signal?: AbortSignal ): Promise<LoadOptionsResource>
```

Resolves a node's dynamic property options against its current configuration.

#### `loadNodePropertySchema`

```ts
loadNodePropertySchema( nodeType: string, input: LoadOptionsInputBody, signal?: AbortSignal ): Promise<LoadSchemaResource>
```

Resolves a resource mapper's columns.

#### `getExpressionGrammar`

```ts
getExpressionGrammar(signal?: AbortSignal): Promise<ExpressionGrammar>
```

Reads the expression surface the editor validates against, served rather than duplicated.


### Interop

#### `importWorkflow`

```ts
importWorkflow(document: ImportWorkflowInputBody, signal?: AbortSignal): Promise<ImportedWorkflowResource>
```

Imports an n8n workflow as a KilasFlow draft.

#### `convertWorkflowFragment`

```ts
convertWorkflowFragment(input: ConvertFragmentInputBody, signal?: AbortSignal): Promise<ConvertedFragmentResource>
```

Translates n8n JSON — nodes copied from an n8n canvas, or a whole export — into KilasFlow nodes and connections, with the same translator `importWorkflow` uses, and saves nothing.

#### `exportWorkflow`

```ts
exportWorkflow(workflowId: string, signal?: AbortSignal): Promise<ExportedWorkflowResource>
```

Exports a workflow as n8n-compatible JSON plus what the format could not carry.


### System

#### `getHealth`

```ts
getHealth(signal?: AbortSignal): Promise<HealthOutputBody>
```

Liveness: the process is up.

#### `getReady`

```ts
getReady(signal?: AbortSignal): Promise<ReadyOutputBody>
```

Readiness: the instance can serve requests, including database reachability.


### Datastores

#### `getDatastore`

```ts
getDatastore(datastoreId: string, signal?: AbortSignal): Promise<DatastoreResource>
```

Reads one datastore with its live columns in definition order.

#### `getDatastoreEndpointWorkflow`

```ts
getDatastoreEndpointWorkflow( datastoreId: string, params: GetDatastoreEndpointWorkflowParams = {}, signal?: AbortSignal, ): Promise<DatastoreEndpointWorkflowOutputBody>
```

Drafts a workflow that serves the datastore as a REST resource: list (keyset pages), get, create, update and delete, each an API Endpoint with a request schema built from the columns.

#### `listDatastoreRows`

```ts
listDatastoreRows( datastoreId: string, query: WithFilterObject<ListDatastoreRowsParams> = {}, signal?: AbortSignal ): Promise<RowListOutputBody>
```

Lists one datastore's rows with the cursor for the next page, in id order or in the order of `sort` (`'column'`, `'column:asc'` or `'column:desc'`, at most 5 keys; id breaks ties, NULL sorts first ascending and last descending).

#### `countDatastoreRows`

```ts
countDatastoreRows( datastoreId: string, query: WithFilterObject<CountDatastoreRowsParams> = {}, signal?: AbortSignal ): Promise<RowCountOutputBody>
```

Counts the rows that match the same flat filter triples {@link listDatastoreRows} takes; with no filter it counts the whole table.

#### `getDatastoreRow`

```ts
getDatastoreRow(datastoreId: string, rowId: number, signal?: AbortSignal): Promise<GetDatastoreRow200>
```

Returns one row by id.


### Datastore management

#### `listDatastores`

```ts
listDatastores(signal?: AbortSignal): Promise<DatastoreListOutputBody>
```

Lists every datastore in the workspace.

#### `createDatastore`

```ts
createDatastore(input: { name: string; columns?: DatastoreColumn[] }, signal?: AbortSignal): Promise<DatastoreResource>
```

Creates a datastore; columns may arrive with it or be added afterwards through {@link addDatastoreColumn}.

#### `renameDatastore`

```ts
renameDatastore(datastoreId: string, name: string, signal?: AbortSignal): Promise<DatastoreResource>
```

Renames a datastore; columns change through the column methods.

#### `deleteDatastore`

```ts
deleteDatastore(datastoreId: string, signal?: AbortSignal): Promise<void>
```

Deletes a datastore and every row it holds.

#### `clearDatastore`

```ts
clearDatastore(datastoreId: string, signal?: AbortSignal): Promise<ClearedDatastoreOutputBody>
```

Deletes every row and keeps the schema.

#### `addDatastoreColumn`

```ts
addDatastoreColumn(datastoreId: string, column: DatastoreColumn, signal?: AbortSignal): Promise<DatastoreColumnResource>
```

Appends one user column to a datastore.

#### `renameDatastoreColumn`

```ts
renameDatastoreColumn( datastoreId: string, columnName: string, newName: string, signal?: AbortSignal ): Promise<DatastoreColumnResource>
```

Renames one user column.

#### `setDatastoreColumnUnique`

```ts
setDatastoreColumnUnique( datastoreId: string, columnName: string, unique: boolean, signal?: AbortSignal ): Promise<DatastoreColumnResource>
```

Makes one user column refuse repeated values, or allow them again.

#### `deleteDatastoreColumn`

```ts
deleteDatastoreColumn(datastoreId: string, columnName: string, signal?: AbortSignal): Promise<void>
```

Removes one user column.

#### `updateDatastoreRows`

```ts
async updateDatastoreRows( datastoreId: string, filter: Filter, values: UpdateRowsInputBody['values'], signal?: AbortSignal ): Promise<UpdateRowsOutputBody>
```

Sets columns on every row matching the filter and reads the touched rows back with the match count.

#### `deleteDatastoreRows`

```ts
async deleteDatastoreRows(datastoreId: string, filter: Filter, signal?: AbortSignal): Promise<DeleteRowsOutputBody>
```

Removes every row matching the filter and reads the removed rows back with the count.

#### `upsertDatastoreRow`

```ts
async upsertDatastoreRow( datastoreId: string, filter: Filter, values: UpsertRowInputBody['values'], options?: AbortSignal | IdempotentWriteOptions ): Promise<UpsertRowOutputBody>
```

Updates every row matching the filter, or inserts one row from the values when nothing matches.

#### `incrementDatastoreRows`

```ts
async incrementDatastoreRows( datastoreId: string, filter: Filter, column: string, amount = 1, signal?: AbortSignal ): Promise<IncrementRowsOutputBody>
```

Adds to a number column on every row matching the filter, in one statement, and resolves the rows as that statement left them.

#### `exportDatastoreRows`

```ts
exportDatastoreRows( datastoreId: string, options: { includeSystemColumns?: boolean } = {}, signal?: AbortSignal ): Promise<string>
```

Streams the datastore's rows as RFC 4180 CSV in id order — one header row plus one record per row — and resolves the file as text.

#### `importDatastoreRows`

```ts
importDatastoreRows( datastoreId: string, file: string | readonly Record<string, unknown>[], options: DatastoreImportOptions & { async: true } ): Promise<DatastoreImportJobResource>
```

Imports rows from a CSV file with a header row naming user columns, a JSON array of row objects, or NDJSON with one row object per line.

#### `importDatastoreRows`

```ts
importDatastoreRows( datastoreId: string, file: string | readonly Record<string, unknown>[], options?: AbortSignal | (DatastoreImportOptions & { async?: false }) ): Promise<CSVImportReport>
```

#### `importDatastoreRows`

```ts
importDatastoreRows( datastoreId: string, file: string | readonly Record<string, unknown>[], options: AbortSignal | DatastoreImportOptions = {} ): Promise<CSVImportReport | DatastoreImportJobResource>
```

#### `getDatastoreImport`

```ts
getDatastoreImport(datastoreId: string, jobId: string, signal?: AbortSignal): Promise<DatastoreImportJobResource>
```

Reads an asynchronous import's job: `state` is `queued` or `running` while it is pending, `succeeded` once every row is written, and `failed` when none was — with the same per-row report in `failed` a synchronous import would have answered with.

#### `uploadDatastoreFile`

```ts
uploadDatastoreFile( datastoreId: string, rowId: number, column: string, file: Blob | ArrayBuffer | ArrayBufferView, options: { name?: string; contentType?: string; signal?: AbortSignal } = {} ): Promise<GetDatastoreRow200>
```

Uploads a file into one row's `file` cell, replacing (and deleting) any file it held, and resolves the row with the cell's new metadata.

#### `downloadDatastoreFile`

```ts
downloadDatastoreFile(datastoreId: string, rowId: number, column: string, signal?: AbortSignal): Promise<Blob>
```

Downloads the file a row's `file` cell holds, as a Blob.

#### `clearDatastoreFile`

```ts
clearDatastoreFile(datastoreId: string, rowId: number, column: string, signal?: AbortSignal): Promise<GetDatastoreRow200>
```

Empties a row's `file` cell and deletes its file, resolving the row.

#### `insertDatastoreRow`

```ts
async insertDatastoreRow( datastoreId: string, values: InsertRowInputBody['values'], options?: AbortSignal | IdempotentWriteOptions ): Promise<InsertDatastoreRow201>
```

Writes one row and reads it back.


### Embedding

#### `createEmbedSession`

```ts
async createEmbedSession(request: EmbedSessionRequest, signal?: AbortSignal): Promise<EmbedSessionResource>
```

Mints a short-lived session for one host origin, scoped to one workflow, one datastore, or one workspace folder (`workspace`).


## Browser entry point (`@kilaslab/flow-sdk/browser`)

The page half: mount the embedded editor, drive it, and watch a run. Nothing here needs or accepts a privileged API key.


### Exports

#### `EmbedSessionHandle`

```ts
export interface EmbedSessionHandle
```

What `createEmbedSession` returned, as the browser receives it.

#### `EMBED_PROTOCOL_VERSION`

```ts
export const EMBED_PROTOCOL_VERSION = 2
```

The postMessage protocol this SDK speaks with the embedded editor.

#### `MountOptions`

```ts
export interface MountOptions
```

#### `EditorEvent`

```ts
export type EditorEvent = | { type: 'ready'; workflowId: string; /** The frame's protocol version; 1 when the frame did not say. */ protocol: number } | { type: 'workflow-saved'; workflowId: string; revision: number } /** A revision was pinned as the one production traffic runs. */ | { type: 'workflow-published'; workflowId: string; versionId: string; revision: number } | { type: 'execution-started'; workflowId: string; executionId: string } | { type: 'execution-finished'; workflowId: string; executionId: string; status: string } /** The canvas gained or lost unsaved edits (`dirty` is the new state). */ | { type: 'dirty-changed'; workflowId: string; dirty: boolean } /** * The session token is sixty seconds from expiring (or already past it). * Mint a fresh session and hand it over with `setSession` — the editor is * not reloaded and the user's work survives. */ | { type: 'session-expiring'; workflowId: string; expiresAt: string } /** * The server refused the token outright. Nothing this frame can do will * recover it: mint a new session and `setSession` it, or unmount. */ | { type: 'unauthorized'; workflowId: string }
```

Messages the embedded editor sends to its host.

#### `CommandFailure`

```ts
export type CommandFailure = { ok: false; code: string; message?: string; dirty?: boolean }
```

A command the host sent was refused; `code` names the refusal.

#### `SaveResult`

```ts
export type SaveResult = { ok: true; saved: boolean; dirty: boolean; revision?: number } | CommandFailure
```

#### `RunResult`

```ts
export type RunResult = { ok: true; executionId: string | null; status?: string } | CommandFailure
```

#### `FocusResult`

```ts
export type FocusResult = { ok: true } | CommandFailure
```

#### `MountedEditor`

```ts
export interface MountedEditor
```

#### `mountWorkflowEditor`

```ts
export function mountWorkflowEditor(options: MountOptions): MountedEditor
```

Mounts the embedded editor in an iframe and performs the session handshake.

#### `ExecutionListFilters`

```ts
export interface ExecutionListFilters
```

The filters an embedded run list opens with.

#### `MountExecutionsOptions`

```ts
export interface MountExecutionsOptions
```

What `mountExecutions` takes: the editor's mount options without the commands, plus the list's opening filters.

#### `MountedExecutions`

```ts
export interface MountedExecutions
```

The mounted run list: no commands, because the list and its traces change nothing.

#### `mountExecutions`

```ts
export function mountExecutions(options: MountExecutionsOptions): MountedExecutions
```

Mounts the session workflow's run history in an iframe.

#### `DatastoreRowsChange`

```ts
export type DatastoreRowsChange = 'inserted' | 'updated' | 'deleted' | 'imported'
```

How a row change in the embedded grid came about.

#### `DatastoreEvent`

```ts
export type DatastoreEvent = | { type: 'ready'; datastoreId: string; protocol: number } | { type: 'rows-changed'; datastoreId: string; change: DatastoreRowsChange; count: number } | { type: 'session-expiring'; datastoreId: string; expiresAt: string } | { type: 'unauthorized'; datastoreId: string } | { type: 'error'; datastoreId: string; code: string; message?: string }
```

Messages the embedded data table grid sends to its host.

#### `RefreshResult`

```ts
export type RefreshResult = { ok: true } | CommandFailure
```

What `refresh()` answers.

#### `MountDatastoreOptions`

```ts
export interface MountDatastoreOptions
```

What `mountDatastore` takes.

#### `MountedDatastore`

```ts
export interface MountedDatastore
```

The mounted data table grid.

#### `mountDatastore`

```ts
export function mountDatastore(options: MountDatastoreOptions): MountedDatastore
```

Mounts one data table as a grid in an iframe (FEAT-9ep5pw).

#### `ExecutionEvent`

```ts
export interface ExecutionEvent
```

One standardized execution event, as the live feed sends it.

#### `ExecutionEventOptions`

```ts
export interface ExecutionEventOptions
```

#### `subscribeExecutionEvents`

```ts
export function subscribeExecutionEvents(options: ExecutionEventOptions): () => void
```

Subscribes to an execution's live events.


## Shared (`@kilaslab/flow-sdk`)

What both halves use. The root entry point re-exports the server and browser modules plus the generated model types, so a non-browser-restricted bundle imports `@kilaslab/flow-sdk` once.


### Exports

#### `ProblemDetail`

```ts
export interface ProblemDetail
```

RFC 9457 problem document, as the API returns it.

#### `TransportOptions`

```ts
export interface TransportOptions
```


### Classes

#### `KilasFlowError`

```ts
export class KilasFlowError
```

Every non-success response becomes one of these.

#### `Transport`

```ts
export class Transport
```


### Methods

#### `constructor`

```ts
constructor(status: number, message: string, problem?: ProblemDetail, retryAfterSeconds?: number)
```

#### `constructor`

```ts
constructor(options: TransportOptions)
```

#### `url`

```ts
url(path: string, query?: Record<string, string | number | boolean | string[] | undefined>): string
```

Builds an absolute API URL with encoded query parameters.

