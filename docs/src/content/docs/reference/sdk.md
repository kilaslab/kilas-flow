---
title: SDK reference
description: "Every method, function and type of @kilaslab/flow-sdk."
---

<!-- Generated from sdk/src and sdk/package.json by scripts/generate-sdk-reference.mjs. Do not edit by hand. -->

This is version 0.2.0. The [JavaScript SDK guide](/guides/sdk/) shows how to install and use it.

| Import | For |
| --- | --- |
| `@kilaslab/flow-sdk` | Everything, and the types of the API. Not for a browser. |
| `@kilaslab/flow-sdk/server` | Your server: the client for the API. |
| `@kilaslab/flow-sdk/browser` | Your page: the embedded editor and the events of a run. |

A method that sends a request also takes an `AbortSignal` as its last argument. The signatures below leave it out.

## Server

Import from `@kilaslab/flow-sdk/server`. The client holds your API key, so never send this module to a browser. Make one client for each key.

### Functions

#### `datastoreFilter`

```ts
function datastoreFilter(type: 'and' | 'or', conditions: DatastoreFilterCondition[], groups: Filter[] = []): Filter
```

Builds the wire filter `{type, filters: [{columnName, condition, value}]}` verbatim — the server is the authority on the shape, so the builder produces it rather than inventing a friendlier dialect.

#### `paginateCursor`

```ts
function* paginateCursor<T>(fetchPage: (cursor?: string) => Promise<CursorPage<T>>): AsyncGenerator<T, void, void>
```

Pages a cursor listing to exhaustion, yielding items across every page.

#### `tenantClientFactory`

```ts
function tenantClientFactory(shared: TenantClientPoolOptions): (tenantApiKey: string) => KilasFlowClient
```

Builds one fixed-credential client per tenant.

### KilasFlowClient

```ts
new KilasFlowClient(options: TransportOptions)
```

The host-facing client.

### Workflows

#### `listWorkflows`

```ts
listWorkflows(query?: WorkflowListQuery | AbortSignal): Promise<WorkflowSummary[]>
```

Lists the tenant's workflows, newest first.

#### `getWorkflow`

```ts
getWorkflow(workflowId: string): Promise<WorkflowResource>
```

#### `createWorkflow`

```ts
createWorkflow(document: WorkflowCreateInput): Promise<WorkflowResource>
```

Creates a workflow. `document.metadata` is optional host metadata the workflow starts with; only the tenant's own key may set it (an agent token is refused with 403).

#### `updateWorkflow`

```ts
updateWorkflow(workflowId: string, document: WorkflowDocumentInput): Promise<WorkflowResource>
```

#### `setWorkflowMetadata`

```ts
setWorkflowMetadata(workflowId: string, metadata: Record<string, string>): Promise<WorkflowResource>
```

Replaces a workflow's host metadata — the host's own key/value labels, such as an external reference or a folder — with `metadata`; `{}` clears it.

#### `deleteWorkflow`

```ts
deleteWorkflow(workflowId: string): Promise<void>
```

#### `getWorkflowVersion`

```ts
getWorkflowVersion(workflowId: string, versionId: string): Promise<WorkflowVersionResource>
```

Reads one immutable revision, such as the one an execution pinned.

#### `listWorkflowVersions`

```ts
listWorkflowVersions(workflowId: string, query: WorkflowVersionListQuery = {}): Promise<WorkflowVersionListResource>
```

Lists one workflow's revisions, newest first.

#### `publishWorkflowVersion`

```ts
publishWorkflowVersion(workflowId: string, versionId: string, reason?: string): Promise<ActivationResource>
```

Publishes a revision so production traffic runs it.

#### `getWorkflowStaging`

```ts
getWorkflowStaging(workflowId: string): Promise<StagingResource>
```

What a workflow has on staging beside production: the revisions, where staging answers, and in `needs` each credential, data table, workflow and collection that staging uses a counterpart for.

#### `stageWorkflow`

```ts
stageWorkflow(workflowId: string, staging: StageWorkflowInputBody = {}): Promise<StagingResource>
```

Serves a revision, the latest when none is named, at the workflow's staging address with the counterparts chosen for it.

#### `unstageWorkflow`

```ts
unstageWorkflow(workflowId: string): Promise<StagingResource>
```

Takes a workflow off staging.

#### `promoteWorkflowStaging`

```ts
promoteWorkflowStaging(workflowId: string, move: MoveVersionInputBody = {}): Promise<ActivationResource>
```

Publishes exactly the revision on staging, with production's own credentials and data.

#### `rollbackWorkflow`

```ts
rollbackWorkflow(workflowId: string, move: MoveVersionInputBody = {}): Promise<ActivationResource>
```

Publishes the revision production ran before this one.

#### `restoreWorkflowVersion`

```ts
restoreWorkflowVersion(workflowId: string, versionId: string, reason?: string): Promise<WorkflowResource>
```

Restores a revision's document into a new draft.

#### `listWorkflowPublishEvents`

```ts
listWorkflowPublishEvents(workflowId: string): Promise<WorkflowPublishEventResource[]>
```

Reads a workflow's publish audit trail: what was published, unpublished, or restored.

#### `getWorkflowDiagnostics`

```ts
getWorkflowDiagnostics(workflowId: string, options: { versionId?: string } = {}): Promise<WorkflowDiagnosticsResource>
```

Reads the import report stored with a revision: what the n8n translation could not carry faithfully, per node and per field.

