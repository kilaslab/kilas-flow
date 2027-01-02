/**
 * Browser-side KilasFlow integration.
 *
 * Nothing here needs or accepts a privileged API key. A host's backend mints a
 * session with `./server` and passes only the resulting token to the page, so
 * a browser bundle built from this module cannot carry server credentials even
 * by mistake — there is no import path from here to the server client.
 */

/** What `createEmbedSession` returned, as the browser receives it. */
export interface EmbedSessionHandle {
	token: string;
	embedUrl: string;
	expiresAt: string;
	scopes: string[];
	/** The one origin this token may be used from: this page's own origin. */
	origin: string;
	branding?: Record<string, unknown>;
	/**
	 * The one datastore a datastore-scoped session may touch. Present only
	 * on such sessions, which open the data table grid (`mountDatastore`)
	 * and never the workflow editor.
	 */
	datastoreId?: string;
	/**
	 * The host metadata folder a workspace session may list, read, create
	 * and duplicate workflows in. Present only on such sessions, which open
	 * no frame: the page calls the API with the token itself, and opens a
	 * workflow in the editor with a workflow session minted for it.
	 */
	workspace?: { key: string; value: string };
	/** True when every run this session starts is a test run. */
	testRuns?: boolean;
}

/**
 * The postMessage protocol this SDK speaks with the embedded editor.
 *
 * Version 2 is everything version 1 was — the `embed-ready` handshake, one
 * `embed-session` reply, editor events — plus a token refresh that swaps the
 * session without reloading the frame (`setSession`, with `expiresAt` warned
 * about by a `session-expiring` event sixty seconds ahead), the
 * `unauthorized`, `dirty-changed` and `error` events, a typed
 * `workflow-published`, and the `save` / `run` / `focusNode` commands. The
 * frame announces its own version with `embed-ready`; commands are refused
 * up front when the frame did not announce at least 2, rather than leaving a
 * promise that nothing will ever answer.
 *
 * The run trace (`MountOptions.executionId`), the run list
 * (`mountExecutions`) and its `execution-selected` event did not change the
 * version: they are new frames and a new event on the same handshake, and a
 * host that does not know the event receives it through `onEvent` like any
 * other and can ignore it. Those frames answer every command with
 * `code: 'unavailable'` rather than leaving it pending.
 *
 * The data table grid (`mountDatastore`) did not change it either: the same
 * handshake carries `datastoreId` where the editor's carries `workflowId`,
 * and its one command, `refresh`, uses the same `command` /
 * `command-result` pair.
 */
export const EMBED_PROTOCOL_VERSION = 2;

export interface MountOptions {
	/** Element the iframe is appended to. */
	container: HTMLElement;
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/** The session minted by the host's backend. */
	session: EmbedSessionHandle;
	/** Workflow to open. Defaults to the one the session was minted for. */
	workflowId?: string;
	/**
	 * Opens a read-only trace of this past run of the workflow instead of the
	 * editor: its status, trigger and timing, the graph it ran with the run
	 * drawn over it, and each node's input and output. A run of another
	 * workflow or tenant is refused by the server and the frame shows a
	 * not-found card (and emits `error` with `code: 'not-found'`).
	 */
	executionId?: string;
	/**
	 * Language tag for the editor's chrome, e.g. `'id'`.
	 *
	 * The editor validates it against the catalog list it ships and ignores a
	 * tag it does not carry — an unknown locale is never an error, because the
	 * host's language is a preference rather than an authorization. When it is
	 * given, it also outranks any language the reader previously chose on the
	 * editor's own origin: the host decides how its page reads.
	 */
	locale?: string;
	title?: string;
	className?: string;
	/**
	 * Lets links in the editor and in its chat open in a tab of their own, which is not
	 * sandboxed. Without it the browser drops them and nothing opens. Off by
	 * default, so an update of this package never lets the frame open windows
	 * on your page that it could not open before. Either way the frame cannot
	 * navigate your page.
	 */
	allowPopups?: boolean;
	/** Called for every message the editor sends back. */
	onEvent?: (event: EditorEvent) => void;
	/** Called when the editor could not be mounted or the handshake failed. */
	onError?: (error: Error) => void;
	/** How long to wait for the editor to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
	/**
	 * How long a command (`save`, `focusNode`) may go unanswered before its
	 * promise rejects. Default 15s.
	 *
	 * `run` is the exception: it resolves at the run's terminal state, which
	 * is however long the workflow takes, so it is never timed out unless a
	 * value is given here — watch `execution-started` / `execution-finished`
	 * for progress instead.
	 */
	commandTimeoutMs?: number;
}

