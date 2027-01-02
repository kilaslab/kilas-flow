/**
 * The framework-neutral half of the KilasFlow component wrappers.
 *
 * `@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`
 * carry this file byte for byte (`make wrappers-core-check` holds them to it),
 * so the components behave the same: what remounts the frame, what only swaps its token, how a
 * token refresh is deduplicated, and which callback each editor and data table grid event reaches.
 * The framework files only map their lifecycle and their props onto it.
 */
import {
	mountDatastore,
	mountExecutions,
	mountWorkflowEditor,
	type DatastoreEvent,
	type EditorEvent,
	type EmbedSessionHandle,
	type ExecutionListFilters,
	type FocusResult,
	type RefreshResult,
	type RunResult,
	type SaveResult
} from '@kilaslab/flow-sdk/browser';

type EventOf<T extends EditorEvent['type']> = Extract<EditorEvent, { type: T }>;

/** One callback per editor event, plus the catch-all and the failure hook. */
export interface EmbedCallbacks {
	/** Every event the frame sends, before the typed callback below runs. */
	onEvent?: (event: EditorEvent) => void;
	onReady?: (event: EventOf<'ready'>) => void;
	onWorkflowSaved?: (event: EventOf<'workflow-saved'>) => void;
	onWorkflowPublished?: (event: EventOf<'workflow-published'>) => void;
	onExecutionStarted?: (event: EventOf<'execution-started'>) => void;
	onExecutionFinished?: (event: EventOf<'execution-finished'>) => void;
	onDirtyChange?: (event: EventOf<'dirty-changed'>) => void;
	onSessionExpiring?: (event: EventOf<'session-expiring'>) => void;
	onUnauthorized?: (event: EventOf<'unauthorized'>) => void;
	onExecutionSelected?: (event: EventOf<'execution-selected'>) => void;
	/** The frame's own `error` event: something the editor tried failed. */
	onEditorError?: (event: EventOf<'error'>) => void;
	/**
	 * The component could not do its part: the mount was refused (a
	 * datastore session, no workflow), the handshake timed out, a new session
	 * could not be handed over, or `refreshSession` threw.
	 */
	onError?: (error: Error) => void;
}

const typedCallback: { [K in EditorEvent['type']]: keyof EmbedCallbacks } = {
	ready: 'onReady',
	'workflow-saved': 'onWorkflowSaved',
	'workflow-published': 'onWorkflowPublished',
	'execution-started': 'onExecutionStarted',
	'execution-finished': 'onExecutionFinished',
	'dirty-changed': 'onDirtyChange',
	'session-expiring': 'onSessionExpiring',
	unauthorized: 'onUnauthorized',
	'execution-selected': 'onExecutionSelected',
	error: 'onEditorError'
};

/** Routes one editor event to `onEvent` and then to its typed callback. */
export function dispatchEvent(event: EditorEvent, callbacks: EmbedCallbacks): void {
	callbacks.onEvent?.(event);
	const name = typedCallback[event.type];
	const callback = name ? (callbacks[name] as ((event: EditorEvent) => void) | undefined) : undefined;
	callback?.(event);
}

/** Mints a replacement session on the host's backend. */
export type SessionRefresher = () => EmbedSessionHandle | Promise<EmbedSessionHandle>;

/** What decides which frame is mounted. A change to any of these remounts it. */
export interface FrameIdentity {
	baseUrl: string;
	workflowId?: string;
	executionId?: string;
	locale?: string;
	title?: string;
	className?: string;
	allowPopups?: boolean;
	filters?: ExecutionListFilters;
	handshakeTimeoutMs?: number;
	commandTimeoutMs?: number;
}

export interface ControllerOptions extends FrameIdentity {
	kind: 'editor' | 'executions';
	container: HTMLElement;
	session: EmbedSessionHandle;
	/**
	 * Read on every event, so the host's newest callbacks always answer. Its
	 * `refreshSession`, when present, is called on `session-expiring` and
	 * `unauthorized`.
	 */
	callbacks: () => EmbedCallbacks & { refreshSession?: SessionRefresher };
}