#### `listWorkflowWebhooks`

```ts
listWorkflowWebhooks(workflowId: string): Promise<WebhookRouteResource[]>
```

Lists every webhook trigger's public address: the URL a sender is configured with, minted on the first read (or the first import) and reused forever, so it is known before activation and unchanged by it.

#### `listenForWebhookRequest`

```ts
listenForWebhookRequest(workflowId: string, nodeId: string, options: { seconds?: number; restart?: boolean } = {}): Promise<WebhookListenResource>
```

Lets a webhook trigger of a workflow that is not active take one real request, for five minutes or `seconds`, without running anything.

#### `getWebhookListen`

```ts
getWebhookListen(workflowId: string, nodeId: string): Promise<WebhookListenResource>
```

Says whether a trigger still waits for its test request, with the request once it came.

#### `stopWebhookListen`

```ts
stopWebhookListen(workflowId: string, nodeId: string): Promise<void>
```

Stops waiting for a test request, and deletes the one that came.

#### `listWorkflowTriggers`

```ts
listWorkflowTriggers(workflowId: string): Promise<WorkflowTriggerResource[]>
```

Lists how the triggers that poll a service or hold a connection open are doing.

#### `getWorkflowContract`

```ts
getWorkflowContract(workflowId: string): Promise<WorkflowContract>
```

Describes the workflow as something to call: the JSON Schema of the input its sub-workflow trigger declares and of the output in `settings.outputSchema`, for the revision a call would run (the active one, or the latest draft).

#### `activateWorkflow`

```ts
activateWorkflow(workflowId: string): Promise<ActivationResource>
```

#### `deactivateWorkflow`

```ts
deactivateWorkflow(workflowId: string): Promise<WorkflowResource>
```

#### `runWorkflow`

```ts
runWorkflow(workflowId: string, input?: unknown, options?: AbortSignal | RunWorkflowOptions): Promise<{ id: string; status: string }>
```

Queues a manual run and returns immediately with the execution record.

#### `runWorkflowDraft`

```ts
runWorkflowDraft(workflowId: string, document: WorkflowDocumentInput, options: RunWorkflowDraftOptions = {}): Promise<ExecutionRequestResource>
```

Queues a manual run of a document that is not saved: the workflow as an editor holds it, with its unsaved edits.

#### `validateWorkflowDocument`

```ts
validateWorkflowDocument(document: WorkflowDocumentInput): Promise<ValidateWorkflowResource>
```

Compiles a document without saving it.

#### `duplicateWorkflow`

```ts
duplicateWorkflow(workflowId: string, options: { name?: string } = {}): Promise<WorkflowResource>
```

Copies a workflow's newest revision into a new workflow under the same tenant, named `<name> (copy)` unless one is given.

### Host events

#### `publishEvent`

```ts
publishEvent(event: PublishEvent, options?: AbortSignal | IdempotentWriteOptions): Promise<PublishEventResult>
```

Publishes one host event: the recommended host → workflow path.

#### `listEventSubscriptions`

```ts
listEventSubscriptions(): Promise<string[]>
```

Lists the event types at least one active workflow of the tenant listens for.

### Tools

#### `listTools`

```ts
listTools(): Promise<ToolResource[]>
```

Lists the tools the tenant's active workflows publish with a Tool Trigger. `name`, `description` and `inputSchema` are what a model API takes as a tool definition.

#### `callTool`

```ts
callTool(name: string, call: ToolCall = {}, options?: AbortSignal | IdempotentWriteOptions): Promise<ToolCallResource>
```

Calls a tool and waits for its answer: `succeeded` with the `result`, `failed`, or `running` when the workflow has not answered within 25 seconds.

### Executions

#### `listExecutions`

```ts
listExecutions(query: ExecutionListQuery = {}): Promise<ExecutionListResource>
```

#### `getExecution`

```ts
getExecution(executionId: string): Promise<ExecutionResource>
```

#### `getExecutionDocument`

```ts
getExecutionDocument(executionId: string): Promise<ExecutionDocumentResource>
```

Reads the workflow document an execution ran: the revision its `workflowVersionId` names, or, for a run of an unsaved draft (`draft: true`), the draft itself, which no revision holds.

#### `cancelExecution`

```ts
cancelExecution(executionId: string): Promise<{ id: string; status: string }>
```

#### `retryExecution`

```ts
retryExecution(executionId: string, options?: AbortSignal | RetryExecutionOptions): Promise<ExecutionResource>
```

Queues a finished execution again, carrying its workflow, its revision and its input — the same queue path a manual run takes, with the revision named instead of resolved.

#### `deleteExecution`

```ts
deleteExecution(executionId: string): Promise<void>
```

Permanently deletes a finished execution, with its node-run trace and the binary payloads it stored.

#### `evalExpression`

```ts
evalExpression(executionId: string, expression: string, options: { nodeId?: string } = {}): Promise<EvalExpressionResource>
```

Evaluates one expression against a finished execution's stored node outputs, exactly as the runtime would have evaluated it during the run.

#### `getExecutionBinary`

```ts
getExecutionBinary(executionId: string, binaryId: string, options: { download?: boolean } = {}): Promise<Blob>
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
listCredentialTypes(): Promise<CredentialTypeResource[]>
```

Lists the credential types a host can render a form for.

#### `listCredentials`

```ts
listCredentials(): Promise<CredentialResource[]>
```

#### `createCredential`

