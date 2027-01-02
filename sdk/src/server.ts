/**
 * Server-side KilasFlow client.
 *
 * This module is for a host's backend. It carries the host's API credentials,
 * so it must never be bundled into a browser — which is why embed-session
 * creation lives here and iframe mounting lives in `./browser`, with no import
 * path from the browser entry point back to this one.
 */

import { Transport, type TransportOptions } from './http.js';
import type {
	ActivationResource,
	APIKeyResource,
	ClearedDatastoreOutputBody,
	ConvertedFragmentResource,
	ConvertFragmentInputBody,
	CountDatastoreRowsParams,
	CreatedAPIKeyResource,
	CreateDatastoreInputBody,
	CreatedEndpointKeyResource,
	CreateTenantAPIKeyInputBody,
	CreateTenantInputBody,
	CreateTenantUserInputBody,
	CredentialBody,
	CredentialResource,
	CredentialTypeResource,
	CSVImportReport,
	DatastoreColumnInput,
	DatastoreColumnResource,
	DatastoreImportJobResource,
	DatastoreEndpointWorkflowOutputBody,
	DatastoreListOutputBody,
	DatastoreResource,
	Definition,
	DeleteRowsOutputBody,
	EmbedSessionResource,
	EndpointHostBody,
	EndpointHostResource,
	EndpointKeyBody,
	EndpointKeyResource,
	EndpointListResource,
	EndpointRequestListResource,
	EndpointStatsListResource,
	EvalExpressionResource,
	EventSubscriptionsResource,
	ExecutionDocumentResource,
	ExecutionListResource,
	ExecutionRequestResource,
	ExecutionResource,
	ExecutionSummary,
	ExportedWorkflowResource,
	ExpressionGrammar,
	Filter,
	FilterCondition,
	GetDatastoreEndpointWorkflowParams,
	GetDatastoreRow200,
	GetEndpointsOpenapiParams,
	GetEndpointStatsParams,
	GetNodeIconTheme,
	GetTenantUsageParams,
	GetUsageParams,
	HealthOutputBody,
	ImportedWorkflowResource,
	ImportAllResource,
	ImportWorkflowInputBody,
	ImportWorkflowsInputBody,
	IncrementRowsInputBody,
	IncrementRowsOutputBody,
	InsertDatastoreRow201,
	InsertRowInputBody,
	ListAPIKeysOutputBody,
	ListDatastoreRowsParams,
	ListEndpointRequestsParams,
	ListEndpointsParams,
	ListNotificationDeliveriesParams,
	ListEndpointHostsOutputBody,
	ListTenantsOutputBody,
	ListTenantUsersOutputBody,
	LoadOptionsInputBody,
	LoadOptionsResource,
	LoadSchemaResource,
	LoginInputBody,
	MoveVersionInputBody,
	NotificationDeliveryResource,
	OverviewResource,
	PreviewScheduleParams,
	PrincipalResource,
	PublishEventResult,
	ToolCallResource,
	ToolListResource,
	ToolResource,
	ReadyOutputBody,
	UpdatesOutputBody,
	RowCountOutputBody,
	RowListOutputBody,
	ScheduleBody,
	SchedulePreviewResource,
	ScheduleResource,
	ScheduleTimezonesResource,
	SetUserPasswordInputBody,
	StageWorkflowInputBody,
	StagingResource,
	StreamTicketResource,
	TenantDeletionResource,
	TenantResource,
	TestCredentialResource,
	TestPayloadBody,
	UpdateRowsInputBody,
	UpdateRowsOutputBody,
	UpdateTenantInputBody,
	UpsertRowInputBody,
	UpsertRowOutputBody,
	UsageResource,
	UserResource,
	ValidateWorkflowResource,
	VariableBody,
	VariableResource,
	WebhookRouteResource,
	WorkflowContract,
	WorkflowCreateInput,
	WorkflowDiagnosticsResource,
	WorkflowDocumentInput,
	WorkflowPublishEventResource,
	WorkflowResource,
	WorkflowSummary,
	WorkflowTriggerResource,
	WebhookListenResource,
	WorkflowVersionListResource,
	WorkflowVersionResource,
} from './generated/models.js';

export type { TransportOptions } from './http.js';
export { KilasFlowError } from './http.js';

/**
 * Scopes an embed session may carry. Implication stays inside one family:
 * `workflow:write`, `workflow:run`, `workflow:publish` and `workflow:activate`
 * imply `workflow:read`, and `datastore:write` implies `datastore:read` — never
 * across, and never upward.
 *
 * Publishing and activation are each opted into on their own:
 * `workflow:publish` pins a revision as the version production traffic runs,
 * and `workflow:activate` turns the workflow on and off. `workflow:write` grants
 * neither, and neither grants the other. An API key can hold
 * `workflow:activate`, but not `workflow:publish`.
 */
export type EmbedScope =
	| 'workflow:read'
	| 'workflow:write'
	| 'workflow:run'
	| 'workflow:publish'
	| 'workflow:activate'
	| 'datastore:read'
	| 'datastore:write';

export interface EmbedSessionRequest {
	/**
	 * Workflow this session may open. Exactly one of this, `datastoreId`
	 * and `workspace`: a session names one subject, never two, never none.
	 */
	workflowId?: string;
	/**
	 * Datastore this session may touch. Exactly one of this, `workflowId`
	 * and `workspace`. A datastore session carries scopes from the
	 * `datastore:*` family only.
	 */
	datastoreId?: string;
	/**
	 * Host metadata folder this session may list, read, create and
	 * duplicate workflows in: workflows whose metadata holds exactly
	 * `value` under `key`. Exactly one of this, `workflowId` and
	 * `datastoreId`. Same limits as a metadata key and value; the value must
	 * not be empty.
	 *
	 * A workspace session carries `workflow:read` (list and read) and
	 * `workflow:write` (create and duplicate) only. Its list is narrowed to
	 * the folder, a workflow outside it answers 404, and what it creates or
	 * copies is filed in the folder server-side. It sees no metadata and
	 * cannot save, run, publish or activate: open a workflow with a workflow
	 * session minted for it. It opens no frame (`embedUrl` is empty); the
	 * page calls the API with the token in `X-KilasFlow-Embed`.
	 */
	workspace?: { key: string; value: string };
	scopes: EmbedScope[];
	/** Exact origin of the page that will frame the editor. No wildcards. */
	origin: string;
	ttlSeconds?: number;
	branding?: {
		name?: string;
		logoUrl?: string;
		accent?: string;
		hideRun?: boolean;
		hideSave?: boolean;
		/** `light`, `dark`, or `system` to follow the viewer's colour-scheme preference. Default: dark. */
		theme?: 'light' | 'dark' | 'system';
		/** `default` (the product font), `system` (the viewer's UI font) or `serif`. Never loaded from elsewhere. */
		fontFamily?: 'default' | 'system' | 'serif';
		/** Corner radius of cards, nodes, menus and dialogs in pixels, 0 to 16. Default: 10. */
		radius?: number;
	};
	/**
	 * The host user this session acts for. It is signed into the token and
	 * recorded as an `embed` actor on the revisions, publish events and manual
	 * runs the session causes, so version history can say who acted.
	 *
	 * `id` is your own stable identifier for the user: 1 to 128 letters,
	 * digits and `. _ - : @ | + / =`. Use an opaque id rather than an email:
	 * the API returns it to anyone who can read the workflow's history or
	 * executions, and the token payload is readable by whoever holds it.
	 * `displayName` is what KilasFlow shows: at
	 * most 64 letters, digits, spaces and simple punctuation, without leading
	 * or trailing spaces. Anything else is refused with a 422.
	 *
	 * It is host-asserted: KilasFlow signs it but never verifies it, so mint a
	 * fresh session for each user rather than sharing one token. Omit it for
	 * an unnamed session, which still records that an embedded editor acted.
	 *
	 * The editor's chat needs it to answer a question a Respond to Chat node
	 * asks: only a session with the `id` that started the run may. Keep the
	 * `id` the same in every token minted for one user.
	 */
	actor?: {
		id: string;
		displayName?: string;
	};
	/**
	 * What a workflow session's document may reference beyond what the
	 * workflow's published revision already uses: credentials, data tables
	 * and workflows a sub-workflow or tool node calls. Without it, a session
	 * may use only what that revision uses, and a blank workflow nothing.
	 *
	 * Each kind is a list of ids or `'tenant'`. Every id is checked against
	 * the minting tenant, and an unknown or another tenant's id rejects the
	 * mint with a 404. `'tenant'` opens the whole kind of this tenant and
	 * needs a tenant-wide key. At most 50 ids per kind. The embedded
	 * credential picker lists exactly the credentials this grants. Workflow
	 * and workspace sessions only: a workspace session's creates are held to
	 * it, so confine it as you confine the editor sessions you mint.
	 */
	allow?: EmbedAllowSet;
	/**
	 * Make every run this session queues, retries included, a test run. Node
	 * pack requests of such a run carry `X-KilasFlow-Execution-Test: true`, so
	 * your API can leave real customers alone, and the editor shows test mode
	 * on with no way to turn it off. The server holds the session to it.
	 * Workflow sessions only; runs that triggers start are not affected.
	 */
	testRuns?: boolean;
}

/** One kind of an embed session's `allow` set: ids, or the whole tenant. */
export type EmbedAllowList = string[] | 'tenant';

/** The host-declared half of an embed session's confinement. */
export interface EmbedAllowSet {
	credentials?: EmbedAllowList;
	datastores?: EmbedAllowList;
	workflows?: EmbedAllowList;
	/**
	 * The only node types the document may contain: exact types
	 * (`'kilasflow.httpRequest'`) or a prefix ending in `*` (`'kilasflow.*'`),
	 * at most 100. The node picker lists only these, and a save, publish or run
	 * of a document with any other type answers 403. The types the published
	 * revision already uses are added, so the owner's document always saves
	 * back; a sticky note is always allowed. Omit it for the whole catalogue.
	 * Give a workspace session the same list as the workflow sessions of that
	 * customer, or a create can hold a node the editor then refuses to save.
	 */
	nodeTypes?: string[];
}

export interface ExecutionListQuery {
	workflowId?: string;
	status?: string[];
	trigger?: string;
	/** Only executions that started at or after this RFC 3339 time. */
	startedAfter?: string;
	/** Only executions that started before this RFC 3339 time. */
	startedBefore?: string;
	/** Only runs of this side of the workflows. Both when left out. */
	environment?: 'production' | 'staging';
	limit?: number;
	cursor?: string;
	/**
	 * Keep only executions whose custom data, sent when the run was
	 * started or saved by an Execution Data node, matches: a string value keeps runs whose key holds exactly that
	 * value, `true` keeps any run that saved the key at all, and every key
	 * must match. At most 10 keys; keys and values compare exactly.
	 */
	customData?: Record<string, string | true>;
}

/** Options for retrying an execution. */
export interface RetryExecutionOptions {
	/**
	 * Runs the workflow's newest revision instead of the one the execution
	 * ran: the retry to make after fixing the workflow. The original's
	 * trigger node must still exist there.
	 */
	useCurrentRevision?: boolean;
	signal?: AbortSignal;
}

export interface WorkflowVersionListQuery {
	limit?: number;
	cursor?: string;
}

/**
 * What `listWorkflows` keeps. `metadata` filters by the host's own labels:
 * a string value keeps workflows whose key holds exactly that value, `true`
 * keeps any workflow that has the key at all, and several keys must all
 * match. Keys and values compare exactly, case included.
 */
export interface WorkflowListQuery {
	/** Maximum workflows to return (server default 100, at most 500). */
	limit?: number;
	/** The previous page's `X-Next-Cursor`. */
	cursor?: string;
	/** Keep only workflows whose latest revision carries this tag; case is ignored. */
	tag?: string;
	metadata?: Record<string, string | true>;
}

