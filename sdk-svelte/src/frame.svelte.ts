/**
 * The Svelte half of the wrappers: maps a component's lifecycle and props onto
 * the framework-neutral controller in `core.ts`, the way `useFrame` does in
 * `@kilaslab/flow-react` and `@kilaslab/flow-vue`.
 */
import { untrack } from 'svelte';
import { createController, createDatastoreController, datastoreFrameKey, frameKey, type Controller, type DatastoreController } from './core.js';
import type { KilasFlowDatastoreProps, KilasFlowEditorProps, KilasFlowExecutionsProps } from './types.js';

type AnyProps = KilasFlowEditorProps & KilasFlowExecutionsProps;

export interface Frame {
	readonly controller: Controller | null;
}

/**
 * Mounts the frame into whatever `container()` returns once the component is
 * in the DOM, remounts it when its identity changes, hands a new `session` to
 * the open frame (a new object, or a write into a `$state` one), and disposes
 * it on teardown.
 *
 * `getProps` returns the component's `$props()` object, read lazily: the
 * controller calls back through it on every event, so a new callback or refresher never
 * remounts the frame and the newest one always answers.
 */
export function useFrame(kind: 'editor' | 'executions', getProps: () => AnyProps, container: () => HTMLElement | undefined): Frame {
	let controller: Controller | null = null;
	const props = getProps();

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
	// A plain copy of the session, read deeply: a parent's `$state` session is
	// a proxy, which `postMessage` cannot clone, and a write into it in place
	// (`session.token = fresh`) yields a new copy, so it is handed over just as
	// a new session object is. Both effects below read this, never the prop.
	const session = $derived($state.snapshot(props.session));
	// A string, so a new object with the same contents (a new `filters`
	// literal, a new session for the same workflow) does not remount.
	const key = $derived(frameKey(identity(), session));

	$effect(() => {
		// The only dependency: everything else is read untracked below.
		void key;
		const element = container();
		if (!element) return;
		const current = untrack(() =>
			createController({ ...identity(), kind, container: element, session, callbacks: () => props })
		);
		controller = current;
		return () => {
			current.dispose();
			if (controller === current) controller = null;
		};
	});

	$effect(() => {
		const current = session;
		untrack(() => controller?.updateSession(current));
	});

	return {
		get controller() {
			return controller;
		}
	};
}

export function notMounted(command: string, component = '<KilasFlowEditor>'): Promise<never> {
	return Promise.reject(new Error(`${component} is not mounted, so ${command}() has nothing to answer it.`));
}

export interface DatastoreFrame {
	readonly controller: DatastoreController | null;
}

/**
 * `useFrame` for the data table grid: the same lifecycle (mount once in the
 * DOM, remount when the table or a frame option changes, hand a new session
 * to the open grid, dispose on teardown) over `createDatastoreController`.
 */
export function useDatastoreFrame(getProps: () => KilasFlowDatastoreProps, container: () => HTMLElement | undefined): DatastoreFrame {
	let controller: DatastoreController | null = null;
	const props = getProps();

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
	// As in useFrame: a plain copy read deeply, so a `$state` session reaches
	// postMessage cloneable and a write into it is handed over like a new one.
	const session = $derived($state.snapshot(props.session));
	const key = $derived(datastoreFrameKey(identity(), session));

	$effect(() => {
		void key;
		const element = container();
		if (!element) return;
		const current = untrack(() =>
			createDatastoreController({ ...identity(), container: element, session, callbacks: () => props })
		);
		controller = current;
		return () => {
			current.dispose();
			if (controller === current) controller = null;
		};
	});

	$effect(() => {
		const current = session;
		untrack(() => controller?.updateSession(current));
	});

	return {
		get controller() {
			return controller;
		}
	};
}