```ts
createCredential(body: CredentialBody): Promise<CredentialResource>
```

#### `getCredential`

```ts
getCredential(credentialId: string): Promise<CredentialResource>
```

#### `updateCredential`

```ts
updateCredential(credentialId: string, body: CredentialBody): Promise<CredentialResource>
```

#### `deleteCredential`

```ts
deleteCredential(credentialId: string): Promise<void>
```

#### `testCredential`

```ts
testCredential(credentialId: string): Promise<TestCredentialResource>
```

Probes a stored credential and reports whether it actually works.

#### `testCredentialPayload`

```ts
testCredentialPayload(type: string, body: TestPayloadBody): Promise<TestCredentialResource>
```

Probes an unsaved credential payload, e.g. to validate a form before storing it.

### Authentication and keys

#### `login`

```ts
login(credentials: LoginInputBody): Promise<PrincipalResource>
```

Signs in with email and password.

#### `logout`

```ts
logout(): Promise<void>
```

#### `getMe`

```ts
getMe(): Promise<PrincipalResource>
```

Describes the tenant and identity this request authenticated as.

#### `listApiKeys`

```ts
listApiKeys(): Promise<ListAPIKeysOutputBody>
```

Lists this tenant's keys.

#### `createApiKey`

```ts
createApiKey(label: string): Promise<CreatedAPIKeyResource>
```

Mints a key and returns it in full exactly once.

#### `revokeApiKey`

```ts
revokeApiKey(keyId: string): Promise<APIKeyResource>
```

Revokes a key immediately and permanently, keeping the row for audit.

#### `createStreamTicket`

```ts
createStreamTicket(executionId: string): Promise<StreamTicketResource>
```

Mints a single-use ticket for one execution's event stream.

### Tenants (operator surface)

#### `listTenants`

```ts
listTenants(): Promise<ListTenantsOutputBody>
```

Lists every tenant in the deployment, oldest first, with its account count.

#### `createTenant`

```ts
createTenant(input: CreateTenantInputBody): Promise<TenantResource>
```

Adds a tenant.

#### `getTenant`

```ts
getTenant(tenantId: string): Promise<TenantResource>
```

Reads one tenant, such as the resource a create answered with.

#### `getTenantUsage`

```ts
getTenantUsage(tenantId: string, params: GetTenantUsageParams = {}): Promise<UsageResource>
```

One tenant's metered usage, the same report as `getUsage`, so a host can bill every customer from the operator key.

#### `updateTenant`

```ts
updateTenant(tenantId: string, input: UpdateTenantInputBody): Promise<TenantResource>
```

Changes a tenant's settings and answers with the tenant as stored.

#### `deleteTenant`

```ts
deleteTenant(tenantId: string): Promise<TenantDeletionResource>
```

Deletes a tenant and everything it owns — executions and their payload files, workflows and versions, credentials, schedules, webhook deliveries, datastores and their physical tables, accounts, keys, and finally the tenant row — and answers with what was removed, per table.

#### `createTenantApiKey`

```ts
createTenantApiKey(tenantId: string, input: CreateTenantAPIKeyInputBody): Promise<CreatedAPIKeyResource>
```

Mints a key on another tenant's behalf and returns it in full exactly once.

#### `listTenantUsers`

```ts
listTenantUsers(tenantId: string): Promise<ListTenantUsersOutputBody>
```

Lists one tenant's accounts.

#### `createTenantUser`

```ts
createTenantUser(tenantId: string, input: CreateTenantUserInputBody): Promise<UserResource>
```

Creates an account that can sign in immediately with the password it was given.

#### `disableTenantUser`

```ts
disableTenantUser(tenantId: string, userId: string): Promise<UserResource>
```

Stops an account signing in from the next request onwards.

#### `enableTenantUser`

```ts
enableTenantUser(tenantId: string, userId: string): Promise<UserResource>
```

Clears the offboarding marker, so the account signs in with the password it already had.

#### `setTenantUserPassword`

```ts
setTenantUserPassword(tenantId: string, userId: string, input: SetUserPasswordInputBody): Promise<UserResource>
```

Sets a new password: the operator's reset.

### Schedules

#### `listSchedules`

```ts
listSchedules(): Promise<ScheduleResource[]>
```

#### `createSchedule`

```ts
createSchedule(schedule: ScheduleBody): Promise<ScheduleResource>
```

#### `updateSchedule`

```ts
updateSchedule(scheduleId: string, schedule: ScheduleBody): Promise<ScheduleResource>
```

#### `deleteSchedule`

```ts
deleteSchedule(scheduleId: string): Promise<void>
```

#### `previewSchedule`

```ts
previewSchedule(params: PreviewScheduleParams): Promise<SchedulePreviewResource>
```

Reads a cron expression the way the scheduler will, without storing anything: its zone, its plain-language description and its next fire times.

#### `listScheduleTimezones`

```ts
listScheduleTimezones(): Promise<ScheduleTimezonesResource>
```

The IANA zones a `TZ=` prefix may name on this instance, UTC first.

### Overview

#### `getOverview`

```ts
getOverview(): Promise<OverviewResource>
```

The tenant in counts: workflows and schedules with how many are active, credentials, and the last 24 hours of executions by outcome with the five newest failures.

### Usage

#### `getUsage`

```ts
getUsage(params: GetUsageParams = {}): Promise<UsageResource>
```