/**
 * The repeated `metadata` query parameter for a filter: `key=value`, or a bare
 * `key` for any value. A key holding `=` would be read as a shorter key with
 * a longer value, matching something else without an error, so it is refused
 * here; no stored key can hold one.
 */
function metadataFilter(metadata: Record<string, string | true> | undefined): string[] | undefined {
	if (metadata === undefined) return undefined;
	return Object.entries(metadata).map(([key, value]) => {
		if (key.includes('=')) {
			throw new Error(`listWorkflows metadata key ${JSON.stringify(key)} cannot hold "=": no metadata key can`);
		}
		return value === true ? key : `${key}=${value}`;
	});
}

/**
 * The repeated `customData` query parameter for `listExecutions`, in the
 * shape {@link metadataFilter} writes. A key holding `=` is refused for the
 * same reason: no saved key can hold one.
 */
function customDataFilter(customData: Record<string, string | true> | undefined): string[] | undefined {
	if (customData === undefined) return undefined;
	return Object.entries(customData).map(([key, value]) => {
		if (key.includes('=')) {
			throw new Error(`listExecutions customData key ${JSON.stringify(key)} cannot hold "=": no custom data key can`);
		}
		return value === true ? key : `${key}=${value}`;
	});
}

/**
 * A datastore column's declared type: n8n's four wire values, then the seven
 * typed columns KilasFlow adds. The server normalises on read so a host never
 * branches on the driver:
 *
 * - `number` and `integer` arrive as JSON numbers (an integer is whole and
 *   within ±2^53−1); `reference` as the referenced row's id, a JSON number.
 * - `decimal` arrives as its canonical text (`"12.5"`), so no digit is lost
 *   to a float; send it as text or a number.
 * - `date` is an instant (`datetime` is accepted as an alias); `dateOnly` is
 *   a calendar day, `YYYY-MM-DD`, that no time zone moves.
 * - `options` holds one of the column's {@link DatastoreColumn.options}.
 * - `json` holds any JSON document and arrives as that document.
 * - `file` holds one uploaded file per row and arrives as its metadata,
 *   `{ id, name, size, mimeType, sha256 }`, never its bytes. A row write
 *   cannot set it: the file is uploaded to, downloaded from and cleared on
 *   `/datastores/{id}/rows/{rowId}/files/{column}`. The server needs binary
 *   storage for it.
 */
export type DatastoreColumnType =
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
	| 'file';

/**
 * One column of a datastore create or add-column call. Its type and
 * constraints are set here and read back on {@link DatastoreResource}.
 */
export interface DatastoreColumn {
	name: string;
	type: DatastoreColumnType;
	/** Refuse a second row with the same non-empty value. Not for boolean, json or file columns. */
	unique?: boolean;
	/**
	 * Every row must hold a value: an insert needs one (or the default) and no
	 * write may set it to null. Adding a required column to a table that
	 * already has rows needs a `default`. Not for file columns.
	 */
	required?: boolean;
	/** The value an inserted row takes when it gives none. Not for reference or file columns. */
	default?: unknown;
	/** The allowed values of an `options` column, 1 to 100. */
	options?: string[];
	/**
	 * The id of the data table, in the same workspace, that a `reference`
	 * column points into. Deleting a referenced row empties an optional
	 * reference and is refused (409) while a required one points at it; a
	 * referenced table cannot be deleted until the column is.
	 */
	references?: string;
	/**
	 * The media types a `file` column accepts, each `type/subtype` or
	 * `type/*`; a wildcard never admits HTML, SVG, XML or script. Empty or
	 * absent accepts any type. Only for file columns.
	 */
	accept?: string[];
}

/**
 * One datastore row as the API returns it: the system `id`, `createdAt` and
 * `updatedAt` beside one entry per user column. Values are JSON scalars —
 * dates travel as strings — keyed by column name.
 *
 * The shape is honestly dynamic: a datastore's columns are known at runtime,
 * not at compile time. Hosts that want static rows declare their own schema
 * extending this record and pass it as the `TRow` parameter on the row
 * methods; hosts that do not take the permissive default.
 */
export type DatastoreRow = Record<string, unknown>;

/**
 * Closed operator set for row filters, matching the server's ten supported
 * conditions. An unrecognised operator is a server-side 422 by design — the
 * operator slot is a predicate-bypass hole if it is ever a passthrough — so
 * the set is closed here too and a misspelling fails to compile.
 */
export type DatastoreFilterOperator =
	| 'eq'
	| 'neq'
	| 'like'
	| 'ilike'
	| 'gt'
	| 'gte'
	| 'lt'
	| 'lte'
	| 'isEmpty'
	| 'isNotEmpty';

/**
 * One filter predicate. `isEmpty` and `isNotEmpty` take no value — they test
 * for the absence of one — so the union withholds the slot rather than
 * leaving a caller to guess what to put in it.
 */
export type DatastoreFilterCondition =
	| { columnName: string; condition: 'isEmpty' | 'isNotEmpty' }
	| { columnName: string; condition: Exclude<DatastoreFilterOperator, 'isEmpty' | 'isNotEmpty'>; value: unknown };

/**
 * Builds the wire filter `{type, filters: [{columnName, condition, value}]}`
 * verbatim — the server is the authority on the shape, so the builder
 * produces it rather than inventing a friendlier dialect. The same object
 * the row-listing query triples express; the writes take it as JSON.
 */
export function datastoreFilter(
	type: 'and' | 'or',
	conditions: DatastoreFilterCondition[],
	groups: Filter[] = []
): Filter {
	return {
		type,
		filters: conditions.map((predicate): FilterCondition => ({ ...predicate })) as FilterCondition[],
		...(groups.length > 0 ? { groups } : {})
	};
}

/**
 * The `filter` query parameter of {@link KilasFlowClient.listDatastoreRows}
 * and {@link KilasFlowClient.countDatastoreRows} also takes the filter
 * object itself (groups included); the client sends it as JSON. Use it
 * instead of the flat triples, not beside them.
 */
type WithFilterObject<P extends { filter?: string }> = Omit<P, 'filter'> & { filter?: Filter | string };

/** The path of one row's file cell. */
function datastoreFilePath(datastoreId: string, rowId: number, column: string): string {
	return `/datastores/${encodeURIComponent(datastoreId)}/rows/${encodeURIComponent(String(rowId))}/files/${encodeURIComponent(column)}`;
}

/** The formats importDatastoreRows sends, by the media type the server reads. */
export type DatastoreImportFormat = 'csv' | 'json' | 'ndjson';

/** Options for {@link KilasFlowClient.importDatastoreRows}. */
export interface DatastoreImportOptions {
	/** A unique column every row carries: each row upserts on it. */
	upsertOn?: string;
	/** The file's format; a string defaults to csv, an array of rows to json. */
	format?: DatastoreImportFormat;
	/** The IANA time zone of a date without an offset. The server's default is UTC. */
	timezone?: string;
	/** Answer with an import job and write in the background. */
	async?: boolean;
	signal?: AbortSignal;
}

const importMediaTypes: Record<DatastoreImportFormat, string> = {
	csv: 'text/csv',
	json: 'application/json',
	ndjson: 'application/x-ndjson'
};

function isAbortSignal(value: unknown): value is AbortSignal {
	return typeof AbortSignal !== 'undefined' && value instanceof AbortSignal;
}

function filterQueryValue(filter: Filter | string | undefined): string | undefined {
	if (filter === undefined) return undefined;
	return typeof filter === 'string' ? filter : JSON.stringify(filter);
}

/** One page of a cursor-paged listing: items plus the cursor for the next. */
export interface CursorPage<T> {
	items: T[] | null;
	nextCursor?: string;
}

/**
 * Pages a cursor listing to exhaustion, yielding items across every page.
 * One helper for every cursor surface — datastore rows and executions share
 * it — because a second copy is how two cursor formats drift apart. A page
 * without `nextCursor` ends the iteration.
 */
export async function* paginateCursor<T>(
	fetchPage: (cursor?: string) => Promise<CursorPage<T>>
): AsyncGenerator<T, void, void> {
	let cursor: string | undefined;
	for (;;) {
		const page = await fetchPage(cursor);
		for (const item of page.items ?? []) yield item;
		if (!page.nextCursor) return;
		cursor = page.nextCursor;
	}
}


/**
 * Whether a filter holds a condition at any level. The server's own test is
 * recursive (a filter of nothing but groups still names rows), so this one is
 * too: a groups-only filter is a real filter, and a filter of empty groups is
 * as empty as `{filters: []}`.
 */
function filterHasCondition(filter: Filter | null | undefined): boolean {
	if (!filter) return false;
	if (Array.isArray(filter.filters) && filter.filters.length > 0) return true;
	return Array.isArray(filter.groups) && filter.groups.some((group) => filterHasCondition(group));
}

/**
 * Refuses an empty row filter before it reaches the network. The server
 * answers an absent or empty filter with a 422 that removes nothing — an
 * empty filter never means "every row" — so the client rejects it first,
 * without sending, and without row values anywhere near the error. The
 * methods guarding this way are async so the refusal rejects rather than
 * throwing synchronously past a caller's `.catch()`.
 */
function requireRowFilter(filter: Filter, operation: string): void {
	if (!filterHasCondition(filter)) {
		throw new Error(
			`${operation} needs a filter with at least one condition; an empty filter matches nothing by refusal, never everything`
		);
	}
}

/**
 * The longest key the `Idempotency-Key` header accepts: 255 characters, the
 * column width the server stores it in.
 */
export const MAX_IDEMPOTENCY_KEY_LENGTH = 255;

/**
 * Options for the writes that can be made idempotent: a manual run and the
 * two datastore row writes.
 *
 * The methods also take a bare `AbortSignal` where these options go, which is
 * what they took before keys existed. The two are told apart by shape rather
 * than by position, so an existing caller keeps working unchanged.
 */
export interface IdempotentWriteOptions {
	/**
	 * Value for the `Idempotency-Key` header, so a retry after a timeout is
	 * answered with the first request's outcome instead of a second side
	 * effect.
	 *
	 * One key per logical operation — a fresh UUID persisted *before* the
	 * first attempt — never a constant: keys are per tenant, so a constant
	 * makes two unrelated writes collide, and a retry under the same key is
	 * only a retry while the operation is the same one. A response that
	 * carried `Idempotent-Replayed: true` is that first outcome; the SDK
	 * returns the body and leaves the marker on the wire.
	 */
	idempotencyKey?: string;
	/** Aborts a request that takes too long. */
	signal?: AbortSignal;
}

/**
 * Options for a manual run: the idempotency key every retryable write takes,
 * and the revision to run.
 *
 * A run pinned to a revision is the same request with one more body field, so
 * it is the same method rather than a second one — and the field is named
 * `workflowVersionId` the way the API names it, not "revision", so a caller
 * reading both does not have to translate.
 */
export interface RunWorkflowOptions extends IdempotentWriteOptions {
	/**
	 * Runs this revision instead of the active one. A revision that is not
	 * this workflow's reads as missing (404) rather than being ignored.
	 */
	workflowVersionId?: string;
	/**
	 * Runs only up to this node: the node and the nodes it needs. A node above
	 * it whose output from the workflow's last manual run still holds is fed
	 * from that run instead of executing again.
	 */
	destinationNodeId?: string;
	/** With `destinationNodeId`: `exclusive` runs only the nodes before it. Defaults to `inclusive`. */
	destinationMode?: 'inclusive' | 'exclusive';
	/**
	 * Marks the run as a test run. Every request a node pack makes for it
	 * carries `X-KilasFlow-Execution-Test: true`, `$execution.test` reads
	 * true, and its retries and sub-workflow runs stay test runs, so your API
	 * can answer a trial without real side effects. See the dry-run contract
	 * in `/guides/test-runs/`.
	 */
	test?: boolean;
}

