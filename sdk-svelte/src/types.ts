import type { EmbedSessionHandle, ExecutionListFilters, FocusResult, RefreshResult, RunResult, SaveResult } from '@kilaslab/flow-sdk/browser';
import type { DatastoreCallbacks, EmbedCallbacks, SessionRefresher } from './core.js';

/**
 * What both components take: where the deployment is, which session opens it,
 * and one callback prop per editor event (`onReady`, `onWorkflowSaved`, ...,
 * `onEditorError` for the frame's own `error` event, `onEvent` for all of
 * them, `onError` for the component's own failures).
 */
export interface KilasFlowFrameProps extends EmbedCallbacks {
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/**
	 * The session minted by the host's backend. A new object for the same
	 * workflow is handed to the open frame with `setSession`, without a reload;
	 * a session for another workflow remounts the frame.
	 */
	session: EmbedSessionHandle;
	/** Workflow to open. Defaults to the one the session was minted for. */
	workflowId?: string;
	/** Language tag for the frame's chrome, e.g. `'id'`. */
	locale?: string;
	/** The iframe's accessible title. */
	title?: string;
	/** Class for the iframe itself. */
	frameClass?: string;
	/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
	allowPopups?: boolean;
	/** Class and style for the element the iframe is mounted in. */
	class?: string;
	style?: string;
	/**
	 * Mints a replacement session. When given, the component calls it on
	 * `session-expiring` and `unauthorized` and hands the result to the frame,
	 * so the reader's work survives the token's expiry with no host code.
	 */
	refreshSession?: SessionRefresher;
	/** How long to wait for the frame to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
}

export interface KilasFlowEditorProps extends KilasFlowFrameProps {
	/** Opens a read-only trace of this past run instead of the editor. */
	executionId?: string;
	/** How long `save` and `focusNode` may go unanswered. Default 15s; `run` waits for the run. */
	commandTimeoutMs?: number;
}

export interface KilasFlowExecutionsProps extends KilasFlowFrameProps {
	/** The status and trigger the list opens filtered by. */
	filters?: ExecutionListFilters;
}

/** What `bind:this` on `<KilasFlowEditor>` reaches. */
export interface KilasFlowEditorHandle {
	/** The mounted iframe, or null before mount and after unmount. */
	getIframe(): HTMLIFrameElement | null;
	save(): Promise<SaveResult>;
	run(): Promise<RunResult>;
	focusNode(nodeId: string): Promise<FocusResult>;
}

/** What `bind:this` on `<KilasFlowExecutions>` reaches: the list carries no commands. */
export interface KilasFlowExecutionsHandle {
	getIframe(): HTMLIFrameElement | null;
}

/**
 * What `<KilasFlowDatastore>` takes: one data table, opened with a datastore
 * session, and one callback prop per grid event (`onReady`, `onRowsChanged`,
 * `onSessionExpiring`, `onUnauthorized`, `onGridError` for the grid's own
 * `error` event, `onEvent` for all of them, `onError` for the component's own
 * failures).
 */
export interface KilasFlowDatastoreProps extends DatastoreCallbacks {
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/**
	 * A datastore session minted by the host's backend: `datastore:read` for a
	 * read-only grid, `datastore:write` to edit cells, add and delete rows and
	 * import CSV. A new object for the same table is handed to the open grid
	 * without a reload; a session for another table remounts it.
	 */
	session: EmbedSessionHandle;
	/** Table to open. Defaults to the one the session was minted for; another is refused. */
	datastoreId?: string;
	/** Language tag for the grid's chrome, e.g. `'id'`. */
	locale?: string;
	/** The iframe's accessible title. */
	title?: string;
	/** Class for the iframe itself. */
	frameClass?: string;
	/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
	allowPopups?: boolean;
	/** Class and style for the element the iframe is mounted in. */
	class?: string;
	style?: string;
	/** Mints a replacement session; called on `session-expiring` and `unauthorized`. */
	refreshSession?: SessionRefresher;
	/** How long to wait for the grid to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
	/** How long `refresh` may go unanswered. Default 15s. */
	commandTimeoutMs?: number;
}

/** What `bind:this` on `<KilasFlowDatastore>` reaches. */
export interface KilasFlowDatastoreHandle {
	getIframe(): HTMLIFrameElement | null;
	/** Rereads the table, keeping the reader's filters and sort: for rows your backend changed. */
	refresh(): Promise<RefreshResult>;
}