The caller's tenant's metered usage over a range of UTC days: executions by trigger and final status, their run time and node runs, and model calls and tokens per model. `from` defaults to the first day of the current month and `to` to today; `granularity` groups by `day`, `month` or into one `total`.

### Endpoints

#### `listEndpoints`

```ts
listEndpoints(signal?: AbortSignal, params: ListEndpointsParams = {}): Promise<EndpointListResource>
```

Lists every API Endpoint the caller's tenant has published, sorted by path and method, with the public URL each answers at.

#### `getEndpointsOpenAPI`

```ts
getEndpointsOpenAPI(signal?: AbortSignal, params: GetEndpointsOpenapiParams = {}): Promise<Record<string, unknown>>
```

Returns the tenant's API as an OpenAPI 3.1 document: every endpoint, its parameters and request schemas, how callers authenticate, and the answers given before a run.

#### `getEndpointStats`

```ts
getEndpointStats(params: GetEndpointStatsParams = {}): Promise<EndpointStatsListResource>
```

Counts each route's requests over a window (`1h`, `24h` or `7d`, default `24h`): how many, how many got a 4xx or a 5xx, and the median and 95th percentile time to answer.

#### `listEndpointRequests`

```ts
listEndpointRequests(params: ListEndpointRequestsParams = {}): Promise<EndpointRequestListResource>
```

Lists requests the tenant's endpoints answered, newest first: route, status, time to answer, key prefix and run.

#### `setEndpointHost`

```ts
setEndpointHost(host: EndpointHostBody): Promise<EndpointHostResource>
```

Serves the tenant's endpoints at the root of a host of its own, such as `api.acme.com`, in place of the one it had.

#### `getEndpointHost`

```ts
getEndpointHost(host?: string): Promise<EndpointHostResource>
```

Reads the host the tenant's endpoints are served at.

#### `listEndpointHosts`

```ts
listEndpointHosts(): Promise<ListEndpointHostsOutputBody>
```

Lists every tenant's API host, for the operator.

#### `removeEndpointHost`

```ts
removeEndpointHost(host: string): Promise<void>
```

Takes an API host from the tenant that has it, for the operator.

#### `deleteEndpointHost`

```ts
deleteEndpointHost(): Promise<void>
```

Stops serving the endpoints at the tenant's own host.

#### `listEndpointKeys`

```ts
listEndpointKeys(): Promise<EndpointKeyResource[]>
```

Lists the keys the tenant's endpoints accept, newest first, without their secrets.

#### `createEndpointKey`

```ts
createEndpointKey(key: EndpointKeyBody): Promise<CreatedEndpointKeyResource>
```

Mints a key for the callers of the tenant's API endpoints.

#### `deleteEndpointKey`

```ts
deleteEndpointKey(keyId: string): Promise<void>
```

Revokes a key: its holder is refused from the next request on.

### Variables

#### `listVariables`

```ts
listVariables(): Promise<VariableResource[]>
```

#### `createVariable`

```ts
createVariable(variable: VariableBody): Promise<VariableResource>
```

Adds a variable.

#### `updateVariable`

```ts
updateVariable(variableId: string, variable: VariableBody): Promise<VariableResource>
```

Replaces a variable's key and value.

#### `deleteVariable`

```ts
deleteVariable(variableId: string): Promise<void>
```

### Notifications

#### `listNotificationDeliveries`

```ts
listNotificationDeliveries(query: ListNotificationDeliveriesParams = {}): Promise<NotificationDeliveryResource[]>
```

The caller's tenant's notification delivery log, newest first: each signed event with its attempts, the last response status and error, and when the next attempt is due. `status` narrows it to `pending`, `delivered` or `dead`; `limit` bounds it (1 to 200, default 50).

### Node catalogue

#### `listNodeTypes`

```ts
listNodeTypes(): Promise<Definition[]>
```

Lists the registered node types.

#### `nodeIconUrl`

```ts
nodeIconUrl(nodeType: string, options: { version?: string; theme?: GetNodeIconTheme } = {}): string
```

Absolute URL of a node's artwork, for an `<img src>`.

#### `loadNodePropertyOptions`

```ts
loadNodePropertyOptions(nodeType: string, input: LoadOptionsInputBody): Promise<LoadOptionsResource>
```

Resolves a node's dynamic property options against its current configuration.

#### `loadNodePropertySchema`

```ts
loadNodePropertySchema(nodeType: string, input: LoadOptionsInputBody): Promise<LoadSchemaResource>
```

Resolves a resource mapper's columns.

#### `getExpressionGrammar`

```ts
getExpressionGrammar(): Promise<ExpressionGrammar>
```

Reads the expression surface the editor validates against, served rather than duplicated.

### Interop

#### `importWorkflow`

```ts
importWorkflow(document: ImportWorkflowInputBody): Promise<ImportedWorkflowResource>
```

Imports an n8n workflow as a KilasFlow draft.

#### `importWorkflows`

```ts
importWorkflows(input: ImportWorkflowsInputBody): Promise<ImportAllResource>
```

Imports every workflow of one or more n8n export files in one go, as drafts, with the calls between them connected.

#### `convertWorkflowFragment`

```ts
convertWorkflowFragment(input: ConvertFragmentInputBody): Promise<ConvertedFragmentResource>
```

Translates n8n JSON — nodes copied from an n8n canvas, or a whole export — into KilasFlow nodes and connections, with the same translator `importWorkflow` uses, and saves nothing.

#### `exportWorkflow`

```ts
exportWorkflow(workflowId: string): Promise<ExportedWorkflowResource>
```