/** What a run of an unsaved draft may name beside the document itself. */
export interface RunWorkflowDraftOptions {
	input?: unknown;
	/** The trigger to start from; omitted runs every trigger. */
	triggerNodeId?: string;
	/** Runs only up to this node, as in {@link RunWorkflowOptions}. */
	destinationNodeId?: string;
	destinationMode?: 'inclusive' | 'exclusive';
	/** Marks the run as a test run, as in {@link RunWorkflowOptions}. */
	test?: boolean;
	signal?: AbortSignal;
}

/** One call of a tool a workflow publishes. */
export interface ToolCall {
	/** What the model filled in, checked against the tool's `inputSchema`. */
	input?: Record<string, unknown>;
	/**
	 * What your backend knows about the call and the model did not choose, such
	 * as the customer it is talking to. The workflow reads it apart from the
	 * input.
	 */
	context?: Record<string, unknown>;
	/**
	 * Labels for the run this call starts, such as the customer it is about. The run
	 * history shows them and `listExecutions` filters by them; the workflow
	 * does not see them. At most 10, with keys of letters, digits and `_`.
	 */
	customData?: Record<string, string>;
}

/**
 * One host event to publish: the recommended host → workflow path. Every
 * active workflow whose event trigger lists the event's type runs, from its
 * active revision — one request instead of a webhook route per workflow or a
 * run call per workflow.
 */
export interface PublishEvent {
	/**
	 * The host's own identifier for this event. When no idempotency key was
	 * sent it is the key, and it deduplicates per workflow either way: the
	 * same eventId reaches each workflow once within the server's delivery
	 * window.
	 */
	eventId?: string;
	/** The event type, exactly as triggers subscribe to it. */
	type: string;
	/** The event's body, carried through to each workflow untouched. */
	payload?: unknown;
	/**
	 * When the event happened on the host's clock, as an ISO 8601 timestamp.
	 * Absent means the server stamps the publish time.
	 */
	occurredAt?: string;
	/**
	 * Labels for each run this event starts, such as the customer it is about. The run
	 * history shows them and `listExecutions` filters by them; the workflow
	 * does not see them. At most 10, with keys of letters, digits and `_`.
	 */
	customData?: Record<string, string>;
}

/** What the server accepts as a key: 1-255 printable ASCII, no spaces. */
const IDEMPOTENCY_KEY_PATTERN = /^[\x21-\x7e]{1,255}$/;

/**
 * Splits a write method's last argument into the signal and headers a request
 * carries, refusing a key the server would refuse.
 *
 * An unusable key throws rather than being dropped: sending no header would
 * look like idempotency to the caller while delivering none. The methods are
 * async so that throw becomes a rejection, matching `createEmbedSession`.
 */
// Duck-typed, not `instanceof`: a host may hand the SDK a signal from another
// realm (a worker, a test double) and the contract it needs is the signal's
// shape, not its constructor.
function isSignal(value: unknown): value is AbortSignal {
	return (
		typeof value === 'object' &&
		value !== null &&
		'aborted' in value &&
		typeof (value as AbortSignal).addEventListener === 'function'
	);
}

function idempotentWrite(
	options: AbortSignal | IdempotentWriteOptions | undefined,
	operation: string
): { signal: AbortSignal | undefined; headers: Record<string, string> | undefined } {
	if (options === undefined || isSignal(options)) return { signal: options, headers: undefined };

	const key = options.idempotencyKey;
	if (key === undefined) return { signal: options.signal, headers: undefined };
	if (!IDEMPOTENCY_KEY_PATTERN.test(key)) {
		throw new Error(
			`${operation} idempotencyKey is sent as the Idempotency-Key header, which must be 1-${MAX_IDEMPOTENCY_KEY_LENGTH} printable ASCII characters without spaces`
		);
	}
	return { signal: options.signal, headers: { 'Idempotency-Key': key } };
}
/**
 * The host-facing client.
 *
 * Every method is a thin, typed call onto a documented endpoint. The SDK is a
 * convenience layer, never an alternate source of state or authorization: it
 * holds no cache, makes no decisions the server would not make, and adds no
 * permission the API does not already grant.
 */
export class KilasFlowClient {
	readonly #transport: Transport;

	constructor(options: TransportOptions) {
		this.#transport = new Transport(options);
	}

	/** Base URL this client talks to, useful for building embed URLs. */
	get baseUrl(): string {
		return this.#transport.baseUrl;
	}

	// --- Workflows -----------------------------------------------------------

