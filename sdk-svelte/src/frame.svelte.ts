/**
 * The Svelte half of the wrappers: maps a component's lifecycle and props onto
 * the framework-neutral controller in `core.ts`, the way `useFrame` does in
 * `@kilaslab/flow-react` and `@kilaslab/flow-vue`.
 */
import { untrack } from 'svelte';
import { createController, frameKey, type Controller } from './core.js';
import type { KilasFlowEditorProps, KilasFlowExecutionsProps } from './types.js';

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

export function notMounted(command: string): Promise<never> {
	return Promise.reject(new Error(`<KilasFlowEditor> is not mounted, so ${command}() has nothing to answer it.`));
}