Exports a workflow as n8n-compatible JSON plus what the format could not carry.

### System

#### `getHealth`

```ts
getHealth(): Promise<HealthOutputBody>
```

Liveness: the process is up.

#### `getReady`

```ts
getReady(): Promise<ReadyOutputBody>
```

Readiness: the instance can serve requests, including database reachability.

#### `getUpdates`

```ts
getUpdates(): Promise<UpdatesOutputBody>
```

The newest version the server knows of, and the published security faults of the one that runs.

#### `checkUpdates`

```ts
checkUpdates(): Promise<UpdatesOutputBody>
```

Has the server ask GitHub for a newer version and for security faults now.

### Datastores

#### `getDatastore`

```ts
getDatastore(datastoreId: string): Promise<DatastoreResource>
```

Reads one datastore with its live columns in definition order.

#### `getDatastoreEndpointWorkflow`

```ts
getDatastoreEndpointWorkflow(datastoreId: string, params: GetDatastoreEndpointWorkflowParams = {}): Promise<DatastoreEndpointWorkflowOutputBody>
```

Drafts a workflow that serves the datastore as a REST resource: list (keyset pages), get, create, update and delete, each an API Endpoint with a request schema built from the columns.

#### `listDatastoreRows`

```ts
listDatastoreRows(datastoreId: string, query: WithFilterObject<ListDatastoreRowsParams> = {}): Promise<RowListOutputBody>
```

Lists one datastore's rows with the cursor for the next page, in id order or in the order of `sort` (`'column'`, `'column:asc'` or `'column:desc'`, at most 5 keys; id breaks ties, NULL sorts first ascending and last descending).

#### `countDatastoreRows`

```ts
countDatastoreRows(datastoreId: string, query: WithFilterObject<CountDatastoreRowsParams> = {}): Promise<RowCountOutputBody>
```

Counts the rows that match the same flat filter triples `listDatastoreRows` takes; with no filter it counts the whole table.

#### `getDatastoreRow`

```ts
getDatastoreRow(datastoreId: string, rowId: number): Promise<GetDatastoreRow200>
```

Returns one row by id.

### Datastore management

#### `listDatastores`

```ts
listDatastores(): Promise<DatastoreListOutputBody>
```

Lists every datastore in the workspace.

#### `createDatastore`

```ts
createDatastore(input: { name: string; columns?: DatastoreColumn[] }): Promise<DatastoreResource>
```

Creates a datastore; columns may arrive with it or be added afterwards through `addDatastoreColumn`.

#### `renameDatastore`

```ts
renameDatastore(datastoreId: string, name: string): Promise<DatastoreResource>
```

Renames a datastore; columns change through the column methods.

#### `deleteDatastore`

```ts
deleteDatastore(datastoreId: string): Promise<void>
```

Deletes a datastore and every row it holds.

#### `clearDatastore`

```ts
clearDatastore(datastoreId: string): Promise<ClearedDatastoreOutputBody>
```

Deletes every row and keeps the schema.

#### `addDatastoreColumn`

```ts
addDatastoreColumn(datastoreId: string, column: DatastoreColumn): Promise<DatastoreColumnResource>
```

Appends one user column to a datastore.

#### `renameDatastoreColumn`

```ts
renameDatastoreColumn(datastoreId: string, columnName: string, newName: string): Promise<DatastoreColumnResource>
```

Renames one user column.

#### `setDatastoreColumnUnique`

```ts
setDatastoreColumnUnique(datastoreId: string, columnName: string, unique: boolean): Promise<DatastoreColumnResource>
```

Makes one user column refuse repeated values, or allow them again.

#### `deleteDatastoreColumn`

```ts
deleteDatastoreColumn(datastoreId: string, columnName: string): Promise<void>
```

Removes one user column.

#### `updateDatastoreRows`

```ts
updateDatastoreRows(datastoreId: string, filter: Filter, values: UpdateRowsInputBody['values']): Promise<UpdateRowsOutputBody>
```

Sets columns on every row matching the filter and reads the touched rows back with the match count.

#### `deleteDatastoreRows`

```ts
deleteDatastoreRows(datastoreId: string, filter: Filter): Promise<DeleteRowsOutputBody>
```

Removes every row matching the filter and reads the removed rows back with the count.

#### `upsertDatastoreRow`

```ts
upsertDatastoreRow(datastoreId: string, filter: Filter, values: UpsertRowInputBody['values'], options?: AbortSignal | IdempotentWriteOptions): Promise<UpsertRowOutputBody>
```

Updates every row matching the filter, or inserts one row from the values when nothing matches.

#### `incrementDatastoreRows`

```ts
incrementDatastoreRows(datastoreId: string, filter: Filter, column: string, amount = 1): Promise<IncrementRowsOutputBody>
```

Adds to a number column on every row matching the filter, in one statement, and resolves the rows as that statement left them.

#### `exportDatastoreRows`

```ts
exportDatastoreRows(datastoreId: string, options: { includeSystemColumns?: boolean } = {}): Promise<string>
```

Streams the datastore's rows as RFC 4180 CSV in id order — one header row plus one record per row — and resolves the file as text.

#### `importDatastoreRows`

```ts
importDatastoreRows(datastoreId: string, file: string | readonly Record<string, unknown>[], options: DatastoreImportOptions & { async: true }): Promise<DatastoreImportJobResource>
importDatastoreRows(datastoreId: string, file: string | readonly Record<string, unknown>[], options?: AbortSignal | (DatastoreImportOptions & { async?: false })): Promise<CSVImportReport>
```