export interface Controller {
	readonly iframe: HTMLIFrameElement | null;
	/** Hands a new session to the frame: at once when ready, else on `ready`. */
	updateSession(session: EmbedSessionHandle): void;
	save(): Promise<SaveResult>;
	run(): Promise<RunResult>;
	focusNode(nodeId: string): Promise<FocusResult>;
	/** Unmounts the frame and ignores anything still in flight. */
	dispose(): void;
}

/**
 * The workflow a mount opens: the one named, else the one the session was
 * minted for. A session for another workflow cannot be swapped into an open
 * frame, so this is part of the frame's identity.
 */
export function frameWorkflow(workflowId: string | undefined, session: EmbedSessionHandle | undefined): string {
	if (workflowId) return workflowId;
	// /embed/datastores/{id} is the data table grid, not a workflow named "datastores".
	const match = /\/embed\/(?!datastores\/)([^/?#]+)/.exec(session?.embedUrl ?? '');
	return match?.[1] ? decodeURIComponent(match[1]) : '';
}

/** A stable string for the identity, so a framework can compare two renders. */
export function frameKey(identity: FrameIdentity, session: EmbedSessionHandle | undefined): string {
	return JSON.stringify([
		identity.baseUrl,
		frameWorkflow(identity.workflowId, session),
		identity.executionId ?? null,
		identity.locale ?? null,
		identity.title ?? null,
		identity.className ?? null,
		identity.allowPopups === true,
		identity.filters?.status ?? null,
		identity.filters?.trigger ?? null,
		identity.handshakeTimeoutMs ?? null,
		identity.commandTimeoutMs ?? null
	]);
}

/**
 * A plain deep copy of a JSON-shaped value: arrays and plain objects are
 * rebuilt, anything else is kept as it is.
 *
 * The session reaches the frame through `postMessage`, which structured-clones
 * it, and a framework's reactive proxy (a Vue `reactive()`/`ref()` object, a
 * Svelte `$state` one, a MobX observable) cannot be cloned: the post would throw
 * `DataCloneError` from inside the SDK's message listener, where no `onError`
 * sees it. Reading through the proxy into new objects is framework-neutral and
 * leaves the host's own object untouched.
 */
export function plainCopy<T>(value: T): T {
	if (Array.isArray(value)) return value.map(plainCopy) as T;
	if (value !== null && typeof value === 'object') {
		const prototype = Object.getPrototypeOf(value);
		if (prototype !== Object.prototype && prototype !== null) return value;
		const copy: Record<string, unknown> = {};
		for (const key of Object.keys(value)) copy[key] = plainCopy((value as Record<string, unknown>)[key]);
		return copy as T;
	}
	return value;
}

const notMounted = (command: string) => Promise.reject(new Error(`The KilasFlow frame is not mounted, so ${command}() has nothing to answer it.`));

/**
 * The session bookkeeping every frame shares, whatever it shows: which session
 * the frame holds, the newest one the host or a refresh supplied, one refresh in
 * flight at a time, and nothing reported after `dispose`.
 */
function sessionKeeper<E extends { type: string }>(
	initial: EmbedSessionHandle,
	callbacks: () => { onError?: (error: Error) => void; refreshSession?: SessionRefresher },
	dispatch: (event: E) => void
) {
	let disposed = false;
	let ready = false;
	/** The session the frame holds now, as the host supplied it (compared by identity). */
	let applied: EmbedSessionHandle = initial;
	/** The newest session the host or a refresh supplied, as supplied. */
	let latest: EmbedSessionHandle = initial;
	let refreshing: Promise<void> | undefined;
	let frame: { setSession(session: EmbedSessionHandle): void } | null = null;

	const fail = (error: unknown) => {
		if (disposed) return;
		const err = error instanceof Error ? error : new Error(String(error));
		const onError = callbacks().onError;
		if (onError) onError(err);
		else console.error(err);
	};

	const hand = (session: EmbedSessionHandle) => {
		latest = session;
		if (!ready || !frame || session === applied) return;
		try {
			frame.setSession(plainCopy(session));
			applied = session;
		} catch (error) {
			fail(error);
		}
	};

	const refresh = () => {
		const refresher = callbacks().refreshSession;
		if (!refresher || refreshing) return;
		refreshing = Promise.resolve()
			.then(refresher)
			.then((session) => {
				if (!disposed) hand(session);
			}, fail)
			.finally(() => {
				refreshing = undefined;
			});
	};

	const onEvent = (event: E) => {
		if (disposed) return;
		if (event.type === 'ready') {
			ready = true;
			// The frame was handed the session it was mounted with; a newer
			// one arrived while it loaded.
			if (latest !== applied) hand(latest);
		}
		dispatch(event);
		if (event.type === 'session-expiring' || event.type === 'unauthorized') refresh();
	};

	return {
		fail,
		hand,
		onEvent,
		/** The mounted frame the keeper hands sessions to; null when the mount was refused. */
		attach(mounted: { setSession(session: EmbedSessionHandle): void } | null) {
			frame = mounted;
		},
		/** True once; false when the keeper was already disposed. */
		dispose(): boolean {
			if (disposed) return false;
			disposed = true;
			frame = null;
			return true;
		}
	};
}

/** Mounts one frame and keeps its session current until `dispose`. */
export function createController(options: ControllerOptions): Controller {
	let mounted: ReturnType<typeof mountWorkflowEditor> | ReturnType<typeof mountExecutions> | null = null;
	let editor: ReturnType<typeof mountWorkflowEditor> | null = null;
	const keeper = sessionKeeper<EditorEvent>(options.session, options.callbacks, (event) =>
		dispatchEvent(event, options.callbacks())
	);

	const common = {
		container: options.container,
		baseUrl: options.baseUrl,
		session: plainCopy(options.session),
		workflowId: options.workflowId,
		locale: options.locale,
		title: options.title,
		className: options.className,
		allowPopups: options.allowPopups,
		handshakeTimeoutMs: options.handshakeTimeoutMs,
		onEvent: keeper.onEvent,
		onError: keeper.fail
	};

	try {
		if (options.kind === 'editor') {
			editor = mountWorkflowEditor({ ...common, executionId: options.executionId, commandTimeoutMs: options.commandTimeoutMs });
			mounted = editor;
		} else {
			mounted = mountExecutions({ ...common, filters: options.filters });
		}
	} catch (error) {
		keeper.fail(error);
	}
	keeper.attach(mounted);

	return {
		get iframe() {
			return mounted?.iframe ?? null;
		},
		updateSession: keeper.hand,
		save: () => (editor ? editor.save() : notMounted('save')),
		run: () => (editor ? editor.run() : notMounted('run')),
		focusNode: (nodeId: string) => (editor ? editor.focusNode(nodeId) : notMounted('focusNode')),
		dispose() {
			if (!keeper.dispose()) return;
			mounted?.unmount();
			mounted = null;
			editor = null;
		}
	};
}

// --- The data table grid -----------------------------------------------------

type DatastoreEventOf<T extends DatastoreEvent['type']> = Extract<DatastoreEvent, { type: T }>;

/** One callback per data table grid event, plus the catch-all and the failure hook. */
export interface DatastoreCallbacks {
	/** Every event the grid sends, before the typed callback below runs. */
	onEvent?: (event: DatastoreEvent) => void;
	onReady?: (event: DatastoreEventOf<'ready'>) => void;
	/** The reader changed rows from the grid and the server accepted it. */
	onRowsChanged?: (event: DatastoreEventOf<'rows-changed'>) => void;
	onSessionExpiring?: (event: DatastoreEventOf<'session-expiring'>) => void;
	onUnauthorized?: (event: DatastoreEventOf<'unauthorized'>) => void;
	/** The grid's own `error` event: something the grid tried failed. */
	onGridError?: (event: DatastoreEventOf<'error'>) => void;
	/**
	 * The component could not do its part: the mount was refused (a workflow
	 * or workspace session, a session for another table), the handshake timed
	 * out, a new session could not be handed over, or `refreshSession` threw.
	 */
	onError?: (error: Error) => void;
}

const datastoreCallback: { [K in DatastoreEvent['type']]: keyof DatastoreCallbacks } = {
	ready: 'onReady',
	'rows-changed': 'onRowsChanged',
	'session-expiring': 'onSessionExpiring',
	unauthorized: 'onUnauthorized',
	error: 'onGridError'
};

/** Routes one grid event to `onEvent` and then to its typed callback. */
export function dispatchDatastoreEvent(event: DatastoreEvent, callbacks: DatastoreCallbacks): void {
	callbacks.onEvent?.(event);
	const name = datastoreCallback[event.type];
	const callback = name ? (callbacks[name] as ((event: DatastoreEvent) => void) | undefined) : undefined;
	callback?.(event);
}

/** What decides which grid is mounted. A change to any of these remounts it. */
export interface DatastoreFrameIdentity {
	baseUrl: string;
	datastoreId?: string;
	locale?: string;
	title?: string;
	className?: string;
	allowPopups?: boolean;
	handshakeTimeoutMs?: number;
	commandTimeoutMs?: number;
}

/**
 * The table a grid opens: the one named, else the one the session was minted
 * for. A session for another table cannot be swapped into an open grid, so
 * this is part of the grid's identity.
 */
export function frameDatastore(datastoreId: string | undefined, session: EmbedSessionHandle | undefined): string {
	if (datastoreId) return datastoreId;
	if (session?.datastoreId) return session.datastoreId;
	const match = /\/embed\/datastores\/([^/?#]+)/.exec(session?.embedUrl ?? '');
	return match?.[1] ? decodeURIComponent(match[1]) : '';
}

/** A stable string for the grid's identity, so a framework can compare two renders. */
export function datastoreFrameKey(identity: DatastoreFrameIdentity, session: EmbedSessionHandle | undefined): string {
	return JSON.stringify([
		identity.baseUrl,
		frameDatastore(identity.datastoreId, session),
		identity.locale ?? null,
		identity.title ?? null,
		identity.className ?? null,
		identity.allowPopups === true,
		identity.handshakeTimeoutMs ?? null,
		identity.commandTimeoutMs ?? null
	]);
}

export interface DatastoreControllerOptions extends DatastoreFrameIdentity {
	container: HTMLElement;
	session: EmbedSessionHandle;
	/**
	 * Read on every event, so the host's newest callbacks always answer. Its
	 * `refreshSession`, when present, is called on `session-expiring` and
	 * `unauthorized`.
	 */
	callbacks: () => DatastoreCallbacks & { refreshSession?: SessionRefresher };
}

export interface DatastoreController {
	readonly iframe: HTMLIFrameElement | null;
	/** Hands a new session to the grid: at once when ready, else on `ready`. */
	updateSession(session: EmbedSessionHandle): void;
	/** Rereads the table's columns and first page, keeping the reader's filters and sort. */
	refresh(): Promise<RefreshResult>;
	/** Unmounts the grid and ignores anything still in flight. */
	dispose(): void;
}

/** Mounts one data table grid and keeps its session current until `dispose`. */
export function createDatastoreController(options: DatastoreControllerOptions): DatastoreController {
	let mounted: ReturnType<typeof mountDatastore> | null = null;
	const keeper = sessionKeeper<DatastoreEvent>(options.session, options.callbacks, (event) =>
		dispatchDatastoreEvent(event, options.callbacks())
	);

	try {
		mounted = mountDatastore({
			container: options.container,
			baseUrl: options.baseUrl,
			session: plainCopy(options.session),
			datastoreId: options.datastoreId,
			locale: options.locale,
			title: options.title,
			className: options.className,
			allowPopups: options.allowPopups,
			handshakeTimeoutMs: options.handshakeTimeoutMs,
			commandTimeoutMs: options.commandTimeoutMs,
			onEvent: keeper.onEvent,
			onError: keeper.fail
		});
	} catch (error) {
		keeper.fail(error);
	}
	keeper.attach(mounted);

	return {
		get iframe() {
			return mounted?.iframe ?? null;
		},
		updateSession: keeper.hand,
		refresh: () => (mounted ? mounted.refresh() : notMounted('refresh')),
		dispose() {
			if (!keeper.dispose()) return;
			mounted?.unmount();
			mounted = null;
		}
	};
}
