import { computed, defineComponent, h, onBeforeUnmount, onMounted, ref, shallowRef, watch, type PropType } from 'vue';
import type {
	DatastoreEvent,
	EditorEvent,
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

/** Props both components take. A change to anything but `session` and `refreshSession` remounts the frame. */
const frameProps = {
	/** Absolute base URL of the KilasFlow deployment. */
	baseUrl: { type: String, required: true },
	/**
	 * The session minted by the host's backend. A new object for the same
	 * workflow is handed to the open frame without a reload; a session for
	 * another workflow remounts it.
	 */
	session: { type: Object as PropType<EmbedSessionHandle>, required: true },
	/** Workflow to open. Defaults to the one the session was minted for. */
	workflowId: String,
	/** Language tag for the frame's chrome, e.g. `'id'`. */
	locale: String,
	/** The iframe's accessible title. */
	title: String,
	/** Class for the iframe itself. The wrapper element takes `class` as usual. */
	frameClass: String,
	/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
	allowPopups: Boolean,
	/**
	 * Mints a replacement session; called on `session-expiring` and
	 * `unauthorized`, and its result handed to the frame without a reload.
	 */
	refreshSession: Function as PropType<SessionRefresher>,
	/** How long to wait for the frame to announce itself. Default 15s. */
	handshakeTimeoutMs: Number
} as const;

/**
 * Emitted events, named after the SDK's own: `ready`, `workflow-saved`,
 * `workflow-published`, `execution-started`, `execution-finished`,
 * `dirty-changed`, `session-expiring`, `unauthorized`, `execution-selected`,
 * `editor-error` (the frame's `error` event), plus `event` for every one of
 * them and `error` when the component itself could not do its part.
 */
const emitted = [
	'event',
	'ready',
	'workflow-saved',
	'workflow-published',
	'execution-started',
	'execution-finished',
	'dirty-changed',
	'session-expiring',
	'unauthorized',
	'execution-selected',
	'editor-error',
	'error'
] as const;

type Emit = (name: (typeof emitted)[number], payload: EditorEvent | Error) => void;

function callbacksFor(emit: Emit, refreshSession: () => SessionRefresher | undefined): EmbedCallbacks & { refreshSession?: SessionRefresher } {
	return {
		onEvent: (event) => emit('event', event),
		onReady: (event) => emit('ready', event),
		onWorkflowSaved: (event) => emit('workflow-saved', event),
		onWorkflowPublished: (event) => emit('workflow-published', event),
		onExecutionStarted: (event) => emit('execution-started', event),
		onExecutionFinished: (event) => emit('execution-finished', event),
		onDirtyChange: (event) => emit('dirty-changed', event),
		onSessionExpiring: (event) => emit('session-expiring', event),
		onUnauthorized: (event) => emit('unauthorized', event),
		onExecutionSelected: (event) => emit('execution-selected', event),
		onEditorError: (event) => emit('editor-error', event),
		onError: (error) => emit('error', error),
		get refreshSession() {
			return refreshSession();
		}
	};
}

interface FrameProps {
	baseUrl: string;
	session: EmbedSessionHandle;
	workflowId?: string;
	locale?: string;
	title?: string;
	frameClass?: string;
	allowPopups?: boolean;
	refreshSession?: SessionRefresher;
	handshakeTimeoutMs?: number;
	executionId?: string;
	commandTimeoutMs?: number;
	filters?: ExecutionListFilters;
}

function useFrame(kind: 'editor' | 'executions', props: FrameProps, emit: Emit) {
	const container = ref<HTMLElement | null>(null);
	const controller = shallowRef<Controller | null>(null);

	const identity = () => ({
		baseUrl: props.baseUrl,
		workflowId: props.workflowId,
		executionId: kind === 'editor' ? props.executionId : undefined,
		locale: props.locale,
		title: props.title,
		className: props.frameClass,
		allowPopups: props.allowPopups,
		filters: kind === 'executions' ? props.filters : undefined,
		handshakeTimeoutMs: props.handshakeTimeoutMs,
		commandTimeoutMs: kind === 'editor' ? props.commandTimeoutMs : undefined
	});
	const key = computed(() => frameKey(identity(), props.session));
	const callbacks = callbacksFor(emit, () => props.refreshSession);

	const mount = () => {
		controller.value?.dispose();
		controller.value = null;
		if (!container.value) return;
		controller.value = createController({
			...identity(),
			kind,
			container: container.value,
			session: props.session,
			callbacks: () => callbacks
		});
	};

	onMounted(mount);
	watch(key, mount);
	watch(
		() => props.session,
		(session) => controller.value?.updateSession(session)
	);
	onBeforeUnmount(() => {
		controller.value?.dispose();
		controller.value = null;
	});

	return { container, controller };
}

function notMounted(command: string, component = '<KilasFlowEditor>'): Promise<never> {
	return Promise.reject(new Error(`${component} is not mounted, so ${command}() has nothing to answer it.`));
}

/** The embedded KilasFlow workflow editor (or, with `executionId`, one run's trace). */
export const KilasFlowEditor = defineComponent({
	name: 'KilasFlowEditor',
	props: {
		...frameProps,
		/** Opens a read-only trace of this past run instead of the editor. */
		executionId: String,
		/** How long `save` and `focusNode` may go unanswered. Default 15s; `run` waits for the run. */
		commandTimeoutMs: Number
	},
	emits: emitted as unknown as string[],
	setup(props, { emit, expose }) {
		const { container, controller } = useFrame('editor', props, emit as Emit);
		expose({
			get iframe(): HTMLIFrameElement | null {
				return controller.value?.iframe ?? null;
			},
			save: (): Promise<SaveResult> => controller.value?.save() ?? notMounted('save'),
			run: (): Promise<RunResult> => controller.value?.run() ?? notMounted('run'),
			focusNode: (nodeId: string): Promise<FocusResult> => controller.value?.focusNode(nodeId) ?? notMounted('focusNode')
		});
		return () => h('div', { ref: container, 'data-kilasflow': 'editor' });
	}
});

/** The embedded run history of one workflow. */
export const KilasFlowExecutions = defineComponent({
	name: 'KilasFlowExecutions',
	props: {
		...frameProps,
		/** The status and trigger the list opens filtered by. */
		filters: Object as PropType<ExecutionListFilters>
	},
	emits: emitted as unknown as string[],
	setup(props, { emit, expose }) {
		const { container, controller } = useFrame('executions', props, emit as Emit);
		expose({
			get iframe(): HTMLIFrameElement | null {
				return controller.value?.iframe ?? null;
			}
		});
		return () => h('div', { ref: container, 'data-kilasflow': 'executions' });
	}
});

/** What a template ref on `<KilasFlowEditor>` reaches. */
export interface KilasFlowEditorExposed {
	readonly iframe: HTMLIFrameElement | null;
	save(): Promise<SaveResult>;
	run(): Promise<RunResult>;
	focusNode(nodeId: string): Promise<FocusResult>;
}

/**
 * Emitted by `<KilasFlowDatastore>`, named after the grid's own events:
 * `ready`, `rows-changed`, `session-expiring`, `unauthorized`, `grid-error`
 * (the grid's `error` event), plus `event` for every one of them and `error`
 * when the component itself could not do its part.
 */
const datastoreEmitted = ['event', 'ready', 'rows-changed', 'session-expiring', 'unauthorized', 'grid-error', 'error'] as const;

type DatastoreEmit = (name: (typeof datastoreEmitted)[number], payload: DatastoreEvent | Error) => void;

/** One embedded data table: the grid, with the session's branding and scopes. */
export const KilasFlowDatastore = defineComponent({
	name: 'KilasFlowDatastore',
	props: {
		/** Absolute base URL of the KilasFlow deployment. */
		baseUrl: { type: String, required: true },
		/**
		 * A datastore session minted by the host's backend: `datastore:read` for a
		 * read-only grid, `datastore:write` to edit rows. A new object for the same
		 * table is handed to the open grid without a reload; a session for another
		 * table remounts it.
		 */
		session: { type: Object as PropType<EmbedSessionHandle>, required: true },
		/** Table to open. Defaults to the one the session was minted for; another is refused. */
		datastoreId: String,
		/** Language tag for the grid's chrome, e.g. `'id'`. */
		locale: String,
		/** The iframe's accessible title. */
		title: String,
		/** Class for the iframe itself. The wrapper element takes `class` as usual. */
		frameClass: String,
		/** Lets links in the frame open in a tab of their own. Off by default: see `allowPopups` of the SDK. */
		allowPopups: Boolean,
		/** Mints a replacement session; called on `session-expiring` and `unauthorized`. */
		refreshSession: Function as PropType<SessionRefresher>,
		/** How long to wait for the grid to announce itself. Default 15s. */
		handshakeTimeoutMs: Number,
		/** How long `refresh` may go unanswered. Default 15s. */
		commandTimeoutMs: Number
	},
	emits: datastoreEmitted as unknown as string[],
	setup(props, { emit, expose }) {
		const container = ref<HTMLElement | null>(null);
		const controller = shallowRef<DatastoreController | null>(null);
		const send = emit as DatastoreEmit;

		const identity = () => ({
			baseUrl: props.baseUrl,
			datastoreId: props.datastoreId,
			locale: props.locale,
			title: props.title,
			className: props.frameClass,
			allowPopups: props.allowPopups,
			handshakeTimeoutMs: props.handshakeTimeoutMs,
			commandTimeoutMs: props.commandTimeoutMs
		});
		const key = computed(() => datastoreFrameKey(identity(), props.session));
		const callbacks: DatastoreCallbacks & { refreshSession?: SessionRefresher } = {
			onEvent: (event) => send('event', event),
			onReady: (event) => send('ready', event),
			onRowsChanged: (event) => send('rows-changed', event),
			onSessionExpiring: (event) => send('session-expiring', event),
			onUnauthorized: (event) => send('unauthorized', event),
			onGridError: (event) => send('grid-error', event),
			onError: (error) => send('error', error),
			get refreshSession() {
				return props.refreshSession;
			}
		};

		const mount = () => {
			controller.value?.dispose();
			controller.value = null;
			if (!container.value) return;
			controller.value = createDatastoreController({
				...identity(),
				container: container.value,
				session: props.session,
				callbacks: () => callbacks
			});
		};

		onMounted(mount);
		watch(key, mount);
		watch(
			() => props.session,
			(session) => controller.value?.updateSession(session)
		);
		onBeforeUnmount(() => {
			controller.value?.dispose();
			controller.value = null;
		});

		expose({
			get iframe(): HTMLIFrameElement | null {
				return controller.value?.iframe ?? null;
			},
			refresh: (): Promise<RefreshResult> => controller.value?.refresh() ?? notMounted('refresh', '<KilasFlowDatastore>')
		});
		return () => h('div', { ref: container, 'data-kilasflow': 'datastore' });
	}
});

/** What a template ref on `<KilasFlowDatastore>` reaches. */
export interface KilasFlowDatastoreExposed {
	readonly iframe: HTMLIFrameElement | null;
	/** Rereads the table, keeping the reader's filters and sort: for rows your backend changed. */
	refresh(): Promise<RefreshResult>;
}