Imports rows from a CSV file with a header row naming user columns, a JSON array of row objects, or NDJSON with one row object per line.

#### `getDatastoreImport`

```ts
getDatastoreImport(datastoreId: string, jobId: string): Promise<DatastoreImportJobResource>
```

Reads an asynchronous import's job: `state` is `queued` or `running` while it is pending, `succeeded` once every row is written, and `failed` when none was — with the same per-row report in `failed` a synchronous import would have answered with.

#### `uploadDatastoreFile`

```ts
uploadDatastoreFile(datastoreId: string, rowId: number, column: string, file: Blob | ArrayBuffer | ArrayBufferView, options: { name?: string; contentType?: string; signal?: AbortSignal } = {}): Promise<GetDatastoreRow200>
```

Uploads a file into one row's `file` cell, replacing (and deleting) any file it held, and resolves the row with the cell's new metadata.

#### `downloadDatastoreFile`

```ts
downloadDatastoreFile(datastoreId: string, rowId: number, column: string): Promise<Blob>
```

Downloads the file a row's `file` cell holds, as a Blob.

#### `clearDatastoreFile`

```ts
clearDatastoreFile(datastoreId: string, rowId: number, column: string): Promise<GetDatastoreRow200>
```

Empties a row's `file` cell and deletes its file, resolving the row.

#### `insertDatastoreRow`

```ts
insertDatastoreRow(datastoreId: string, values: InsertRowInputBody['values'], options?: AbortSignal | IdempotentWriteOptions): Promise<InsertDatastoreRow201>
```

Writes one row and reads it back.

### Embedding

#### `createEmbedSession`

```ts
createEmbedSession(request: EmbedSessionRequest): Promise<EmbedSessionResource>
```

Mints a short-lived session for one host origin, scoped to one workflow, one datastore, or one workspace folder (`workspace`).

### KilasFlowError

```ts
new KilasFlowError(status: number, message: string, problem?: ProblemDetail, retryAfterSeconds?: number)
```

Every non-success response becomes one of these.

### Types

#### `EmbedScope`

```ts
type EmbedScope =
  | 'workflow:read'
  | 'workflow:write'
  | 'workflow:run'
  | 'workflow:publish'
  | 'workflow:activate'
  | 'datastore:read'
  | 'datastore:write'
```

Scopes an embed session may carry.

#### `EmbedSessionRequest`

```ts
interface EmbedSessionRequest {
  workflowId?: string;
  datastoreId?: string;
  workspace?: { key: string; value: string };
  scopes: EmbedScope[];
  origin: string;
  ttlSeconds?: number;
  branding?: {
    name?: string;
    logoUrl?: string;
    accent?: string;
    hideRun?: boolean;
    hideSave?: boolean;
    theme?: 'light' | 'dark' | 'system';
    fontFamily?: 'default' | 'system' | 'serif';
    radius?: number;
  };
  actor?: {
    id: string;
    displayName?: string;
  };
  allow?: EmbedAllowSet;
  testRuns?: boolean;
}
```

#### `EmbedAllowList`

```ts
type EmbedAllowList = string[] | 'tenant'
```

One kind of an embed session's `allow` set: ids, or the whole tenant.

#### `EmbedAllowSet`

```ts
interface EmbedAllowSet {
  credentials?: EmbedAllowList;
  datastores?: EmbedAllowList;
  workflows?: EmbedAllowList;
  nodeTypes?: string[];
}
```

The host-declared half of an embed session's confinement.

#### `ExecutionListQuery`

```ts
interface ExecutionListQuery {
  workflowId?: string;
  status?: string[];
  trigger?: string;
  startedAfter?: string;
  startedBefore?: string;
  environment?: 'production' | 'staging';
  limit?: number;
  cursor?: string;
  customData?: Record<string, string | true>;
}
```

#### `RetryExecutionOptions`

```ts
interface RetryExecutionOptions {
  useCurrentRevision?: boolean;
  signal?: AbortSignal;
}
```

Options for retrying an execution.

#### `WorkflowVersionListQuery`

```ts
interface WorkflowVersionListQuery {
  limit?: number;
  cursor?: string;
}
```

#### `WorkflowListQuery`

```ts
interface WorkflowListQuery {
  limit?: number;
  cursor?: string;
  tag?: string;
  metadata?: Record<string, string | true>;
}
```

What `listWorkflows` keeps. `metadata` filters by the host's own labels: a string value keeps workflows whose key holds exactly that value, `true` keeps any workflow that has the key at all, and several keys must all match.

#### `DatastoreColumnType`

```ts
type DatastoreColumnType =
  | 'string'
  | 'number'
  | 'boolean'
  | 'date'
  | 'integer'
  | 'decimal'
  | 'dateOnly'
  | 'options'
  | 'json'
  | 'reference'
  | 'file'
```

A datastore column's declared type: n8n's four wire values, then the seven typed columns KilasFlow adds.

#### `DatastoreColumn`

```ts
interface DatastoreColumn {
  name: string;
  type: DatastoreColumnType;
  unique?: boolean;
  required?: boolean;
  default?: unknown;
  options?: string[];
  references?: string;
  accept?: string[];
}
```

One column of a datastore create or add-column call.

#### `DatastoreRow`

```ts
type DatastoreRow = Record<string, unknown>
```