	/**
	 * Lists the tenant's workflows, newest first. Pass a query to page, or to
	 * keep only those with a tag or with host metadata, for example
	 * `{ metadata: { folder: 'sales' } }`. A bare `AbortSignal` is what this
	 * method took before the query existed, and it still works.
	 */
	listWorkflows(query?: WorkflowListQuery | AbortSignal, signal?: AbortSignal): Promise<WorkflowSummary[]> {
		if (isSignal(query)) return this.#transport.request('GET', '/workflows', { signal: query });
		try {
			const { metadata, ...rest } = query ?? {};
			return this.#transport.request('GET', '/workflows', {
				query: { ...rest, metadata: metadataFilter(metadata) },
				signal
			});
		} catch (error) {
			return Promise.reject(error);
		}
	}

	getWorkflow(workflowId: string, signal?: AbortSignal): Promise<WorkflowResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}`, { signal });
	}

	/**
	 * Creates a workflow. `document.metadata` is optional host metadata the
	 * workflow starts with; only the tenant's own key may set it (an agent
	 * token is refused with 403).
	 */
	createWorkflow(document: WorkflowCreateInput, signal?: AbortSignal): Promise<WorkflowResource> {
		return this.#transport.request('POST', '/workflows', { body: document, signal });
	}

	updateWorkflow(workflowId: string, document: WorkflowDocumentInput, signal?: AbortSignal): Promise<WorkflowResource> {
		return this.#transport.request('PUT', `/workflows/${encodeURIComponent(workflowId)}`, { body: document, signal });
	}

	/**
	 * Replaces a workflow's host metadata — the host's own key/value labels,
	 * such as an external reference or a folder — with `metadata`; `{}`
	 * clears it. It is not part of the document: no revision is appended and a
	 * save leaves it alone. Only the tenant's own key may set it: an embed
	 * session or an agent token is refused with 403. At most 32 keys, each
	 * 1-64 characters of `A-Z a-z 0-9 _ . : -`, each value at most 512 bytes.
	 */
	setWorkflowMetadata(
		workflowId: string,
		metadata: Record<string, string>,
		signal?: AbortSignal
	): Promise<WorkflowResource> {
		return this.#transport.request('PUT', `/workflows/${encodeURIComponent(workflowId)}/metadata`, {
			body: { metadata },
			signal
		});
	}

	deleteWorkflow(workflowId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/workflows/${encodeURIComponent(workflowId)}`, { signal });
	}

	/** Reads one immutable revision, such as the one an execution pinned. */
	getWorkflowVersion(workflowId: string, versionId: string, signal?: AbortSignal): Promise<WorkflowVersionResource> {
		return this.#transport.request(
			'GET',
			`/workflows/${encodeURIComponent(workflowId)}/versions/${encodeURIComponent(versionId)}`,
			{ signal }
		);
	}

	/** Lists one workflow's revisions, newest first. The rows omit the document. */
	listWorkflowVersions(
		workflowId: string,
		query: WorkflowVersionListQuery = {},
		signal?: AbortSignal
	): Promise<WorkflowVersionListResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/versions`, {
			query: { ...query },
			signal
		});
	}

	/**
	 * Publishes a revision so production traffic runs it. The reason is
	 * optional and lands in the publish audit trail when given. The answer's
	 * `notices` say what the workflow still needs, as an activation's do.
	 */
	publishWorkflowVersion(
		workflowId: string,
		versionId: string,
		reason?: string,
		signal?: AbortSignal
	): Promise<ActivationResource> {
		return this.#transport.request(
			'POST',
			`/workflows/${encodeURIComponent(workflowId)}/versions/${encodeURIComponent(versionId)}/publish`,
			{ body: reason === undefined ? undefined : { reason }, signal }
		);
	}

	/**
	 * What a workflow has on staging beside production: the revisions, where
	 * staging answers, and in `needs` each credential, data table, workflow and
	 * collection that staging uses a counterpart for.
	 */
	getWorkflowStaging(workflowId: string, signal?: AbortSignal): Promise<StagingResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/staging`, { signal });
	}

	/**
	 * Serves a revision, the latest when none is named, at the workflow's staging
	 * address with the counterparts chosen for it. Production does not change.
	 * Choices are kept, so name only new ones. Without one that is needed it
	 * rejects with a `422` whose `problem.errors` carry the value
	 * `{ code: 'staging.missing', need }`. Needs a tenant-wide key, as every
	 * change of staging does.
	 */
	stageWorkflow(workflowId: string, staging: StageWorkflowInputBody = {}, signal?: AbortSignal): Promise<StagingResource> {
		return this.#transport.request('PUT', `/workflows/${encodeURIComponent(workflowId)}/staging`, { body: staging, signal });
	}

	/** Takes a workflow off staging. Its choices are kept, and production does not change. */
	unstageWorkflow(workflowId: string, signal?: AbortSignal): Promise<StagingResource> {
		return this.#transport.request('DELETE', `/workflows/${encodeURIComponent(workflowId)}/staging`, { signal });
	}

	/**
	 * Publishes exactly the revision on staging, with production's own credentials
	 * and data. Give `versionId` to be refused with `409` when staging runs another
	 * one by now.
	 */
	promoteWorkflowStaging(workflowId: string, move: MoveVersionInputBody = {}, signal?: AbortSignal): Promise<ActivationResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/staging/promote`, { body: move, signal });
	}

	/** Publishes the revision production ran before this one. Again goes back one further, and `409` says there is none. */
	rollbackWorkflow(workflowId: string, move: MoveVersionInputBody = {}, signal?: AbortSignal): Promise<ActivationResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/rollback`, { body: move, signal });
	}

	/** Restores a revision's document into a new draft. Shares publish's audit reason. */
	restoreWorkflowVersion(
		workflowId: string,
		versionId: string,
		reason?: string,
		signal?: AbortSignal
	): Promise<WorkflowResource> {
		return this.#transport.request(
			'POST',
			`/workflows/${encodeURIComponent(workflowId)}/versions/${encodeURIComponent(versionId)}/restore`,
			{ body: reason === undefined ? undefined : { reason }, signal }
		);
	}

	/** Reads a workflow's publish audit trail: what was published, unpublished, or restored. */
	listWorkflowPublishEvents(workflowId: string, signal?: AbortSignal): Promise<WorkflowPublishEventResource[]> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/publish-events`, { signal });
	}

	/**
	 * Reads the import report stored with a revision: what the n8n
	 * translation could not carry faithfully, per node and per field. A
	 * revision that was not imported answers with no source and no issues,
	 * so "clean import" and "never imported" stay distinguishable. Without a
	 * `versionId` the newest revision is read.
	 */
	getWorkflowDiagnostics(
		workflowId: string,
		options: { versionId?: string } = {},
		signal?: AbortSignal
	): Promise<WorkflowDiagnosticsResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/diagnostics`, {
			query: { versionId: options.versionId },
			signal
		});
	}

	/**
	 * Lists every webhook trigger's public address: the URL a sender is
	 * configured with, minted on the first read (or the first import) and
	 * reused forever, so it is known before activation and unchanged by it.
	 */
	listWorkflowWebhooks(workflowId: string, signal?: AbortSignal): Promise<WebhookRouteResource[]> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/webhooks`, { signal });
	}

	/**
	 * Lets a webhook trigger of a workflow that is not active take one real
	 * request, for five minutes or `seconds`, without running anything. While it
	 * waits, and once the request came, another call answers how it stands;
	 * `restart` waits for the next one. Pass the answer's `request` to
	 * `runWorkflow` as its input. Rejects with a `409` while the workflow is
	 * active, because a request then runs it.
	 */
	listenForWebhookRequest(
		workflowId: string,
		nodeId: string,
		options: { seconds?: number; restart?: boolean } = {},
		signal?: AbortSignal
	): Promise<WebhookListenResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/webhooks/${encodeURIComponent(nodeId)}/listen`, {
			body: options,
			signal
		});
	}

	/** Says whether a trigger still waits for its test request, with the request once it came. */
	getWebhookListen(workflowId: string, nodeId: string, signal?: AbortSignal): Promise<WebhookListenResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/webhooks/${encodeURIComponent(nodeId)}/listen`, { signal });
	}

	/** Stops waiting for a test request, and deletes the one that came. */
	stopWebhookListen(workflowId: string, nodeId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/workflows/${encodeURIComponent(workflowId)}/webhooks/${encodeURIComponent(nodeId)}/listen`, { signal });
	}

	/**
	 * Lists how the triggers that poll a service or hold a connection open are
	 * doing. One whose `state` is `failing` starts no runs, and `problem` says
	 * why. Empty while the workflow is inactive.
	 */
	listWorkflowTriggers(workflowId: string, signal?: AbortSignal): Promise<WorkflowTriggerResource[]> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/triggers`, { signal });
	}

	/**
	 * Describes the workflow as something to call: the JSON Schema of the input
	 * its sub-workflow trigger declares and of the output in
	 * `settings.outputSchema`, for the revision a call would run (the active one,
	 * or the latest draft). An undeclared side is `{ type: 'object' }` with
	 * `declared: false`. Use it to build the tool definition you show a model.
	 */
	getWorkflowContract(workflowId: string, signal?: AbortSignal): Promise<WorkflowContract> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/contract`, { signal });
	}

	activateWorkflow(workflowId: string, signal?: AbortSignal): Promise<ActivationResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/activate`, { signal });
	}

	deactivateWorkflow(workflowId: string, signal?: AbortSignal): Promise<WorkflowResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/deactivate`, { signal });
	}

	/**
	 * Queues a manual run and returns immediately with the execution record.
	 *
	 * With an `idempotencyKey`, a retry that carries the same key and the
	 * same input is answered with the first execution record instead of a
	 * second run — see {@link IdempotentWriteOptions} and the guide at
	 * `/guides/idempotency/`.
	 */
	// Async so a refused key rejects rather than throwing synchronously: a
	// caller awaits this, and a sync throw would escape their .catch().
	async runWorkflow(
		workflowId: string,
		input?: unknown,
		options?: AbortSignal | RunWorkflowOptions
	): Promise<{ id: string; status: string }> {
		const { signal, headers } = idempotentWrite(options, 'runWorkflow');
		const body: {
			input?: unknown;
			workflowVersionId?: string;
			destinationNodeId?: string;
			destinationMode?: string;
			test?: boolean;
		} = {};
		if (input !== undefined) body.input = input;
		// Duck-typed like the options above: a bare AbortSignal is what this
		// method took before either option existed, and it still works.
		if (options !== undefined && typeof options === 'object' && 'workflowVersionId' in options) {
			const revision = options.workflowVersionId;
			if (revision !== undefined && revision !== '') body.workflowVersionId = revision;
		}
		if (options !== undefined && typeof options === 'object' && 'destinationNodeId' in options) {
			const destination = options.destinationNodeId;
			if (destination !== undefined && destination !== '') {
				body.destinationNodeId = destination;
				if (options.destinationMode !== undefined) body.destinationMode = options.destinationMode;
			}
		}
		if (options !== undefined && typeof options === 'object' && 'test' in options && options.test === true) {
			body.test = true;
		}
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/run`, {
			body,
			signal,
			headers
		});
	}

	/**
	 * Queues a manual run of a document that is not saved: the workflow as an
	 * editor holds it, with its unsaved edits. No revision is created, and the
	 * document is kept only with the execution it was queued for.
	 *
	 * The document is validated and checked exactly as a save of it would be,
	 * so a scoped key or an embed session needs both `workflow:write` and
	 * `workflow:run`. The returned record reads `draft: true`.
	 */
	runWorkflowDraft(
		workflowId: string,
		document: WorkflowDocumentInput,
		options: RunWorkflowDraftOptions = {}
	): Promise<ExecutionRequestResource> {
		const { signal, ...rest } = options;
		const body: Record<string, unknown> = { document };
		for (const [key, value] of Object.entries(rest)) {
			if (value !== undefined && value !== '') body[key] = value;
		}
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/run-draft`, { body, signal });
	}

	/**
	 * Compiles a document without saving it.
	 *
	 * The same compiler activation runs, so the diagnostics are the ones a
	 * save would have refused on — which is what makes this the check an
	 * agent runs before it writes anything. Nothing is stored, and an invalid
	 * document is a successful answer carrying `valid: false`.
	 */
	validateWorkflowDocument(document: WorkflowDocumentInput, signal?: AbortSignal): Promise<ValidateWorkflowResource> {
		return this.#transport.request('POST', '/workflows/validate', { body: document, signal });
	}

	/**
	 * Copies a workflow's newest revision into a new workflow under the same
	 * tenant, named `<name> (copy)` unless one is given.
	 */
	duplicateWorkflow(
		workflowId: string,
		options: { name?: string } = {},
		signal?: AbortSignal
	): Promise<WorkflowResource> {
		return this.#transport.request('POST', `/workflows/${encodeURIComponent(workflowId)}/duplicate`, {
			body: options.name === undefined ? undefined : { name: options.name },
			signal
		});
	}

	// --- Host events ---------------------------------------------------------

	/**
	 * Publishes one host event: the recommended host → workflow path. Every
	 * active workflow whose event trigger lists the event's type queues an
	 * execution of its active revision, and the answer names what ran —
	 * `matched` carries each workflow with its execution id, `filtered` the
	 * ones that did not run and why. Both carry each workflow's host
	 * `metadata`, so a host can act on its own labels (say, a workflow that
	 * takes over a reply) without a lookup. An event nobody listens for is
	 * accepted and matches nothing.
	 *
	 * The write is retryable: pass an idempotency key (or rely on the event's
	 * own `eventId`) and a retry after a timeout answers with the first
	 * outcome instead of running every workflow again.
	 */
	async publishEvent(
		event: PublishEvent,
		options?: AbortSignal | IdempotentWriteOptions
	): Promise<PublishEventResult> {
		const { signal, headers } = idempotentWrite(options, 'publishEvent');
		const body: Record<string, unknown> = { type: event.type };
		if (event.eventId !== undefined) body.eventId = event.eventId;
		if (event.payload !== undefined) body.payload = event.payload;
		if (event.occurredAt !== undefined) body.occurredAt = event.occurredAt;
		if (event.customData !== undefined) body.customData = event.customData;
		return this.#transport.request('POST', '/events', { body, signal, headers });
	}

	/**
	 * Lists the event types at least one active workflow of the tenant listens
	 * for. A host that raises many events, or whose events carry its customers'
	 * data, can keep the list for a short while and publish only what is on it.
	 */
	async listEventSubscriptions(signal?: AbortSignal): Promise<string[]> {
		const listed: EventSubscriptionsResource = await this.#transport.request('GET', '/events/subscriptions', { signal });
		return listed.types ?? [];
	}

	// --- Tools ---------------------------------------------------------------

	/**
	 * Lists the tools the tenant's active workflows publish with a Tool
	 * Trigger. `name`, `description` and `inputSchema` are what a model API
	 * takes as a tool definition.
	 */
	async listTools(signal?: AbortSignal): Promise<ToolResource[]> {
		const listed: ToolListResource = await this.#transport.request('GET', '/tools', { signal });
		return listed.tools ?? [];
	}

	/**
	 * Calls a tool and waits for its answer: `succeeded` with the `result`,
	 * `failed`, or `running` when the workflow has not answered within 25
	 * seconds. Input that does not match the tool's schema is
	 * refused with 422, one error per field, and runs nothing.
	 *
	 * The call is retryable: pass the model's own tool-call id as the
	 * idempotency key, and a retry after a timeout never runs the workflow
	 * twice. Repeating a `running` call with its key waits for its answer.
	 */
	async callTool(
		name: string,
		call: ToolCall = {},
		options?: AbortSignal | IdempotentWriteOptions
	): Promise<ToolCallResource> {
		const { signal, headers } = idempotentWrite(options, 'callTool');
		const body: Record<string, unknown> = {};
		if (call.input !== undefined) body.input = call.input;
		if (call.context !== undefined) body.context = call.context;
		if (call.customData !== undefined) body.customData = call.customData;
		return this.#transport.request('POST', `/tools/${encodeURIComponent(name)}/call`, { body, signal, headers });
	}

	// --- Executions ----------------------------------------------------------

	async listExecutions(query: ExecutionListQuery = {}, signal?: AbortSignal): Promise<ExecutionListResource> {
		const { customData, ...rest } = query;
		return this.#transport.request('GET', '/executions', {
			query: { ...rest, customData: customDataFilter(customData) },
			signal
		});
	}

	getExecution(executionId: string, signal?: AbortSignal): Promise<ExecutionResource> {
		return this.#transport.request('GET', `/executions/${encodeURIComponent(executionId)}`, { signal });
	}

	/**
	 * Reads the workflow document an execution ran: the revision its
	 * `workflowVersionId` names, or, for a run of an unsaved draft
	 * (`draft: true`), the draft itself, which no revision holds.
	 */
	getExecutionDocument(executionId: string, signal?: AbortSignal): Promise<ExecutionDocumentResource> {
		return this.#transport.request('GET', `/executions/${encodeURIComponent(executionId)}/document`, { signal });
	}

	cancelExecution(executionId: string, signal?: AbortSignal): Promise<{ id: string; status: string }> {
		return this.#transport.request('POST', `/executions/${encodeURIComponent(executionId)}/cancel`, { signal });
	}

	/**
	 * Queues a finished execution again, carrying its workflow, its revision
	 * and its input — the same queue path a manual run takes, with the
	 * revision named instead of resolved. An execution that is still queued,
	 * running or waiting is refused with 409.
	 *
	 * The new execution names the one it retries in `retryOf`. With
	 * `useCurrentRevision` the same input runs on the workflow's newest
	 * revision instead. A bare `AbortSignal` is what this method took before
	 * the options existed, and it still works.
	 */
	retryExecution(executionId: string, options?: AbortSignal | RetryExecutionOptions): Promise<ExecutionResource> {
		const signal = isSignal(options) ? options : options?.signal;
		const useCurrentRevision = !isSignal(options) && options?.useCurrentRevision === true;
		return this.#transport.request('POST', `/executions/${encodeURIComponent(executionId)}/retry`, {
			// No body unless the caller chose a revision: a server that
			// predates the option reads the call exactly as it always did.
			body: useCurrentRevision ? { useCurrentRevision: true } : undefined,
			signal
		});
	}

	/**
	 * Permanently deletes a finished execution, with its node-run trace and
	 * the binary payloads it stored. An execution that is still queued,
	 * running or waiting is refused with 409: cancel it first. Only the
	 * tenant's own key may delete — an embed session and a scoped key are
	 * refused with 403.
	 */
	deleteExecution(executionId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/executions/${encodeURIComponent(executionId)}`, { signal });
	}

	/**
	 * Evaluates one expression against a finished execution's stored node
	 * outputs, exactly as the runtime would have evaluated it during the run.
	 *
	 * Read-only: nothing is written and the workflow is not run again, so this
	 * is the cheap way to ask what a field held at a node. `nodeId` narrows
	 * the context to one node's output.
	 */
	evalExpression(
		executionId: string,
		expression: string,
		options: { nodeId?: string } = {},
		signal?: AbortSignal
	): Promise<EvalExpressionResource> {
		return this.#transport.request('POST', `/executions/${encodeURIComponent(executionId)}/eval`, {
			body: { expression, nodeId: options.nodeId },
			signal
		});
	}

	/**
	 * Downloads a file a node produced or received during an execution, by
	 * the id on the item's `binary` reference. Resolves the bytes as a Blob
	 * whose `type` is the media type the server answered with: a type that
	 * is not safe to show inline (HTML, SVG, scripts) arrives as
	 * `application/octet-stream`. `download: true` asks for an attachment
	 * disposition; the bytes are the same. A file the execution never held,
	 * or whose contents were already removed, answers 404.
	 */
	getExecutionBinary(
		executionId: string,
		binaryId: string,
		options: { download?: boolean } = {},
		signal?: AbortSignal
	): Promise<Blob> {
		return this.#transport.request(
			'GET',
			`/executions/${encodeURIComponent(executionId)}/binary/${encodeURIComponent(binaryId)}`,
			{ query: { download: options.download }, accept: '*/*', blob: true, signal }
		);
	}

	/** Absolute URL of an execution's live event stream. */
	executionEventsUrl(executionId: string): string {
		return this.#transport.url(`/executions/${encodeURIComponent(executionId)}/events`);
	}

	// --- Credentials -----------------------------------------------------------

	/** Lists the credential types a host can render a form for. Values are never returned. */
	listCredentialTypes(signal?: AbortSignal): Promise<CredentialTypeResource[]> {
		return this.#transport.request('GET', '/credential-types', { signal });
	}

	listCredentials(signal?: AbortSignal): Promise<CredentialResource[]> {
		return this.#transport.request('GET', '/credentials', { signal });
	}

	createCredential(body: CredentialBody, signal?: AbortSignal): Promise<CredentialResource> {
		return this.#transport.request('POST', '/credentials', { body, signal });
	}

	getCredential(credentialId: string, signal?: AbortSignal): Promise<CredentialResource> {
		return this.#transport.request('GET', `/credentials/${encodeURIComponent(credentialId)}`, { signal });
	}

	updateCredential(credentialId: string, body: CredentialBody, signal?: AbortSignal): Promise<CredentialResource> {
		return this.#transport.request('PUT', `/credentials/${encodeURIComponent(credentialId)}`, { body, signal });
	}

	deleteCredential(credentialId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/credentials/${encodeURIComponent(credentialId)}`, { signal });
	}

	/**
	 * Probes a stored credential and reports whether it actually works. The
	 * answer carries no secret and no remote body — only whether the probe
	 * succeeded and, on failure, why.
	 */
	testCredential(credentialId: string, signal?: AbortSignal): Promise<TestCredentialResource> {
		return this.#transport.request('POST', `/credentials/${encodeURIComponent(credentialId)}/test`, { signal });
	}

	/** Probes an unsaved credential payload, e.g. to validate a form before storing it. */
	testCredentialPayload(type: string, body: TestPayloadBody, signal?: AbortSignal): Promise<TestCredentialResource> {
		return this.#transport.request('POST', `/credential-types/${encodeURIComponent(type)}/test`, { body, signal });
	}

	// --- Authentication and keys -----------------------------------------------

	/**
	 * Signs in with email and password. The session arrives as an HttpOnly
	 * cookie in the transport's response headers — the JSON body returned here
	 * only describes the caller it authenticated as.
	 */
	login(credentials: LoginInputBody, signal?: AbortSignal): Promise<PrincipalResource> {
		return this.#transport.request('POST', '/auth/login', { body: credentials, signal });
	}

	logout(signal?: AbortSignal): Promise<void> {
		return this.#transport.request('POST', '/auth/logout', { signal });
	}

	/** Describes the tenant and identity this request authenticated as. */
	getMe(signal?: AbortSignal): Promise<PrincipalResource> {
		return this.#transport.request('GET', '/auth/me', { signal });
	}

	/** Lists this tenant's keys. No secret is ever included. */
	listApiKeys(signal?: AbortSignal): Promise<ListAPIKeysOutputBody> {
		return this.#transport.request('GET', '/api-keys', { signal });
	}

	/**
	 * Mints a key and returns it in full exactly once. The server keeps only a
	 * hash and cannot show it again, so the caller must persist `token` now.
	 */
	createApiKey(label: string, signal?: AbortSignal): Promise<CreatedAPIKeyResource> {
		return this.#transport.request('POST', '/api-keys', { body: { label }, signal });
	}

	/** Revokes a key immediately and permanently, keeping the row for audit. */
	revokeApiKey(keyId: string, signal?: AbortSignal): Promise<APIKeyResource> {
		return this.#transport.request('DELETE', `/api-keys/${encodeURIComponent(keyId)}`, { signal });
	}

	/**
	 * Mints a single-use ticket for one execution's event stream. EventSource
	 * cannot send an Authorization header, so the ticket is spent as a query
	 * parameter on the URL {@link executionEventsUrl} builds.
	 */
	createStreamTicket(executionId: string, signal?: AbortSignal): Promise<StreamTicketResource> {
		return this.#transport.request('POST', '/stream-tickets', { body: { executionId }, signal });
	}

	// --- Tenants (operator surface) ----------------------------------------------
	//
	// The deployment's customers, their accounts, and keys minted on their
	// behalf. Every method here requires the operator credential — an API key
	// scoped to the operator tenant — and reaches across tenants, so a
	// customer's own key or any session is refused by the server. No embed
	// session may reach any of it: an embedded editor is bound to one workflow
	// or one datastore, never to the roster behind it.

	/** Lists every tenant in the deployment, oldest first, with its account count. */
	listTenants(signal?: AbortSignal): Promise<ListTenantsOutputBody> {
		return this.#transport.request('GET', '/tenants', { signal });
	}

	/**
	 * Adds a tenant. The ID is stable — it appears in URLs and on every row
	 * scoped to the tenant — so a taken ID is answered with a 409 rather than
	 * a silent reuse of the tenant already holding it.
	 */
	createTenant(input: CreateTenantInputBody, signal?: AbortSignal): Promise<TenantResource> {
		return this.#transport.request('POST', '/tenants', { body: input, signal });
	}

	/** Reads one tenant, such as the resource a create answered with. */
	getTenant(tenantId: string, signal?: AbortSignal): Promise<TenantResource> {
		return this.#transport.request('GET', `/tenants/${encodeURIComponent(tenantId)}`, { signal });
	}

	/**
	 * One tenant's metered usage, the same report as `getUsage`, so a host can
	 * bill every customer from the operator key. A tenant's ledger is removed
	 * with the tenant: read it before `deleteTenant` if it still has to be
	 * billed.
	 */
	getTenantUsage(tenantId: string, params: GetTenantUsageParams = {}, signal?: AbortSignal): Promise<UsageResource> {
		return this.#transport.request('GET', `/tenants/${encodeURIComponent(tenantId)}/usage`, {
			query: { ...params },
			signal
		});
	}

	/**
	 * Changes a tenant's settings and answers with the tenant as stored. The
	 * `settings` object is a merge patch, section by section: an object is
	 * merged field by field, and `null` removes a field or a whole section so
	 * the tenant falls back to the deployment configuration. A section or
	 * field the server does not accept is refused with
	 * `tenant_settings_unknown_key`, a value its section rejects with
	 * `tenant_settings_invalid` (both 422), and nothing is written. Each change
	 * bumps `settingsVersion`; it applies at once on the serving process and
	 * within 5 seconds on every other one. Needs the operator credential.
	 *
	 * @example
	 * await server.updateTenant('acme', { settings: { rateLimit: { runPerMinute: 30 } } });
	 */
	updateTenant(tenantId: string, input: UpdateTenantInputBody, signal?: AbortSignal): Promise<TenantResource> {
		return this.#transport.request('PATCH', `/tenants/${encodeURIComponent(tenantId)}`, { body: input, signal });
	}

	/**
	 * Deletes a tenant and everything it owns — executions and their payload
	 * files, workflows and versions, credentials, schedules, webhook
	 * deliveries, datastores and their physical tables, accounts, keys, and
	 * finally the tenant row — and answers with what was removed, per table.
	 * This is irreversible, and it needs the operator credential: a customer's
	 * key is refused like any other non-operator principal.
	 *
	 * The call is idempotent. Repeating it converges, so a deletion is
	 * confirmed by sending it again and reading zeros, and an interrupted one
	 * is resumed the same way. A tenant large enough can outlast this client's
	 * default `timeoutMs` (30s) or a proxy's idle timeout; the server keeps
	 * going when the request is abandoned, so a timed-out call is repeated
	 * rather than reported as a failure. A host that wants one call to wait can
	 * raise `timeoutMs` on the client.
	 */
	deleteTenant(tenantId: string, signal?: AbortSignal): Promise<TenantDeletionResource> {
		return this.#transport.request('DELETE', `/tenants/${encodeURIComponent(tenantId)}`, { signal });
	}

	/**
	 * Mints a key on another tenant's behalf and returns it in full exactly
	 * once. The tenant-scoped `/api-keys` can only mint for the caller, so a
	 * tenant created without this call would have no credential of its own.
	 */
	createTenantApiKey(
		tenantId: string,
		input: CreateTenantAPIKeyInputBody,
		signal?: AbortSignal
	): Promise<CreatedAPIKeyResource> {
		return this.#transport.request('POST', `/tenants/${encodeURIComponent(tenantId)}/api-keys`, {
			body: input,
			signal
		});
	}

	/** Lists one tenant's accounts. No password hash is ever included. */
	listTenantUsers(tenantId: string, signal?: AbortSignal): Promise<ListTenantUsersOutputBody> {
		return this.#transport.request('GET', `/tenants/${encodeURIComponent(tenantId)}/users`, { signal });
	}

	/** Creates an account that can sign in immediately with the password it was given. */
	createTenantUser(tenantId: string, input: CreateTenantUserInputBody, signal?: AbortSignal): Promise<UserResource> {
		return this.#transport.request('POST', `/tenants/${encodeURIComponent(tenantId)}/users`, {
			body: input,
			signal
		});
	}

	/**
	 * Stops an account signing in from the next request onwards. The row is
	 * kept, so the workflows and executions it authored still have a name,
	 * and {@link enableTenantUser} reverses the marker without touching the
	 * password.
	 */
	disableTenantUser(tenantId: string, userId: string, signal?: AbortSignal): Promise<UserResource> {
		return this.#transport.request(
			'POST',
			`/tenants/${encodeURIComponent(tenantId)}/users/${encodeURIComponent(userId)}/disable`,
			{ signal }
		);
	}

	/** Clears the offboarding marker, so the account signs in with the password it already had. */
	enableTenantUser(tenantId: string, userId: string, signal?: AbortSignal): Promise<UserResource> {
		return this.#transport.request(
			'POST',
			`/tenants/${encodeURIComponent(tenantId)}/users/${encodeURIComponent(userId)}/enable`,
			{ signal }
		);
	}

	/**
	 * Sets a new password: the operator's reset. The old password stops
	 * working at once, and sessions minted under it are cut loose by the
	 * account's password version rather than left to expire.
	 */
	setTenantUserPassword(
		tenantId: string,
		userId: string,
		input: SetUserPasswordInputBody,
		signal?: AbortSignal
	): Promise<UserResource> {
		return this.#transport.request(
			'POST',
			`/tenants/${encodeURIComponent(tenantId)}/users/${encodeURIComponent(userId)}/password`,
			{ body: input, signal }
		);
	}

	// --- Schedules -------------------------------------------------------------

	listSchedules(signal?: AbortSignal): Promise<ScheduleResource[]> {
		return this.#transport.request('GET', '/schedules', { signal });
	}

	createSchedule(schedule: ScheduleBody, signal?: AbortSignal): Promise<ScheduleResource> {
		return this.#transport.request('POST', '/schedules', { body: schedule, signal });
	}

	updateSchedule(scheduleId: string, schedule: ScheduleBody, signal?: AbortSignal): Promise<ScheduleResource> {
		return this.#transport.request('PUT', `/schedules/${encodeURIComponent(scheduleId)}`, { body: schedule, signal });
	}

	deleteSchedule(scheduleId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/schedules/${encodeURIComponent(scheduleId)}`, { signal });
	}

	/**
	 * Reads a cron expression the way the scheduler will, without storing
	 * anything: its zone, its plain-language description and its next fire
	 * times. An expression `createSchedule` would refuse is refused with 422.
	 */
	previewSchedule(params: PreviewScheduleParams, signal?: AbortSignal): Promise<SchedulePreviewResource> {
		return this.#transport.request('GET', '/schedules/preview', { query: { ...params }, signal });
	}

	/** The IANA zones a `TZ=` prefix may name on this instance, UTC first. */
	listScheduleTimezones(signal?: AbortSignal): Promise<ScheduleTimezonesResource> {
		return this.#transport.request('GET', '/schedules/timezones', { signal });
	}

	// --- Overview ----------------------------------------------------------------

	/**
	 * The tenant in counts: workflows and schedules with how many are active,
	 * credentials, and the last 24 hours of executions by outcome with the five
	 * newest failures.
	 */
	getOverview(signal?: AbortSignal): Promise<OverviewResource> {
		return this.#transport.request('GET', '/overview', { signal });
	}

	// --- Usage -------------------------------------------------------------------

	/**
	 * The caller's tenant's metered usage over a range of UTC days: executions
	 * by trigger and final status, their run time and node runs, and model
	 * calls and tokens per model. `from` defaults to the first day of the
	 * current month and `to` to today; `granularity` groups by `day`, `month`
	 * or into one `total`. Retention and deletion never lower these numbers.
	 */
	getUsage(params: GetUsageParams = {}, signal?: AbortSignal): Promise<UsageResource> {
		return this.#transport.request('GET', '/usage', { query: { ...params }, signal });
	}

	// --- Endpoints ---------------------------------------------------------------
	// The API Endpoint nodes the tenant has published. Each answers at a public
	// URL under `/endpoints/<handle>/`, where the handle is the tenant's own and
	// never changes.

	/**
	 * Lists every API Endpoint the caller's tenant has published, sorted by path
	 * and method, with the public URL each answers at. Refused to embed sessions
	 * and to keys bound to one workflow.
	 */
	listEndpoints(signal?: AbortSignal, params: ListEndpointsParams = {}): Promise<EndpointListResource> {
		return this.#transport.request('GET', '/endpoints', { query: { ...params }, signal });
	}

	/**
	 * Returns the tenant's API as an OpenAPI 3.1 document: every endpoint, its
	 * parameters and request schemas, how callers authenticate, and the answers
	 * given before a run. Feed it to a client generator or an API reference.
	 * Refused to embed sessions and to keys bound to one workflow.
	 */
	getEndpointsOpenAPI(signal?: AbortSignal, params: GetEndpointsOpenapiParams = {}): Promise<Record<string, unknown>> {
		return this.#transport.request('GET', '/endpoints/openapi.json', { query: { ...params }, signal });
	}

	/**
	 * Counts each route's requests over a window (`1h`, `24h` or `7d`, default
	 * `24h`): how many, how many got a 4xx or a 5xx, and the median and 95th
	 * percentile time to answer. Refused to embed sessions and to keys bound to
	 * one workflow.
	 */
	getEndpointStats(params: GetEndpointStatsParams = {}, signal?: AbortSignal): Promise<EndpointStatsListResource> {
		return this.#transport.request('GET', '/endpoints/stats', { query: { ...params }, signal });
	}

	/**
	 * Lists requests the tenant's endpoints answered, newest first: route,
	 * status, time to answer, key prefix and run. No body, header, query or path
	 * value is kept. Pass the answer's `next` as `before` for the next page.
	 * Refused to embed sessions and to keys bound to one workflow.
	 */
	listEndpointRequests(params: ListEndpointRequestsParams = {}, signal?: AbortSignal): Promise<EndpointRequestListResource> {
		return this.#transport.request('GET', '/endpoints/requests', { query: { ...params }, signal });
	}

	/**
	 * Serves the tenant's endpoints at the root of a host of its own, such as
	 * `api.acme.com`, in place of the one it had. Give the name without a
	 * scheme, port or path, and point it at the server first. Needs a
	 * tenant-wide key.
	 */
	setEndpointHost(host: EndpointHostBody, signal?: AbortSignal): Promise<EndpointHostResource> {
		return this.#transport.request('PUT', '/endpoints/host', { body: host, signal });
	}

	/**
	 * Reads the host the tenant's endpoints are served at. With `host`, reads
	 * the DNS record that proves a host before it is set, and whether the DNS
	 * has it.
	 */
	getEndpointHost(host?: string, signal?: AbortSignal): Promise<EndpointHostResource> {
		return this.#transport.request('GET', '/endpoints/host', { query: { host }, signal });
	}

	/** Lists every tenant's API host, for the operator. */
	listEndpointHosts(signal?: AbortSignal): Promise<ListEndpointHostsOutputBody> {
		return this.#transport.request('GET', '/endpoint-hosts', { signal });
	}

	/** Takes an API host from the tenant that has it, for the operator. Its `/endpoints/<handle>` address keeps answering. */
	removeEndpointHost(host: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/endpoint-hosts/${encodeURIComponent(host)}`, { signal });
	}

	/** Stops serving the endpoints at the tenant's own host. Its `/endpoints/<handle>` address keeps answering. */
	deleteEndpointHost(signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', '/endpoints/host', { signal });
	}

	/** Lists the keys the tenant's endpoints accept, newest first, without their secrets. */
	listEndpointKeys(signal?: AbortSignal): Promise<EndpointKeyResource[]> {
		return this.#transport.request('GET', '/endpoint-keys', { signal });
	}

	/**
	 * Mints a key for the callers of the tenant's API endpoints. The answer's
	 * `token` is the whole key and is returned only here: store it or hand it
	 * on now. An endpoint key cannot call this management API.
	 */
	createEndpointKey(key: EndpointKeyBody, signal?: AbortSignal): Promise<CreatedEndpointKeyResource> {
		return this.#transport.request('POST', '/endpoint-keys', { body: key, signal });
	}

	/** Revokes a key: its holder is refused from the next request on. */
	deleteEndpointKey(keyId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/endpoint-keys/${encodeURIComponent(keyId)}`, { signal });
	}

	// --- Variables ---------------------------------------------------------------
	// The tenant's key/value pairs every workflow reads as `$vars.KEY`. Values
	// are stored as plain text: put a secret in a credential instead. A running
	// execution keeps the values it started with.

	listVariables(signal?: AbortSignal): Promise<VariableResource[]> {
		return this.#transport.request('GET', '/variables', { signal });
	}

	/** Adds a variable. A key the tenant already has is refused with 409. */
	createVariable(variable: VariableBody, signal?: AbortSignal): Promise<VariableResource> {
		return this.#transport.request('POST', '/variables', { body: variable, signal });
	}

	/** Replaces a variable's key and value. Renaming onto a key the tenant already has is refused with 409. */
	updateVariable(variableId: string, variable: VariableBody, signal?: AbortSignal): Promise<VariableResource> {
		return this.#transport.request('PUT', `/variables/${encodeURIComponent(variableId)}`, { body: variable, signal });
	}

	deleteVariable(variableId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/variables/${encodeURIComponent(variableId)}`, { signal });
	}

	// --- Notifications ---------------------------------------------------------

	/**
	 * The caller's tenant's notification delivery log, newest first: each
	 * signed event with its attempts, the last response status and error, and
	 * when the next attempt is due. `status` narrows it to `pending`,
	 * `delivered` or `dead`; `limit` bounds it (1 to 200, default 50).
	 */
	listNotificationDeliveries(
		query: ListNotificationDeliveriesParams = {},
		signal?: AbortSignal
	): Promise<NotificationDeliveryResource[]> {
		return this.#transport.request('GET', '/notifications/deliveries', { query: { ...query }, signal });
	}

	// --- Node catalogue ----------------------------------------------------------

	/** Lists the registered node types. Consumers must ignore unknown fields on this payload. */
	listNodeTypes(signal?: AbortSignal): Promise<Definition[]> {
		return this.#transport.request('GET', '/node-types', { signal });
	}

	/**
	 * Absolute URL of a node's artwork, for an `<img src>`. Like
	 * {@link executionEventsUrl} this returns a URL rather than bytes: the
	 * route serves an image with an inert content policy and a long immutable
	 * cache lifetime, not JSON, so it does not fit the JSON transport.
	 */
	nodeIconUrl(nodeType: string, options: { version?: string; theme?: GetNodeIconTheme } = {}): string {
		return this.#transport.url(`/node-types/${encodeURIComponent(nodeType)}/icon`, {
			version: options.version,
			theme: options.theme
		});
	}

	/** Resolves a node's dynamic property options against its current configuration. */
	loadNodePropertyOptions(
		nodeType: string,
		input: LoadOptionsInputBody,
		signal?: AbortSignal
	): Promise<LoadOptionsResource> {
		return this.#transport.request('POST', `/node-types/${encodeURIComponent(nodeType)}/load-options`, {
			body: input,
			signal
		});
	}

	/** Resolves a resource mapper's columns. Shares load-options' request body deliberately. */
	loadNodePropertySchema(
		nodeType: string,
		input: LoadOptionsInputBody,
		signal?: AbortSignal
	): Promise<LoadSchemaResource> {
		return this.#transport.request('POST', `/node-types/${encodeURIComponent(nodeType)}/load-schema`, {
			body: input,
			signal
		});
	}

	/** Reads the expression surface the editor validates against, served rather than duplicated. */
	getExpressionGrammar(signal?: AbortSignal): Promise<ExpressionGrammar> {
		return this.#transport.request('GET', '/expression-grammar', { signal });
	}

	// --- Interop ---------------------------------------------------------------

	/**
	 * Imports an n8n workflow as a KilasFlow draft. The foreign document stays
	 * `unknown` — it is untrusted input — while the diagnostics and the minted
	 * webhook URLs are fully typed.
	 */
	importWorkflow(document: ImportWorkflowInputBody, signal?: AbortSignal): Promise<ImportedWorkflowResource> {
		return this.#transport.request('POST', '/workflows/import', { body: document, signal });
	}

	/**
	 * Imports every workflow of one or more n8n export files in one go, as
	 * drafts, with the calls between them connected.
	 *
	 * A workflow that can't be imported is listed with its reason and the others
	 * are imported all the same, so check `failed` and `workflows`, which comes in
	 * the order they need attention. With `preview` nothing is saved.
	 */
	importWorkflows(input: ImportWorkflowsInputBody, signal?: AbortSignal): Promise<ImportAllResource> {
		return this.#transport.request('POST', '/workflows/import-all', { body: input, signal });
	}

	/**
	 * Translates n8n JSON — nodes copied from an n8n canvas, or a whole export —
	 * into KilasFlow nodes and connections, with the same translator
	 * `importWorkflow` uses, and saves nothing.
	 *
	 * It answers the converted nodes and connections plus the import report
	 * (`unsupported`: what was blocked, carried differently or dropped), so a
	 * host can show a customer what a paste would become before it writes
	 * anything through `createWorkflow` or `updateWorkflow`. The foreign
	 * document stays `unknown` — it is untrusted input.
	 */
	convertWorkflowFragment(input: ConvertFragmentInputBody, signal?: AbortSignal): Promise<ConvertedFragmentResource> {
		return this.#transport.request('POST', '/workflows/convert', { body: input, signal });
	}

	/** Exports a workflow as n8n-compatible JSON plus what the format could not carry. */
	exportWorkflow(workflowId: string, signal?: AbortSignal): Promise<ExportedWorkflowResource> {
		return this.#transport.request('GET', `/workflows/${encodeURIComponent(workflowId)}/export`, {
			query: { format: 'n8n' },
			signal
		});
	}

	// --- System ----------------------------------------------------------------

	/** Liveness: the process is up. Does not check dependencies. */
	getHealth(signal?: AbortSignal): Promise<HealthOutputBody> {
		return this.#transport.request('GET', '/health', { signal });
	}

	/** Readiness: the instance can serve requests, including database reachability. */
	getReady(signal?: AbortSignal): Promise<ReadyOutputBody> {
		return this.#transport.request('GET', '/ready', { signal });
	}

	/**
	 * The newest version the server knows of, and the published security faults of
	 * the one that runs. Asks nobody. Only for the server's own workspace and the
	 * operator.
	 */
	getUpdates(signal?: AbortSignal): Promise<UpdatesOutputBody> {
		return this.#transport.request('GET', '/updates', { signal });
	}

	/** Has the server ask GitHub for a newer version and for security faults now. */
	checkUpdates(signal?: AbortSignal): Promise<UpdatesOutputBody> {
		return this.#transport.request('POST', '/updates/check', { signal });
	}

	// --- Datastores ----------------------------------------------------------

	/**
	 * The embed-scoped subset: the definition and row reads a datastore
	 * session may reach, plus the single-row insert proving the write scope.
	 * Every method is session-scoped by its datastore id — the same id the
	 * session was minted for — so a token bound to one table cannot name
	 * another. The management surface (columns, DDL, filtered writes, CSV
	 * transfer) follows below and stays with the backend key.
	 */

	/** Reads one datastore with its live columns in definition order. */
	getDatastore(datastoreId: string, signal?: AbortSignal): Promise<DatastoreResource> {
		return this.#transport.request('GET', `/datastores/${encodeURIComponent(datastoreId)}`, { signal });
	}

	/**
	 * Drafts a workflow that serves the datastore as a REST resource: list
	 * (keyset pages), get, create, update and delete, each an API Endpoint with
	 * a request schema built from the columns. Nothing is saved; pass
	 * `document` to `createWorkflow` and activate it. `operations` is a
	 * comma-separated subset of `list,get,create,update,delete`.
	 */
	getDatastoreEndpointWorkflow(
		datastoreId: string,
		params: GetDatastoreEndpointWorkflowParams = {},
		signal?: AbortSignal,
	): Promise<DatastoreEndpointWorkflowOutputBody> {
		return this.#transport.request('GET', `/datastores/${encodeURIComponent(datastoreId)}/endpoint-workflow`, {
			query: { ...params },
			signal,
		});
	}

	/**
	 * Lists one datastore's rows with the cursor for the next page, in id
	 * order or in the order of `sort` (`'column'`, `'column:asc'` or
	 * `'column:desc'`, at most 5 keys; id breaks ties, NULL sorts first
	 * ascending and last descending). A cursor is valid only with the sort
	 * that issued it. The flat filter triples are passed through as
	 * documented.
	 */
	listDatastoreRows(
		datastoreId: string,
		query: WithFilterObject<ListDatastoreRowsParams> = {},
		signal?: AbortSignal
	): Promise<RowListOutputBody> {
		// The generated params mark the repeated triples nullable; the
		// transport has no encoding for null, so a null triple is sent as
		// absent rather than as a value.
		const { limit, cursor, match, columnName, condition, value, sort, select, filter } = query;
		return this.#transport.request('GET', `/datastores/${encodeURIComponent(datastoreId)}/rows`, {
			query: {
				limit,
				cursor,
				match,
				...(columnName ? { columnName } : {}),
				...(condition ? { condition } : {}),
				...(value ? { value } : {}),
				...(sort ? { sort } : {}),
				...(select ? { select } : {}),
				...(filter ? { filter: filterQueryValue(filter) } : {}),
			},
			signal,
		});
	}

	/**
	 * Counts the rows that match the same flat filter triples
	 * {@link listDatastoreRows} takes; with no filter it counts the whole
	 * table. Rows written between a count and a listing can make the two
	 * differ.
	 */
	countDatastoreRows(
		datastoreId: string,
		query: WithFilterObject<CountDatastoreRowsParams> = {},
		signal?: AbortSignal
	): Promise<RowCountOutputBody> {
		const { match, columnName, condition, value, filter } = query;
		return this.#transport.request('GET', `/datastores/${encodeURIComponent(datastoreId)}/rows/count`, {
			query: {
				match,
				...(columnName ? { columnName } : {}),
				...(condition ? { condition } : {}),
				...(value ? { value } : {}),
				...(filter ? { filter: filterQueryValue(filter) } : {}),
			},
			signal,
		});
	}

	/** Returns one row by id. */
	getDatastoreRow(datastoreId: string, rowId: number, signal?: AbortSignal): Promise<GetDatastoreRow200> {
		return this.#transport.request(
			'GET',
			`/datastores/${encodeURIComponent(datastoreId)}/rows/${encodeURIComponent(String(rowId))}`,
			{ signal }
		);
	}

	// --- Datastore management ------------------------------------------------
	//
	// The backend surface: creating and destroying datastores, editing column
	// schemas, and filtered bulk row writes with a long-lived tenant API key.
	// None of it is reachable through an embed token by design — an embed
	// session is bound to one datastore and refused schema work outright —
	// so these methods send the host's own credential, never a session token.
	// A workflow SQL node can never read a datastore; the Datastore node and
	// this API are the only paths.

	/** Lists every datastore in the workspace. */
	listDatastores(signal?: AbortSignal): Promise<DatastoreListOutputBody> {
		return this.#transport.request('GET', '/datastores', { signal });
	}

	/**
	 * Creates a datastore; columns may arrive with it or be added afterwards
	 * through {@link addDatastoreColumn}. The column types are closed — see
	 * {@link DatastoreColumnType} — matching what the server stores.
	 */
	createDatastore(input: { name: string; columns?: DatastoreColumn[] }, signal?: AbortSignal): Promise<DatastoreResource> {
		const body: CreateDatastoreInputBody = {
			name: input.name,
			...(input.columns ? { columns: input.columns.map((column): DatastoreColumnInput => ({ ...column })) } : {})
		};
		return this.#transport.request('POST', '/datastores', { body, signal });
	}

	/** Renames a datastore; columns change through the column methods. */
	renameDatastore(datastoreId: string, name: string, signal?: AbortSignal): Promise<DatastoreResource> {
		return this.#transport.request('PUT', `/datastores/${encodeURIComponent(datastoreId)}`, {
			body: { name },
			signal
		});
	}

	/** Deletes a datastore and every row it holds. Answers 204, so resolves void. */
	deleteDatastore(datastoreId: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request('DELETE', `/datastores/${encodeURIComponent(datastoreId)}`, { signal });
	}

	/** Deletes every row and keeps the schema. */
	clearDatastore(datastoreId: string, signal?: AbortSignal): Promise<ClearedDatastoreOutputBody> {
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/clear`, { signal });
	}

	/** Appends one user column to a datastore. */
	addDatastoreColumn(datastoreId: string, column: DatastoreColumn, signal?: AbortSignal): Promise<DatastoreColumnResource> {
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/columns`, {
			body: { ...column },
			signal
		});
	}

	/** Renames one user column. There is no retype: a column's type is fixed at creation. */
	renameDatastoreColumn(
		datastoreId: string,
		columnName: string,
		newName: string,
		signal?: AbortSignal
	): Promise<DatastoreColumnResource> {
		return this.#transport.request(
			'PUT',
			`/datastores/${encodeURIComponent(datastoreId)}/columns/${encodeURIComponent(columnName)}`,
			{ body: { name: newName }, signal }
		);
	}

	/**
	 * Makes one user column refuse repeated values, or allow them again.
	 * Making it unique over rows that already repeat a value rejects with a
	 * 409 and changes nothing. While a column is unique, an
	 * `upsertDatastoreRow` whose filter is one `eq` on it runs as one
	 * statement, so concurrent upserts of the same key make one row.
	 */
	setDatastoreColumnUnique(
		datastoreId: string,
		columnName: string,
		unique: boolean,
		signal?: AbortSignal
	): Promise<DatastoreColumnResource> {
		return this.#transport.request(
			'PUT',
			`/datastores/${encodeURIComponent(datastoreId)}/columns/${encodeURIComponent(columnName)}/unique`,
			{ body: { unique }, signal }
		);
	}

	/** Removes one user column. Answers 204, so resolves void. */
	deleteDatastoreColumn(datastoreId: string, columnName: string, signal?: AbortSignal): Promise<void> {
		return this.#transport.request(
			'DELETE',
			`/datastores/${encodeURIComponent(datastoreId)}/columns/${encodeURIComponent(columnName)}`,
			{ signal }
		);
	}

	/**
	 * Sets columns on every row matching the filter and reads the touched
	 * rows back with the match count. The filter is required and must carry
	 * at least one condition: an empty filter is refused client-side rather
	 * than sent, because the server answers it with a 422 and never means
	 * "every row". The server exposes no dry-run parameter — the result
	 * envelope below is the whole answer — so there is nothing to expose.
	 */
	async updateDatastoreRows(
		datastoreId: string,
		filter: Filter,
		values: UpdateRowsInputBody['values'],
		signal?: AbortSignal
	): Promise<UpdateRowsOutputBody> {
		requireRowFilter(filter, 'updateDatastoreRows');
		return this.#transport.request('PUT', `/datastores/${encodeURIComponent(datastoreId)}/rows`, {
			body: { filter, values },
			signal
		});
	}

	/**
	 * Removes every row matching the filter and reads the removed rows back
	 * with the count. The signature takes no optional filter: a delete that
	 * cannot name its rows cannot be written, and an empty filter object is
	 * refused client-side rather than sent — a full-table wipe stays one
	 * forgotten argument away from impossible.
	 */
	async deleteDatastoreRows(datastoreId: string, filter: Filter, signal?: AbortSignal): Promise<DeleteRowsOutputBody> {
		requireRowFilter(filter, 'deleteDatastoreRows');
		return this.#transport.request('DELETE', `/datastores/${encodeURIComponent(datastoreId)}/rows`, {
			body: { filter },
			signal
		});
	}

	/**
	 * Updates every row matching the filter, or inserts one row from the
	 * values when nothing matches. Reports which of the two happened through
	 * `inserted`, with the affected rows either way.
	 *
	 * With an `idempotencyKey`, a retry is answered with this first outcome —
	 * `inserted` stays what the first attempt reported — instead of matching
	 * rows a second time. See {@link IdempotentWriteOptions}.
	 */
	async upsertDatastoreRow(
		datastoreId: string,
		filter: Filter,
		values: UpsertRowInputBody['values'],
		options?: AbortSignal | IdempotentWriteOptions
	): Promise<UpsertRowOutputBody> {
		requireRowFilter(filter, 'upsertDatastoreRow');
		const { signal, headers } = idempotentWrite(options, 'upsertDatastoreRow');
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/rows/upsert`, {
			body: { filter, values },
			signal,
			headers
		});
	}

	/**
	 * Adds to a number column on every row matching the filter, in one
	 * statement, and resolves the rows as that statement left them. This is
	 * the counter write: {@link updateDatastoreRows} reads the row and then
	 * writes it, so two concurrent callers lose a write, while the server's
	 * increment is atomic per row and hands each caller its own value. The
	 * amount defaults to 1 and may be negative; an empty cell counts as
	 * zero. The filter is required and refused client-side when empty, like
	 * every other row write.
	 */
	async incrementDatastoreRows(
		datastoreId: string,
		filter: Filter,
		column: string,
		amount = 1,
		signal?: AbortSignal
	): Promise<IncrementRowsOutputBody> {
		requireRowFilter(filter, 'incrementDatastoreRows');
		const body: IncrementRowsInputBody = { filter, column, amount };
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/rows/increment`, {
			body,
			signal
		});
	}

	/**
	 * Streams the datastore's rows as RFC 4180 CSV in id order — one header
	 * row plus one record per row — and resolves the file as text. The Accept
	 * header asks for text/csv; like the event-stream and icon URLs, a body
	 * that is not JSON does not travel through the JSON transport.
	 */
	exportDatastoreRows(
		datastoreId: string,
		options: { includeSystemColumns?: boolean } = {},
		signal?: AbortSignal
	): Promise<string> {
		return this.#transport.request('GET', `/datastores/${encodeURIComponent(datastoreId)}/rows/export`, {
			query: { includeSystemColumns: options.includeSystemColumns },
			accept: 'text/csv',
			signal
		});
	}

	/**
	 * Imports rows from a CSV file with a header row naming user columns, a
	 * JSON array of row objects, or NDJSON with one row object per line. The
	 * file posts as its own media type rather than base64-in-JSON. An array
	 * of row objects is sent as JSON; a string is sent as CSV unless `format`
	 * says otherwise. The server validates every record before writing any
	 * row: a file with a failed row imports nothing, and the report names
	 * each failure with its line number. Row contents stay in the request
	 * body — never in error messages — so a refused import cannot leak row
	 * values into logs.
	 *
	 * `upsertOn` names a unique column the file carries: each row then
	 * updates the row holding its value there, or is inserted when none
	 * does, and the report counts `updated` beside `inserted`. A re-run of
	 * the same file changes rows rather than repeating them.
	 *
	 * `async: true` answers before any row is written, with an import job
	 * to poll through {@link getDatastoreImport}; it is the only way to send
	 * a file over the synchronous 5 MiB limit.
	 */
	importDatastoreRows(
		datastoreId: string,
		file: string | readonly Record<string, unknown>[],
		options: DatastoreImportOptions & { async: true }
	): Promise<DatastoreImportJobResource>;
	importDatastoreRows(
		datastoreId: string,
		file: string | readonly Record<string, unknown>[],
		options?: AbortSignal | (DatastoreImportOptions & { async?: false })
	): Promise<CSVImportReport>;
	importDatastoreRows(
		datastoreId: string,
		file: string | readonly Record<string, unknown>[],
		options: AbortSignal | DatastoreImportOptions = {}
	): Promise<CSVImportReport | DatastoreImportJobResource> {
		// The third argument was the signal alone before upsertOn existed, and
		// still may be.
		const { upsertOn, format, timezone, async, signal } = isAbortSignal(options)
			? { upsertOn: undefined, format: undefined, timezone: undefined, async: undefined, signal: options }
			: options;
		const structured = typeof file !== 'string';
		const chosen = format ?? (structured ? 'json' : 'csv');
		if (structured && chosen === 'csv') {
			// Rows as objects have no CSV spelling the server would agree with
			// (quoting, nulls, documents), so the mismatch is refused here
			// rather than guessed at.
			return Promise.reject(new TypeError('importDatastoreRows: an array of row objects is sent as json or ndjson, not csv'));
		}
		const body = !structured
			? file
			: chosen === 'ndjson'
				? file.map((row) => JSON.stringify(row)).join('\n') + '\n'
				: JSON.stringify(file);
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/rows/import`, {
			body,
			contentType: importMediaTypes[chosen],
			query: { upsertOn, timezone, async: async || undefined },
			signal
		});
	}

	/**
	 * Reads an asynchronous import's job: `state` is `queued` or `running`
	 * while it is pending, `succeeded` once every row is written, and
	 * `failed` when none was — with the same per-row report in `failed` a
	 * synchronous import would have answered with. Needs the
	 * `datastore:write` scope an import needs.
	 */
	getDatastoreImport(datastoreId: string, jobId: string, signal?: AbortSignal): Promise<DatastoreImportJobResource> {
		return this.#transport.request(
			'GET',
			`/datastores/${encodeURIComponent(datastoreId)}/rows/import/${encodeURIComponent(jobId)}`,
			{ signal }
		);
	}

	/**
	 * Uploads a file into one row's `file` cell, replacing (and deleting) any
	 * file it held, and resolves the row with the cell's new metadata. The
	 * bytes post as they are, never base64-in-JSON. `name` is the file's
	 * download name; `contentType` is only a claim: the server decides the
	 * type from the bytes and takes the claim only where they cannot tell (a
	 * CSV, a .docx). A file over the server's per-file limit is refused with
	 * 413, a type the column does not accept with 415, and a server without
	 * binary storage answers 503. Needs `datastore:write`.
	 */
	uploadDatastoreFile(
		datastoreId: string,
		rowId: number,
		column: string,
		file: Blob | ArrayBuffer | ArrayBufferView,
		options: { name?: string; contentType?: string; signal?: AbortSignal } = {}
	): Promise<GetDatastoreRow200> {
		return this.#transport.request('PUT', datastoreFilePath(datastoreId, rowId, column), {
			body: file,
			contentType: options.contentType || (file instanceof Blob && file.type) || 'application/octet-stream',
			query: { name: options.name },
			signal: options.signal
		});
	}

	/**
	 * Downloads the file a row's `file` cell holds, as a Blob. The cell's
	 * metadata (name, size, type, SHA-256) is on the row itself; a cell that
	 * holds no file is refused with 404. Needs `datastore:read`.
	 */
	downloadDatastoreFile(datastoreId: string, rowId: number, column: string, signal?: AbortSignal): Promise<Blob> {
		return this.#transport.request('GET', datastoreFilePath(datastoreId, rowId, column), {
			accept: '*/*',
			blob: true,
			signal
		});
	}

	/**
	 * Empties a row's `file` cell and deletes its file, resolving the row. A
	 * cell that is already empty stays empty. Needs `datastore:write`.
	 */
	clearDatastoreFile(datastoreId: string, rowId: number, column: string, signal?: AbortSignal): Promise<GetDatastoreRow200> {
		return this.#transport.request('DELETE', datastoreFilePath(datastoreId, rowId, column), { signal });
	}

	/**
	 * Pages a datastore's rows to exhaustion in id order, yielding one row
	 * at a time. `TRow` is the host's declared schema when it has one — see
	 * {@link DatastoreRow} — and the permissive record otherwise.
	 */
	async *iterateDatastoreRows<TRow extends DatastoreRow = DatastoreRow>(
		datastoreId: string,
		query: WithFilterObject<ListDatastoreRowsParams> = {},
		signal?: AbortSignal
	): AsyncGenerator<TRow, void, void> {
		const { cursor: _, ...rest } = query;
		yield* paginateCursor<TRow>((cursor) =>
			this.listDatastoreRows(datastoreId, { ...rest, cursor }, signal).then((page) => ({
				items: (page.items ?? []) as TRow[],
				nextCursor: page.nextCursor
			}))
		);
	}

	/**
	 * Pages executions to exhaustion through the same {@link paginateCursor}
	 * helper as the row iterator, so the two cursor surfaces cannot drift.
	 */
	async *iterateExecutions(
		query: ExecutionListQuery = {},
		signal?: AbortSignal
	): AsyncGenerator<ExecutionSummary, void, void> {
		const { cursor: _, ...rest } = query;
		yield* paginateCursor<ExecutionSummary>((cursor) =>
			this.listExecutions({ ...rest, cursor }, signal).then((page) => ({
				items: page.items,
				nextCursor: page.nextCursor
			}))
		);
	}

	/**
	 * Writes one row and reads it back. Values are keyed by column name.
	 *
	 * With an `idempotencyKey`, a retry that carries the same key and the
	 * same values is answered with the first row — same id, same `Location` —
	 * instead of inserting a second one. See {@link IdempotentWriteOptions}.
	 */
	// Async so a refused key rejects rather than throwing synchronously.
	async insertDatastoreRow(
		datastoreId: string,
		values: InsertRowInputBody['values'],
		options?: AbortSignal | IdempotentWriteOptions
	): Promise<InsertDatastoreRow201> {
		const { signal, headers } = idempotentWrite(options, 'insertDatastoreRow');
		return this.#transport.request('POST', `/datastores/${encodeURIComponent(datastoreId)}/rows`, {
			body: { values },
			signal,
			headers
		});
	}

	// --- Embedding -----------------------------------------------------------

	/**
	 * Mints a short-lived session for one host origin, scoped to one
	 * workflow, one datastore, or one workspace folder (`workspace`).
	 *
	 * This is a backend call because it uses the host's own credentials. The
	 * resulting token is what the browser receives — never the API key.
	 */
	// Async so a validation failure rejects rather than throwing
	// synchronously: a caller awaits this, and a sync throw would escape their
	// .catch() and surface as an unhandled error instead.
	async createEmbedSession(request: EmbedSessionRequest, signal?: AbortSignal): Promise<EmbedSessionResource> {
		const subjects = [request.workflowId, request.datastoreId, request.workspace].filter(Boolean).length;
		if (subjects !== 1) {
			throw new Error('createEmbedSession needs exactly one of workflowId, datastoreId and workspace');
		}
		if (request.workspace && (!request.workspace.key || !request.workspace.value)) {
			throw new Error('createEmbedSession workspace needs a metadata key and a non-empty value');
		}
		if (!request.origin) throw new Error('createEmbedSession needs the exact origin that will frame the editor');
		if (!request.scopes?.length) throw new Error('createEmbedSession needs at least one scope');
		return this.#transport.request('POST', '/embed-sessions', { body: request, signal });
	}
}

/**
 * Shared configuration for every tenant client a host builds.
 *
 * One key per tenant: the server issues tenant-scoped keys and offers no
 * impersonation, so a host holds one `kfa1_…` key per customer and builds one
 * client per key. The per-tenant key itself is supplied later, to the
 * function {@link tenantClientFactory} returns.
 */
export interface TenantClientPoolOptions {
	/** Absolute base URL of the KilasFlow deployment, shared by every tenant. */
	baseUrl: string;
	/**
	 * Headers sent for every tenant — a gateway header, a `User-Agent`,
	 * tracing. Never an `Authorization` value: a shared credential here would
	 * be sent for the wrong tenant, which is the exact leak this factory
	 * exists to prevent.
	 */
	headers?: Record<string, string>;
	/** Injected for tests, or to add tracing/retries around the SDK. */
	fetch?: typeof globalThis.fetch;
	/** Aborts a request that takes too long. Defaults to 30 seconds. */
	timeoutMs?: number;
}

/**
 * Builds one fixed-credential client per tenant.
 *
 * The returned function takes a tenant's API key and returns a client that
 * sends only that key. The credential is fixed for the client's lifetime:
 * there is no setter, no refresh callback, and the constructor copies the
 * headers it is given, so holding one long-lived client and swapping its key
 * between requests — the bug that leaks one customer's data to another — is
 * not representable. Build a client per request, or cache one client per
 * tenant id; never mutate.
 *
 * Rotation is the boring answer on purpose: mint the new key, build a new
 * client with it, direct new work at the new client. In-flight requests on
 * the old client finish or fail on their own — a request authorized when it
 * started and revoked before it finished fails with a 401 the caller already
 * handles — and no callback invites a host to hold one client across the
 * rotation.
 */
export function tenantClientFactory(shared: TenantClientPoolOptions): (tenantApiKey: string) => KilasFlowClient {
	if (shared.headers?.Authorization !== undefined) {
		throw new Error('tenantClientFactory shared headers must not carry Authorization: the credential comes per tenant, not per pool');
	}
	return (tenantApiKey: string) => new KilasFlowClient({ ...shared, apiKey: tenantApiKey });
}
