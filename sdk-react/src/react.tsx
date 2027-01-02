'use client';
// The directive makes these components usable from a React Server Component
// tree (Next.js App Router): they mount an iframe and listen to window
// messages, so they only ever run in the browser.
import { forwardRef, useEffect, useImperativeHandle, useRef, type CSSProperties } from 'react';
import type {
	EmbedSessionHandle,
	ExecutionListFilters,
	FocusResult,
	RefreshResult,
	RunResult,
	SaveResult
} from '@kilaslab/flow-sdk/browser';
import {
	createController,
	createDatastoreController,
	datastoreFrameKey,
	frameKey,
	type Controller,
	type DatastoreCallbacks,
	type DatastoreController,
	type EmbedCallbacks,
	type SessionRefresher
} from './core.js';

/** What both components take: where the deployment is and which session opens it. */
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
	frameClassName?: string;
	/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
	allowPopups?: boolean;
	/** Class and style for the element the iframe is mounted in. */
	className?: string;
	style?: CSSProperties;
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

/** The commands a `ref` on `<KilasFlowEditor>` reaches. */
export interface KilasFlowEditorHandle {
	/** The mounted iframe, or null before mount and after unmount. */
	readonly iframe: HTMLIFrameElement | null;
	save(): Promise<SaveResult>;
	run(): Promise<RunResult>;
	focusNode(nodeId: string): Promise<FocusResult>;
}

/** The `ref` on `<KilasFlowExecutions>`: the list carries no commands. */
export interface KilasFlowExecutionsHandle {
	readonly iframe: HTMLIFrameElement | null;
}