One datastore row as the API returns it: the system `id`, `createdAt` and `updatedAt` beside one entry per user column.

#### `DatastoreFilterOperator`

```ts
type DatastoreFilterOperator =
  | 'eq'
  | 'neq'
  | 'like'
  | 'ilike'
  | 'gt'
  | 'gte'
  | 'lt'
  | 'lte'
  | 'isEmpty'
  | 'isNotEmpty'
```

Closed operator set for row filters, matching the server's ten supported conditions.

#### `DatastoreFilterCondition`

```ts
type DatastoreFilterCondition =
  | { columnName: string; condition: 'isEmpty'
  | 'isNotEmpty' }
  | { columnName: string; condition: Exclude<DatastoreFilterOperator, 'isEmpty'
  | 'isNotEmpty'>; value: unknown }
```

One filter predicate. `isEmpty` and `isNotEmpty` take no value — they test for the absence of one — so the union withholds the slot rather than leaving a caller to guess what to put in it.

#### `DatastoreImportFormat`

```ts
type DatastoreImportFormat = 'csv' | 'json' | 'ndjson'
```

The formats importDatastoreRows sends, by the media type the server reads.

#### `DatastoreImportOptions`

```ts
interface DatastoreImportOptions {
  upsertOn?: string;
  format?: DatastoreImportFormat;
  timezone?: string;
  async?: boolean;
  signal?: AbortSignal;
}
```

Options for `importDatastoreRows`.

#### `CursorPage`

```ts
interface CursorPage<T> {
  items: T[] | null;
  nextCursor?: string;
}
```

One page of a cursor-paged listing: items plus the cursor for the next.

#### `MAX_IDEMPOTENCY_KEY_LENGTH`

```ts
const MAX_IDEMPOTENCY_KEY_LENGTH = 255
```

The longest key the `Idempotency-Key` header accepts: 255 characters, the column width the server stores it in.

#### `IdempotentWriteOptions`

```ts
interface IdempotentWriteOptions {
  idempotencyKey?: string;
  signal?: AbortSignal;
}
```

Options for the writes that can be made idempotent: a manual run and the two datastore row writes.

#### `RunWorkflowOptions`

```ts
interface RunWorkflowOptions extends IdempotentWriteOptions {
  workflowVersionId?: string;
  destinationNodeId?: string;
  destinationMode?: 'inclusive' | 'exclusive';
  test?: boolean;
}
```

Options for a manual run: the idempotency key every retryable write takes, and the revision to run.

#### `RunWorkflowDraftOptions`

```ts
interface RunWorkflowDraftOptions {
  input?: unknown;
  triggerNodeId?: string;
  destinationNodeId?: string;
  destinationMode?: 'inclusive' | 'exclusive';
  test?: boolean;
  signal?: AbortSignal;
}
```

What a run of an unsaved draft may name beside the document itself.

#### `ToolCall`

```ts
interface ToolCall {
  input?: Record<string, unknown>;
  context?: Record<string, unknown>;
  customData?: Record<string, string>;
}
```

One call of a tool a workflow publishes.

#### `PublishEvent`

```ts
interface PublishEvent {
  eventId?: string;
  type: string;
  payload?: unknown;
  occurredAt?: string;
  customData?: Record<string, string>;
}
```

One host event to publish: the recommended host → workflow path.

#### `TenantClientPoolOptions`

```ts
interface TenantClientPoolOptions {
  baseUrl: string;
  headers?: Record<string, string>;
  fetch?: typeof globalThis.fetch;
  timeoutMs?: number;
}
```

Shared configuration for every tenant client a host builds.

#### `ProblemDetail`

```ts
interface ProblemDetail {
  title: string;
  status: number;
  detail?: string;
  instance?: string;
  errors?: Array<{ message: string; location?: string; value?: unknown }>;
}
```

RFC 9457 problem document, as the API returns it.

#### `TransportOptions`

```ts
interface TransportOptions {
  baseUrl: string;
  apiKey?: string;
  headers?: Record<string, string>;
  fetch?: typeof globalThis.fetch;
  timeoutMs?: number;
}
```

## Browser

Import from `@kilaslab/flow-sdk/browser`. It opens the editor in your page, controls it and follows a run. It needs no API key.

### Functions

#### `mountWorkflowEditor`

```ts
function mountWorkflowEditor(options: MountOptions): MountedEditor
```

Mounts the embedded editor in an iframe and performs the session handshake.

#### `mountExecutions`

```ts
function mountExecutions(options: MountExecutionsOptions): MountedExecutions
```

Mounts the session workflow's run history in an iframe.

#### `mountDatastore`

```ts
function mountDatastore(options: MountDatastoreOptions): MountedDatastore
```

Mounts one data table as a grid in an iframe.

#### `subscribeExecutionEvents`

```ts
function subscribeExecutionEvents(options: ExecutionEventOptions): () => void
```

Subscribes to an execution's live events.

### Types

#### `EmbedSessionHandle`

```ts
interface EmbedSessionHandle {
  token: string;
  embedUrl: string;
  expiresAt: string;
  scopes: string[];
  origin: string;
  branding?: Record<string, unknown>;
  datastoreId?: string;
  workspace?: { key: string; value: string };
  testRuns?: boolean;
}
```

What `createEmbedSession` returned, as the browser receives it.

#### `EMBED_PROTOCOL_VERSION`

```ts
const EMBED_PROTOCOL_VERSION = 2
```