/** Messages the embedded editor sends to its host. */
export type EditorEvent =
	| { type: 'ready'; workflowId: string; /** The frame's protocol version; 1 when the frame did not say. */ protocol: number }
	| { type: 'workflow-saved'; workflowId: string; revision: number }
	/** A revision was pinned as the one production traffic runs. */
	| { type: 'workflow-published'; workflowId: string; versionId: string; revision: number }
	| { type: 'execution-started'; workflowId: string; executionId: string }
	| { type: 'execution-finished'; workflowId: string; executionId: string; status: string }
	/** The canvas gained or lost unsaved edits (`dirty` is the new state). */
	| { type: 'dirty-changed'; workflowId: string; dirty: boolean }
	/**
	 * The session token is sixty seconds from expiring (or already past it).
	 * Mint a fresh session and hand it over with `setSession` — the editor is
	 * not reloaded and the user's work survives.
	 */
	| { type: 'session-expiring'; workflowId: string; expiresAt: string }
	/**
	 * The server refused the token outright. Nothing this frame can do will
	 * recover it: mint a new session and `setSession` it, or unmount.
	 */
	| { type: 'unauthorized'; workflowId: string }
	/**
	 * The reader opened a run in the embedded run list (`mountExecutions`).
	 * The frame shows its trace too; a host that shows runs elsewhere reads
	 * the id here.
	 */
	| { type: 'execution-selected'; workflowId: string; executionId: string }
	/**
	 * Something the editor tried failed; `code` names the family.
	 * `session-refused` says that the frame could not use the session given to
	 * `setSession`, and goes on with the one it has.
	 */
	| { type: 'error'; workflowId: string; code: string; message?: string };

/** A command the host sent was refused; `code` names the refusal. */
export type CommandFailure = { ok: false; code: string; message?: string; dirty?: boolean };

export type SaveResult = { ok: true; saved: boolean; dirty: boolean; revision?: number } | CommandFailure;

export type RunResult = { ok: true; executionId: string | null; status?: string } | CommandFailure;

export type FocusResult = { ok: true } | CommandFailure;

export interface MountedEditor {
	iframe: HTMLIFrameElement;
	/**
	 * Swaps the session's token without reloading the editor.
	 *
	 * For a host that listened to `session-expiring` (or `unauthorized`): mint
	 * the replacement on the backend and hand it over. The frame re-attaches
	 * the token in place — the canvas, the selection and the viewport survive,
	 * and nothing the user was doing is interrupted.
	 */
	setSession(session: EmbedSessionHandle): void;
	/**
	 * Saves the canvas. Resolves when the save has settled: `saved` is false
	 * when there was nothing to save, `ok: false` when the save was refused
	 * (`code: 'conflict'` names a newer server revision).
	 */
	save(): Promise<SaveResult>;
	/**
	 * Runs the workflow exactly as the editor's own Execute button does
	 * (saving first when the canvas is dirty). Resolves at the run's terminal
	 * state with the execution id — which is null when the workflow is a chat
	 * graph and the frame opened the chat panel instead. It starts nothing and
	 * answers `ok: false` while another run goes on or the user looks at an
	 * earlier version (`code: 'not-ready'`), and in a session minted with
	 * `branding.hideRun` (`code: 'unavailable'`).
	 */
	run(): Promise<RunResult>;
	/** Selects a node and opens its inspector; refuses an id not on the canvas. */
	focusNode(nodeId: string): Promise<FocusResult>;
	/** Removes the iframe and every listener and timer it installed. */
	unmount(): void;
}

const MESSAGE_PREFIX = 'kilasflow:';
const DEFAULT_COMMAND_TIMEOUT_MS = 15_000;

/**
 * Mounts the embedded editor in an iframe and performs the session handshake.
 *
 * The editor announces itself, and only then is the token sent — to the
 * editor's exact origin, never `'*'`. Every message received is checked
 * against `event.origin` before it is read.
 *
 * With `executionId` the same frame opens a read-only trace of that past run
 * instead of the editor. The handshake and the events are the same; the
 * commands are answered with `code: 'unavailable'`, because a trace has no
 * canvas to save, run or focus.
 */
export function mountWorkflowEditor(options: MountOptions): MountedEditor {
	const workflowId = resolveWorkflow('mountWorkflowEditor', options);
	const frame = mountFrame<EditorEvent>('mountWorkflowEditor', options, {
		subject: { key: 'workflowId', id: workflowId },
		path:
			`/embed/${encodeURIComponent(workflowId)}` + (options.executionId ? `?execution=${encodeURIComponent(options.executionId)}` : ''),
		defaultTitle: 'Workflow editor',
		noun: 'editor'
	});
	return {
		iframe: frame.iframe,
		setSession: frame.setSession,
		save() {
			return frame.sendCommand<SaveResult>('save');
		},
		run() {
			// No default timeout: a run resolves at its terminal state, which
			// is however long the workflow takes. The frame always replies.
			// Zero says so: undefined would mean the default of the others.
			return frame.sendCommand<RunResult>('run', {}, options.commandTimeoutMs ?? 0);
		},
		focusNode(nodeId: string) {
			return frame.sendCommand<FocusResult>('focusNode', { nodeId });
		},
		unmount: frame.unmount
	};
}