function useFrame(kind: 'editor' | 'executions', props: KilasFlowEditorProps & KilasFlowExecutionsProps) {
	const container = useRef<HTMLDivElement>(null);
	const controller = useRef<Controller | null>(null);
	// Read through refs, so a new callback or refresher on every render does
	// not remount the frame.
	const latestProps = useRef(props);
	latestProps.current = props;

	const identity = {
		baseUrl: props.baseUrl,
		workflowId: props.workflowId,
		executionId: kind === 'editor' ? props.executionId : undefined,
		locale: props.locale,
		title: props.title,
		className: props.frameClassName,
		allowPopups: props.allowPopups,
		filters: kind === 'executions' ? props.filters : undefined,
		handshakeTimeoutMs: props.handshakeTimeoutMs,
		commandTimeoutMs: kind === 'editor' ? props.commandTimeoutMs : undefined
	};
	const key = frameKey(identity, props.session);

	useEffect(() => {
		const element = container.current;
		if (!element) return;
		const current = createController({
			...identity,
			kind,
			container: element,
			session: latestProps.current.session,
			callbacks: () => latestProps.current
		});
		controller.current = current;
		return () => {
			current.dispose();
			if (controller.current === current) controller.current = null;
		};
		// `key` stands for every field of `identity`.
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [key, kind]);

	useEffect(() => {
		controller.current?.updateSession(props.session);
	}, [props.session]);

	return { container, controller };
}

const KilasFlowEditorInner = forwardRef<KilasFlowEditorHandle, KilasFlowEditorProps>(function KilasFlowEditor(props, ref) {
	const { container, controller } = useFrame('editor', props);
	useImperativeHandle(
		ref,
		() => ({
			get iframe() {
				return controller.current?.iframe ?? null;
			},
			save: () => controller.current?.save() ?? notMounted('save'),
			run: () => controller.current?.run() ?? notMounted('run'),
			focusNode: (nodeId: string) => controller.current?.focusNode(nodeId) ?? notMounted('focusNode')
		}),
		[controller]
	);
	return <div ref={container} className={props.className} style={props.style} data-kilasflow="editor" />;
});

const KilasFlowExecutionsInner = forwardRef<KilasFlowExecutionsHandle, KilasFlowExecutionsProps>(function KilasFlowExecutions(props, ref) {
	const { container, controller } = useFrame('executions', props);
	useImperativeHandle(
		ref,
		() => ({
			get iframe() {
				return controller.current?.iframe ?? null;
			}
		}),
		[controller]
	);
	return <div ref={container} className={props.className} style={props.style} data-kilasflow="executions" />;
});

function notMounted(command: string, component = '<KilasFlowEditor>'): Promise<never> {
	return Promise.reject(new Error(`${component} is not mounted, so ${command}() has nothing to answer it.`));
}

/** What `<KilasFlowDatastore>` takes: one data table, opened with a datastore session. */
export interface KilasFlowDatastoreProps extends DatastoreCallbacks {
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: string;
	/**
	 * A datastore session minted by the host's backend: `datastore:read` for a
	 * read-only grid, `datastore:write` to edit cells, add and delete rows and
	 * import CSV. A new object for the same table is handed to the open grid
	 * with `setSession`, without a reload; a session for another table
	 * remounts it.
	 */
	session: EmbedSessionHandle;
	/** Table to open. Defaults to the one the session was minted for; another is refused. */
	datastoreId?: string;
	/** Language tag for the grid's chrome, e.g. `'id'`. */
	locale?: string;
	/** The iframe's accessible title. */
	title?: string;
	/** Class for the iframe itself. */
	frameClassName?: string;
	/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
	allowPopups?: boolean;
	/** Class and style for the element the iframe is mounted in. */
	className?: string;
	style?: CSSProperties;
	/**
	 * Mints a replacement session. When given, the component calls it on
	 * `session-expiring` and `unauthorized` and hands the result to the grid.
	 */
	refreshSession?: SessionRefresher;
	/** How long to wait for the grid to announce itself. Default 15s. */
	handshakeTimeoutMs?: number;
	/** How long `refresh` may go unanswered. Default 15s. */
	commandTimeoutMs?: number;
}

/** The commands a `ref` on `<KilasFlowDatastore>` reaches. */
export interface KilasFlowDatastoreHandle {
	/** The mounted iframe, or null before mount and after unmount. */
	readonly iframe: HTMLIFrameElement | null;
	/** Rereads the table, keeping the reader's filters and sort: for rows your backend changed. */
	refresh(): Promise<RefreshResult>;
}

const KilasFlowDatastoreInner = forwardRef<KilasFlowDatastoreHandle, KilasFlowDatastoreProps>(function KilasFlowDatastore(props, ref) {
	const container = useRef<HTMLDivElement>(null);
	const controller = useRef<DatastoreController | null>(null);
	const latestProps = useRef(props);
	latestProps.current = props;

	const identity = {
		baseUrl: props.baseUrl,
		datastoreId: props.datastoreId,
		locale: props.locale,
		title: props.title,
		className: props.frameClassName,
		allowPopups: props.allowPopups,
		handshakeTimeoutMs: props.handshakeTimeoutMs,
		commandTimeoutMs: props.commandTimeoutMs
	};
	const key = datastoreFrameKey(identity, props.session);

	useEffect(() => {
		const element = container.current;
		if (!element) return;
		const current = createDatastoreController({
			...identity,
			container: element,
			session: latestProps.current.session,
			callbacks: () => latestProps.current
		});
		controller.current = current;
		return () => {
			current.dispose();
			if (controller.current === current) controller.current = null;
		};
		// `key` stands for every field of `identity`.
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [key]);

	useEffect(() => {
		controller.current?.updateSession(props.session);
	}, [props.session]);

	useImperativeHandle(
		ref,
		() => ({
			get iframe() {
				return controller.current?.iframe ?? null;
			},
			refresh: () => controller.current?.refresh() ?? notMounted('refresh', '<KilasFlowDatastore>')
		}),
		[]
	);
	return <div ref={container} className={props.className} style={props.style} data-kilasflow="datastore" />;
});

/** The embedded KilasFlow workflow editor (or, with `executionId`, one run's trace). */
export const KilasFlowEditor = KilasFlowEditorInner;
/** The embedded run history of one workflow. */
export const KilasFlowExecutions = KilasFlowExecutionsInner;
/** One embedded data table: the grid, with the session's branding and scopes. */
export const KilasFlowDatastore = KilasFlowDatastoreInner;