The postMessage protocol this SDK speaks with the embedded editor.

#### `MountOptions`

```ts
interface MountOptions {
  container: HTMLElement;
  baseUrl: string;
  session: EmbedSessionHandle;
  workflowId?: string;
  executionId?: string;
  locale?: string;
  title?: string;
  className?: string;
  allowPopups?: boolean;
  onEvent?: (event: EditorEvent) => void;
  onError?: (error: Error) => void;
  handshakeTimeoutMs?: number;
  commandTimeoutMs?: number;
}
```

#### `EditorEvent`

```ts
type EditorEvent =
  | { type: 'ready'; workflowId: string; protocol: number }
  | { type: 'workflow-saved'; workflowId: string; revision: number }
  | { type: 'workflow-published'; workflowId: string; versionId: string; revision: number }
  | { type: 'execution-started'; workflowId: string; executionId: string }
  | { type: 'execution-finished'; workflowId: string; executionId: string; status: string }
  | { type: 'dirty-changed'; workflowId: string; dirty: boolean }
  | { type: 'session-expiring'; workflowId: string; expiresAt: string }
  | { type: 'unauthorized'; workflowId: string }
  | { type: 'execution-selected'; workflowId: string; executionId: string }
  | { type: 'error'; workflowId: string; code: string; message?: string }
```

Messages the embedded editor sends to its host.

#### `CommandFailure`

```ts
type CommandFailure = { ok: false; code: string; message?: string; dirty?: boolean }
```

A command the host sent was refused; `code` names the refusal.

#### `SaveResult`

```ts
type SaveResult = { ok: true; saved: boolean; dirty: boolean; revision?: number } | CommandFailure
```

#### `RunResult`

```ts
type RunResult = { ok: true; executionId: string | null; status?: string } | CommandFailure
```

#### `FocusResult`

```ts
type FocusResult = { ok: true } | CommandFailure
```

#### `MountedEditor`

```ts
interface MountedEditor {
  iframe: HTMLIFrameElement;
  setSession(session: EmbedSessionHandle): void;
  save(): Promise<SaveResult>;
  run(): Promise<RunResult>;
  focusNode(nodeId: string): Promise<FocusResult>;
  unmount(): void;
}
```

#### `ExecutionListFilters`

```ts
interface ExecutionListFilters {
  status?: string;
  trigger?: string;
}
```

The filters an embedded run list opens with.

#### `MountExecutionsOptions`

```ts
interface MountExecutionsOptions {
  container: HTMLElement;
  baseUrl: string;
  session: EmbedSessionHandle;
  workflowId?: string;
  locale?: string;
  title?: string;
  className?: string;
  allowPopups?: boolean;
  filters?: ExecutionListFilters;
  onEvent?: (event: EditorEvent) => void;
  onError?: (error: Error) => void;
  handshakeTimeoutMs?: number;
}
```

What `mountExecutions` takes: the editor's mount options without the commands, plus the list's opening filters.

#### `MountedExecutions`

```ts
interface MountedExecutions {
  iframe: HTMLIFrameElement;
  setSession(session: EmbedSessionHandle): void;
  unmount(): void;
}
```

The mounted run list: no commands, because the list and its traces change nothing.

#### `DatastoreRowsChange`

```ts
type DatastoreRowsChange = 'inserted' | 'updated' | 'deleted' | 'imported'
```

How a row change in the embedded grid came about.

#### `DatastoreEvent`

```ts
type DatastoreEvent =
  | { type: 'ready'; datastoreId: string; protocol: number }
  | { type: 'rows-changed'; datastoreId: string; change: DatastoreRowsChange; count: number }
  | { type: 'session-expiring'; datastoreId: string; expiresAt: string }
  | { type: 'unauthorized'; datastoreId: string }
  | { type: 'error'; datastoreId: string; code: string; message?: string }
```

Messages the embedded data table grid sends to its host.

#### `RefreshResult`

```ts
type RefreshResult = { ok: true } | CommandFailure
```

What `refresh()` answers.

#### `MountDatastoreOptions`

```ts
interface MountDatastoreOptions {
  container: HTMLElement;
  baseUrl: string;
  session: EmbedSessionHandle;
  datastoreId?: string;
  locale?: string;
  title?: string;
  className?: string;
  allowPopups?: boolean;
  onEvent?: (event: DatastoreEvent) => void;
  onError?: (error: Error) => void;
  handshakeTimeoutMs?: number;
  commandTimeoutMs?: number;
}
```

What `mountDatastore` takes.

#### `MountedDatastore`

```ts
interface MountedDatastore {
  iframe: HTMLIFrameElement;
  setSession(session: EmbedSessionHandle): void;
  refresh(): Promise<RefreshResult>;
  unmount(): void;
}
```

The mounted data table grid.

#### `ExecutionEvent`

```ts
interface ExecutionEvent {
  id: number;
  type: string;
  executionId: string;
  workflowId?: string;
  nodeId?: string;
  status?: string;
  sequence?: number;
  runIndex?: number;
  at: string;
  data?: unknown;
  dataOmitted?: boolean;
}
```

One standardized execution event, as the live feed sends it.

#### `ExecutionEventOptions`

```ts
interface ExecutionEventOptions {
  baseUrl: string;
  executionId: string;
  onEvent: (event: ExecutionEvent) => void;
  onError?: (error: Event) => void;
  onClose?: () => void;
  ticket?: string | (() => Promise<string>);
}
```