/**
 * The filters an embedded run list opens with. The reader can change them in
 * the frame afterwards; a value the frame does not know is ignored rather
 * than sent, so a misspelt filter opens the unfiltered list.
 */
export interface ExecutionListFilters {
	/** One of `queued`, `running`, `cancelling`, `waiting`, `succeeded`, `failed`, `cancelled`. */
	status?: string;
	/** One of `manual`, `webhook`, `schedule`, `poll`, `queue`, `hostEvent`, `tool`, `subworkflow`. */
	trigger?: string;
}

/** What `mountExecutions` takes: the editor's mount options without the commands, plus the list's opening filters. */
export interface MountExecutionsOptions {
	/** Element the iframe is appended to. */
	container: HTMLElement;
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/** The session minted by the host's backend; it needs `workflow:read` (or a scope that carries it). */
	session: EmbedSessionHandle;
	/** Workflow whose runs to list. Defaults to the one the session was minted for. */
	workflowId?: string;
	/** Language tag for the list's chrome, with the same rules as `MountOptions.locale`. */
	locale?: string;
	title?: string;
	className?: string;
	/**
	 * Lets links in a run open in a tab of their own, which is not
	 * sandboxed. Without it the browser drops them and nothing opens. Off by
	 * default, so an update of this package never lets the frame open windows
	 * on your page that it could not open before. Either way the frame cannot
	 * navigate your page.
	 */
	allowPopups?: boolean;
	/** The status and trigger the list opens filtered by. */
	filters?: ExecutionListFilters;
	/**
	 * Called for every message the frame sends back: `ready`,
	 * `execution-selected` when the reader opens a run, and the session
	 * events (`session-expiring`, `unauthorized`, `error`).
	 */
	onEvent?: (event: EditorEvent) => void;
	/** Called when the frame could not be mounted or the handshake failed. */
	onError?: (error: Error) => void;
	/** How long to wait for the frame to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
}

/** The mounted run list: no commands, because the list and its traces change nothing. */
export interface MountedExecutions {
	iframe: HTMLIFrameElement;
	/** Swaps the session's token without reloading the list, exactly as `MountedEditor.setSession` does. */
	setSession(session: EmbedSessionHandle): void;
	/** Removes the iframe and every listener and timer it installed. */
	unmount(): void;
}

/**
 * Mounts the session workflow's run history in an iframe.
 *
 * The frame lists the workflow's runs newest first — status, trigger, start
 * time and duration — with status and trigger filters and "Load more" paging
 * by the server's cursor. Choosing a run opens its read-only trace in the
 * same frame and emits `execution-selected { executionId }`, so a host that
 * would rather show the run itself has the id at once. The handshake, the
 * branding and the token refresh are the editor's: one session can mount
 * both.
 */
export function mountExecutions(options: MountExecutionsOptions): MountedExecutions {
	const query = new URLSearchParams();
	if (options.filters?.status) query.set('status', options.filters.status);
	if (options.filters?.trigger) query.set('trigger', options.filters.trigger);
	const search = query.toString();
	const workflowId = resolveWorkflow('mountExecutions', options);
	const frame = mountFrame<EditorEvent>('mountExecutions', options, {
		subject: { key: 'workflowId', id: workflowId },
		path: `/embed/${encodeURIComponent(workflowId)}/executions` + (search ? `?${search}` : ''),
		defaultTitle: 'Workflow runs',
		noun: 'editor'
	});
	return { iframe: frame.iframe, setSession: frame.setSession, unmount: frame.unmount };
}

/** How a row change in the embedded grid came about. */
export type DatastoreRowsChange = 'inserted' | 'updated' | 'deleted' | 'imported';

/**
 * Messages the embedded data table grid sends to its host.
 *
 * Every event names the grid's table as `datastoreId`, the way the editor's
 * events name their workflow, so one handler can serve several grids.
 *
 * - `rows-changed`: the reader changed rows from the grid and the server
 *   accepted it. `change` is `updated` (a cell edit, count 1), `inserted` (a
 *   new row, count 1), `deleted` (the selected rows, count = how many) or
 *   `imported` (a CSV file, count = rows inserted). A host that mirrors the
 *   table can refetch on it.
 * - `session-expiring`: the token is sixty seconds from expiring; mint a fresh
 *   session and `setSession` it.
 * - `unauthorized`: the server refused the token outright; mint a new session
 *   and `setSession` it, or unmount.
 * - `error`: something the grid tried failed. `code` is `not-found` (the table
 *   is gone), `load-failed` (the definition or the rows could not be read),
 *   `write-failed` (a cell edit, a new row, a delete or an import was
 *   refused) or `session-refused` (the frame could not use the session given
 *   to `setSession`). The grid shows the first three itself; this is for the
 *   host's logs.
 */
export type DatastoreEvent =
	| { type: 'ready'; datastoreId: string; protocol: number }
	| { type: 'rows-changed'; datastoreId: string; change: DatastoreRowsChange; count: number }
	| { type: 'session-expiring'; datastoreId: string; expiresAt: string }
	| { type: 'unauthorized'; datastoreId: string }
	| { type: 'error'; datastoreId: string; code: string; message?: string };

/** What `refresh()` answers. */
export type RefreshResult = { ok: true } | CommandFailure;

/** What `mountDatastore` takes. */
export interface MountDatastoreOptions {
	/** Element the iframe is appended to. */
	container: HTMLElement;
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/**
	 * A datastore session minted by the host's backend: `datastore:read` for a
	 * read-only grid, `datastore:write` to edit cells, add and delete rows and
	 * import CSV. A workflow or workspace session is refused.
	 */
	session: EmbedSessionHandle;
	/**
	 * The table to open. Defaults to the session's own `datastoreId`; naming
	 * another is refused here, because the server would refuse every request.
	 */
	datastoreId?: string;
	/** Language tag for the grid's chrome, with the same rules as `MountOptions.locale`. */
	locale?: string;
	title?: string;
	className?: string;
	/**
	 * Lets links in the grid open in a tab of their own, which is not
	 * sandboxed. Without it the browser drops them and nothing opens. Off by
	 * default, so an update of this package never lets the frame open windows
	 * on your page that it could not open before. Either way the frame cannot
	 * navigate your page.
	 */
	allowPopups?: boolean;
	/** Called for every message the grid sends back. */
	onEvent?: (event: DatastoreEvent) => void;
	/** Called when the frame could not be mounted or the handshake failed. */
	onError?: (error: Error) => void;
	/** How long to wait for the frame to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
	/** How long `refresh()` may go unanswered before its promise rejects. Default 15s. */
	commandTimeoutMs?: number;
}

/** The mounted data table grid. */
export interface MountedDatastore {
	iframe: HTMLIFrameElement;
	/**
	 * Swaps the session's token without reloading the grid, exactly as
	 * `MountedEditor.setSession` does. A session for another table is refused.
	 */
	setSession(session: EmbedSessionHandle): void;
	/**
	 * Rereads the table's columns and its first page of rows, keeping the
	 * reader's filters and sort. For a host that changed rows through the API
	 * and wants the grid to show it.
	 */
	refresh(): Promise<RefreshResult>;
	/** Removes the iframe and every listener and timer it installed. */
	unmount(): void;
}

/**
 * Mounts one data table as a grid in an iframe (FEAT-9ep5pw).
 *
 * The grid shows the table's columns with their types, pages rows by the
 * server's cursor, filters them by conditions on the columns (all or any of
 * them) and sorts by a column, and exports the rows as CSV. A session with
 * `datastore:write` also edits cells inline, adds and deletes rows and imports
 * CSV; with `datastore:read` alone the grid is read-only. Column changes are
 * never offered: no embed session may change a table's schema.
 *
 * The handshake, the branding (name, logo, accent, theme, font, radius), the
 * token refresh and the `session-expiring` / `unauthorized` events are the
 * editor's. The frame's sandbox adds `allow-downloads`, because the CSV
 * export is a download.
 */
export function mountDatastore(options: MountDatastoreOptions): MountedDatastore {
	const caller = 'mountDatastore';
	requireMountBasics(caller, options);
	const { session } = options;
	if (session.workspace) {
		throw new Error(
			`${caller} cannot open a grid with a workspace session for ${session.workspace.key}=${session.workspace.value}: ` +
				'mint a datastore session for the table to open'
		);
	}
	const sessionDatastore = datastoreIdFrom(session);
	if (!sessionDatastore) {
		throw new Error(`${caller} needs a datastore session: mint one with datastoreId and datastore:read or datastore:write`);
	}
	if (options.datastoreId && options.datastoreId !== sessionDatastore) {
		throw new Error(`${caller} cannot open datastore ${options.datastoreId} with a session for datastore ${sessionDatastore}`);
	}
	const datastoreId = sessionDatastore;
	const frame = mountFrame<DatastoreEvent>(caller, options, {
		subject: { key: 'datastoreId', id: datastoreId },
		path: `/embed/datastores/${encodeURIComponent(datastoreId)}`,
		defaultTitle: 'Data table',
		noun: 'data table grid',
		// The CSV export saves a file; without this a sandboxed frame's
		// download is silently dropped by the browser.
		sandbox: 'allow-scripts allow-same-origin allow-forms allow-downloads'
	});
	return {
		iframe: frame.iframe,
		setSession: frame.setSession,
		refresh() {
			return frame.sendCommand<RefreshResult>('refresh');
		},
		unmount: frame.unmount
	};
}

/** Which subject a frame is open on, under the name the protocol messages carry it by. */
interface FrameSubject {
	key: 'workflowId' | 'datastoreId';
	id: string;
}

/** What `mountFrame` needs from each mount: what it is open on, where it lives and what it is called. */
interface FrameSurface {
	subject: FrameSubject;
	/** The frame's path and query on the deployment's origin. */
	path: string;
	/** The iframe's accessible title when the host gives none. */
	defaultTitle: string;
	/** What the frame is, as the SDK's own errors name it. */
	noun: string;
	/** The iframe's sandbox; the editor's when absent. */
	sandbox?: string;
}

interface FrameOptions<E> {
	container: HTMLElement;
	baseUrl: string;
	session: EmbedSessionHandle;
	locale?: string;
	title?: string;
	className?: string;
	allowPopups?: boolean;
	onEvent?: (event: E) => void;
	onError?: (error: Error) => void;
	handshakeTimeoutMs?: number;
	commandTimeoutMs?: number;
}

interface MountedFrame {
	iframe: HTMLIFrameElement;
	setSession(session: EmbedSessionHandle): void;
	sendCommand<T>(command: string, args?: Record<string, unknown>, timeoutMs?: number): Promise<T>;
	unmount(): void;
}

const EDITOR_SANDBOX = 'allow-scripts allow-same-origin allow-forms';
/**
 * What `allowPopups` adds. Both, since a tab that inherits the frame's sandbox
 * is a broken page: without storage or sign-in of its own where the site needs
 * more than the frame was given.
 */
const POPUPS_SANDBOX = 'allow-popups allow-popups-to-escape-sandbox';

/** The checks every mount makes before it looks at anything else. */
function requireMountBasics(caller: string, options: { container: HTMLElement; session: EmbedSessionHandle }): void {
	if (!options.container) throw new Error(`${caller} needs a container element`);
	if (!options.session?.token) throw new Error(`${caller} needs an embed session token`);
}

/**
 * The workflow an editor or run-list mount opens, or a thrown error naming
 * why the session cannot open one.
 */
function resolveWorkflow(caller: string, options: { container: HTMLElement; session: EmbedSessionHandle; workflowId?: string }): string {
	requireMountBasics(caller, options);
	const { session } = options;

	// A workspace session reads the folder's workflows but cannot load the
	// editor's catalogues or save, so a frame given one — even with a
	// workflowId from its folder — would open half-loaded and refuse every
	// edit. Refused here, before an iframe exists, whatever else was passed.
	if (session.workspace) {
		throw new Error(
			`${caller} cannot open a frame with a workspace session for ${session.workspace.key}=${session.workspace.value}: ` +
				'mint a workflow session for the workflow to open'
		);
	}

	// A datastore session opens the data table grid and nothing else: the
	// server refuses it every workflow route, so a frame given one — even
	// with a workflowId — would mount an editor this very token is refused
	// on, then hang until the handshake timer fires. Say so outright.
	if (isDatastoreSession(session)) {
		throw new Error(
			`${caller} cannot open the workflow editor with a datastore-scoped session` +
				(session.datastoreId ? ` for datastore ${session.datastoreId}` : '') +
				': mint a workflow session instead, or open the table with mountDatastore'
		);
	}

	const workflowId = options.workflowId ?? workflowIdFrom(session);
	if (!workflowId) throw new Error(`${caller} could not determine the workflow to open`);
	return workflowId;
}

/**
 * The iframe, the handshake and the message channel every embedded surface
 * shares: the editor, the run list and the data table grid differ only in
 * the subject they are open on, the path they load and the commands they
 * expose. `caller` names the public function in every error, so a host reads
 * the name it called.
 */
function mountFrame<E>(caller: string, options: FrameOptions<E>, surface: FrameSurface): MountedFrame {
	const { container } = options;
	const { subject, noun } = surface;
	/**
	 * The newest session the frame was handed: the mount's, then each
	 * `setSession`. A frame that announces itself again (it reloaded) is sent
	 * this one, never the mount's token, which may have expired since.
	 */
	let session = options.session;
	const editorOrigin = new URL(options.baseUrl).origin;

	const iframe = document.createElement('iframe');
	iframe.src = `${editorOrigin}${surface.path}`;
	iframe.title = options.title ?? surface.defaultTitle;
	if (options.className) iframe.className = options.className;
	iframe.style.border = iframe.style.border || '0';
	iframe.style.width = iframe.style.width || '100%';
	iframe.style.height = iframe.style.height || '100%';
	// The editor needs scripts and same-origin access to its own API; it is
	// denied top-level navigation, so a compromised frame cannot navigate the
	// host page away, and popups unless the host allows them.
	const sandbox = surface.sandbox ?? EDITOR_SANDBOX;
	iframe.setAttribute('sandbox', options.allowPopups ? `${sandbox} ${POPUPS_SANDBOX}` : sandbox);
	// A frame of another origin has no clipboard unless its page hands it on:
	// steps could be neither copied nor pasted, nor a webhook address copied.
	// The browser still asks the reader before it lets the editor read.
	iframe.setAttribute('allow', 'clipboard-read; clipboard-write');
	iframe.setAttribute('referrerpolicy', 'origin');

	let settled = false;
	let handshakeTimer: ReturnType<typeof setTimeout> | undefined;
	/** The frame's protocol version, learned from its `embed-ready` announcement. */
	let frameProtocol = 1;
	/** Commands awaiting a reply, by request id. */
	const pending = new Map<
		string,
		{ resolve: (value: never) => void; reject: (error: Error) => void; timer?: ReturnType<typeof setTimeout> }
	>();
	let commandSequence = 0;

	function postSessionMessage(session: EmbedSessionHandle): void {
		iframe.contentWindow?.postMessage(
			{
				type: 'kilasflow:embed-session',
				protocol: EMBED_PROTOCOL_VERSION,
				token: session.token,
				[subject.key]: subject.id,
				scopes: session.scopes,
				expiresAt: session.expiresAt,
				branding: session.branding ?? {},
				locale: options.locale,
				...(session.testRuns ? { testRuns: true } : {})
			},
			// Explicit target origin. '*' would hand the token to whatever
			// document happened to occupy the frame.
			editorOrigin
		);
	}

	function failPending(error: Error): void {
		for (const entry of pending.values()) {
			if (entry.timer) clearTimeout(entry.timer);
			entry.reject(error);
		}
		pending.clear();
	}

	function sendCommand<T>(
		command: string,
		args: Record<string, unknown> = {},
		timeoutMs: number | undefined = options.commandTimeoutMs ?? DEFAULT_COMMAND_TIMEOUT_MS
	): Promise<T> {
		if (!settled) return Promise.reject(new Error(`The ${noun} is not ready yet; wait for the ready event before calling ${command}().`));
		if (frameProtocol < EMBED_PROTOCOL_VERSION) {
			return Promise.reject(new Error(`The embedded ${noun} speaks postMessage protocol ${frameProtocol}, which carries no commands.`));
		}
		const requestId = `cmd-${++commandSequence}`;
		return new Promise<T>((resolve, reject) => {
			const entry = { resolve: resolve as (value: never) => void, reject, timer: undefined as ReturnType<typeof setTimeout> | undefined };
			if (timeoutMs !== undefined && timeoutMs > 0) {
				entry.timer = setTimeout(() => {
					pending.delete(requestId);
					reject(new Error(`The ${noun} did not answer the ${command} command within ${timeoutMs}ms.`));
				}, timeoutMs);
			}
			pending.set(requestId, entry);
			iframe.contentWindow?.postMessage({ type: 'kilasflow:command', protocol: EMBED_PROTOCOL_VERSION, requestId, command, ...args }, editorOrigin);
		});
	}

	function onMessage(event: MessageEvent) {
		// Origin first, before the payload is inspected at all.
		if (event.origin !== editorOrigin) return;
		if (event.source !== iframe.contentWindow) return;

		const data = event.data as Record<string, unknown> | null;
		const type = typeof data?.type === 'string' ? data.type : '';
		if (!type.startsWith(MESSAGE_PREFIX)) return;
		const name = type.slice(MESSAGE_PREFIX.length);

		if (name === 'embed-ready') {
			settled = true;
			frameProtocol = typeof data?.protocol === 'number' ? data.protocol : 1;
			if (handshakeTimer) clearTimeout(handshakeTimer);
			postSessionMessage(session);
			options.onEvent?.({ type: 'ready', [subject.key]: subject.id, protocol: frameProtocol } as E);
			return;
		}

		if (name === 'command-result') {
			// Protocol plumbing, not a host event: routed to the promise it
			// answers, and never forwarded to onEvent.
			const requestId = typeof data?.requestId === 'string' ? data.requestId : '';
			const entry = pending.get(requestId);
			if (!entry) return;
			pending.delete(requestId);
			if (entry.timer) clearTimeout(entry.timer);
			const { requestId: _requestId, type: _type, protocol: _protocol, ...result } = data as Record<string, unknown>;
			(entry.resolve as (value: unknown) => void)(result);
			return;
		}

		options.onEvent?.({ ...(data as object), type: name } as E);
	}

	window.addEventListener('message', onMessage);
	container.appendChild(iframe);

	handshakeTimer = setTimeout(() => {
		if (settled) return;
		options.onError?.(new Error(`The KilasFlow ${noun} did not complete its session handshake.`));
	}, options.handshakeTimeoutMs ?? 15_000);

	return {
		iframe,
		setSession(next: EmbedSessionHandle) {
			if (!next?.token) throw new Error('setSession needs a session with a token');
			if (!settled) throw new Error(`setSession cannot run before the ${noun} has completed its handshake.`);
			// The frame is open on one subject; a token minted for another
			// would be refused by the frame's own check, so say so here where
			// the mistake was made.
			if (subject.key === 'workflowId') {
				// The mount refused these two before an iframe existed; a swap
				// to one is the same mistake. The SDK names the frame's own
				// workflow on every session message, so without this check a
				// datastore or workspace token would be handed to the editor.
				if (isDatastoreSession(next)) {
					throw new Error(
						`setSession cannot swap the ${noun} on ${subject.id} to a datastore-scoped session` +
							(next.datastoreId ? ` for datastore ${next.datastoreId}` : '') +
							': mint a workflow session instead'
					);
				}
				if (next.workspace) {
					throw new Error(
						`setSession cannot swap the ${noun} on ${subject.id} to a workspace session for ${next.workspace.key}=${next.workspace.value}: ` +
							'mint a workflow session instead'
					);
				}
				const named = workflowIdFrom(next);
				if (named && named !== subject.id) {
					throw new Error(`setSession cannot swap to a session for workflow ${named} while the editor is open on ${subject.id}.`);
				}
			} else {
				const named = datastoreIdFrom(next);
				if (named !== subject.id) {
					throw new Error(
						`setSession cannot swap to ${named ? `a session for datastore ${named}` : 'a session that is not for a datastore'} ` +
							`while the grid is open on ${subject.id}.`
					);
				}
			}
			postSessionMessage(next);
			session = next;
		},
		sendCommand,
		unmount() {
			window.removeEventListener('message', onMessage);
			if (handshakeTimer) clearTimeout(handshakeTimer);
			failPending(new Error(`The ${noun} was unmounted before it answered.`));
			iframe.remove();
		}
	};
}

function workflowIdFrom(session: EmbedSessionHandle): string {
	// /embed/datastores/{id} is the data table grid, not a workflow named
	// "datastores".
	const match = /\/embed\/(?!datastores\/)([^/?#]+)/.exec(session.embedUrl ?? '');
	return match?.[1] ? decodeURIComponent(match[1]) : '';
}

/** The table a datastore session is for: its `datastoreId`, else its grid URL. */
function datastoreIdFrom(session: EmbedSessionHandle): string {
	if (session.datastoreId) return session.datastoreId;
	const match = /\/embed\/datastores\/([^/?#]+)/.exec(session.embedUrl ?? '');
	return match?.[1] ? decodeURIComponent(match[1]) : '';
}

function isDatastoreSession(session: EmbedSessionHandle): boolean {
	return (
		(session.scopes ?? []).some((scope) => scope === 'datastore:read' || scope === 'datastore:write') ||
		(session.datastoreId ?? '') !== ''
	);
}

/** One standardized execution event, as the live feed sends it. */
export interface ExecutionEvent {
	id: number;
	type: string;
	executionId: string;
	workflowId?: string;
	nodeId?: string;
	status?: string;
	sequence?: number;
	/** On `node.completed` and `node.failed`: which run of the node this is, from 0. The tries of one run have the same. */
	runIndex?: number;
	at: string;
	data?: unknown;
	/** The event had data that is not sent here. The run itself has it. */
	dataOmitted?: boolean;
}

export interface ExecutionEventOptions {
	baseUrl: string;
	executionId: string;
	onEvent: (event: ExecutionEvent) => void;
	onError?: (error: Event) => void;
	/** Called once the run reaches a terminal state and the stream closes. */
	onClose?: () => void;
	/**
	 * A stream ticket for an authenticated server, spent as `?ticket=`.
	 * `EventSource` cannot send an `Authorization` header, so the host
	 * backend mints one per execution with
	 * `KilasFlowClient.createStreamTicket` and hands the mint to the page —
	 * never the API key.
	 *
	 * A ticket is single-use and lives for seconds, and the mint must sit
	 * adjacent to the connect rather than at component setup. Pass a function
	 * and the SDK calls it before every connect — first and every reconnect
	 * — so a dropped stream reopens with a fresh ticket instead of replaying
	 * a spent one, which the server refuses with a 401. A fixed string is
	 * spent once and only suits a stream that never reconnects.
	 */
	ticket?: string | (() => Promise<string>);
}

const TERMINAL_EVENTS = ['execution.completed', 'execution.failed', 'execution.cancelled'];

const EXECUTION_EVENT_NAMES = [
	'execution.started',
	'execution.completed',
	'execution.failed',
	'execution.cancelled',
	'node.started',
	'node.output',
	'node.completed',
	'node.failed',
	'workflow.saved'
];

/**
 * Delay before reopening a dropped ticketed stream. The server advertises
 * `Retry: 2000` on the stream for native retries; the manual reconnect for a
 * ticketed stream waits the same, so a flap does not turn into a mint loop.
 */
const RECONNECT_DELAY_MS = 2000;

/**
 * Subscribes to an execution's live events.
 *
 * Without a ticket this is one `EventSource`: it reconnects and resends
 * `Last-Event-ID` on its own, so a dropped connection resumes rather than
 * replaying the run. The subscription closes itself on a terminal event,
 * because the server closes too and a client that kept reconnecting would
 * hammer a finished run.
 *
 * With a ticket minter the SDK takes over reconnecting. A ticket is
 * single-use, so the dead connection's ticket is spent and a native retry
 * would fail with a 401 forever; on an error the SDK closes the dead source,
 * mints a fresh ticket, and opens a new source resuming after the last event
 * received (`?from=`, the query fallback the server offers clients that
 * cannot set headers). Terminal events still close everything: the run is
 * over, and there is nothing to resume.
 *
 * Returns an unsubscribe function that is safe to call more than once. It
 * also cancels a mint or reconnect that has not happened yet.
 */
export function subscribeExecutionEvents(options: ExecutionEventOptions): () => void {
	const origin = new URL(options.baseUrl).origin;
	const minter = typeof options.ticket === 'function' ? options.ticket : undefined;
	const fixedTicket = typeof options.ticket === 'string' ? options.ticket : undefined;
	let closed = false;
	let source: EventSource | undefined;
	let lastEventId: string | undefined;
	let reconnectTimer: ReturnType<typeof setTimeout> | undefined;

	function streamUrl(ticket: string | undefined): string {
		let url = `${origin}/api/v1/executions/${encodeURIComponent(options.executionId)}/events`;
		const query = new URLSearchParams();
		if (ticket !== undefined) query.set('ticket', ticket);
		// The server replays retained events after this id, so nothing the
		// run published between the drop and the reconnect is lost.
		if (lastEventId !== undefined) query.set('from', lastEventId);
		const suffix = query.toString();
		if (suffix) url += `?${suffix}`;
		return url;
	}

	function attach(next: EventSource): void {
		source = next;
		// The server names each event, so there is no default `message` type
		// to listen on; every known name routes to the same handler.
		for (const name of EXECUTION_EVENT_NAMES) next.addEventListener(name, onMessage as EventListener);
		next.addEventListener('error', onError);
	}

	function detach(next: EventSource): void {
		for (const name of EXECUTION_EVENT_NAMES) next.removeEventListener(name, onMessage as EventListener);
		next.removeEventListener('error', onError);
		next.close();
	}

	function close() {
		if (closed) return;
		closed = true;
		if (reconnectTimer !== undefined) {
			clearTimeout(reconnectTimer);
			reconnectTimer = undefined;
		}
		if (source) detach(source);
		source = undefined;
	}

	function onMessage(message: MessageEvent<string>) {
		let event: ExecutionEvent;
		try {
			event = JSON.parse(message.data) as ExecutionEvent;
		} catch {
			return;
		}
		// Prefer the transport's own cursor; fall back to the payload id.
		if (message.lastEventId) lastEventId = message.lastEventId;
		else if (event.id !== undefined) lastEventId = String(event.id);
		options.onEvent(event);
		if (TERMINAL_EVENTS.includes(event.type)) {
			close();
			options.onClose?.();
		}
	}

	function onError(event: Event) {
		options.onError?.(event);
		// No ticket minter, no takeover: the single EventSource retries on
		// its own with Last-Event-ID, exactly as before. A fixed string is
		// spent on the first connect, so retrying with it is equally
		// pointless — but the host chose a string, and silently upgrading it
		// to a minter would hide that the stream cannot survive a drop.
		if (closed || minter === undefined || source === undefined) return;
		detach(source);
		source = undefined;
		// Adjacent to the connect, never earlier: a ticket minted now and
		// spent after a long pause may expire before it is used.
		reconnectTimer = setTimeout(() => void connect(), RECONNECT_DELAY_MS);
	}

	async function connect(): Promise<void> {
		if (closed || source) return;
		if (minter === undefined) {
			attach(new EventSource(streamUrl(fixedTicket)));
			return;
		}
		let ticket: string;
		try {
			ticket = await minter();
		} catch {
			// The mint failed; the run is still going, so try again rather
			// than abandoning the stream. Unsubscribe clears the timer.
			if (!closed) reconnectTimer = setTimeout(() => void connect(), RECONNECT_DELAY_MS);
			return;
		}
		if (closed) return;
		attach(new EventSource(streamUrl(ticket)));
	}

	void connect();
	return close;
}
