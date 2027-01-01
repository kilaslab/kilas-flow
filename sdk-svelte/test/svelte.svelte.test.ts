// Named `.svelte.test.ts` so the Svelte plugin compiles it: `$state` gives the
// tests reactive props, the way a parent component passes them.
import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
	KilasFlowDatastore,
	KilasFlowEditor,
	KilasFlowExecutions,
	type EmbedSessionHandle,
	type KilasFlowDatastoreHandle,
	type KilasFlowEditorHandle,
	type KilasFlowExecutionsHandle
} from '../src/index.js';

const ORIGIN = 'https://flows.example';

function session(token = 'kfe1.a.b', workflow = 'wf-1', extra: Partial<EmbedSessionHandle> = {}): EmbedSessionHandle {
	return {
		token,
		embedUrl: `/embed/${workflow}`,
		expiresAt: new Date(Date.now() + 600_000).toISOString(),
		scopes: ['workflow:read', 'workflow:write'],
		origin: 'https://host.example',
		...extra
	};
}

let host: HTMLDivElement;
let mounted: Record<string, unknown> | null = null;

/** Mounts a component with reactive props; mutate the returned object to re-render. */
function render<P extends Record<string, unknown>, C extends typeof KilasFlowEditor | typeof KilasFlowExecutions | typeof KilasFlowDatastore>(
	component: C,
	initial: P
) {
	const props = $state(initial);
	host = document.createElement('div');
	document.body.appendChild(host);
	mounted = mount(component as never, { target: host, props }) as Record<string, unknown>;
	flushSync();
	return { props, instance: mounted };
}

function destroy() {
	if (mounted) unmount(mounted);
	mounted = null;
	flushSync();
}

/** The mounted iframe with a stand-in window, as in the SDK's own tests. */
function frame(): { iframe: HTMLIFrameElement; win: Window; posted: () => Record<string, unknown>[] } {
	const iframes = host.querySelectorAll('iframe');
	expect(iframes).toHaveLength(1);
	const iframe = iframes[0]!;
	let win = (iframe as unknown as { __fake?: Window }).__fake;
	if (!win) {
		// Clones like a real postMessage, so a payload that cannot cross a
		// window boundary (a framework proxy) throws DataCloneError here too.
		win = { postMessage: vi.fn((data: unknown) => void structuredClone(data)) } as unknown as Window;
		Object.defineProperty(iframe, 'contentWindow', { value: win, configurable: true });
		(iframe as unknown as { __fake?: Window }).__fake = win;
	}
	const post = win.postMessage as unknown as ReturnType<typeof vi.fn>;
	return { iframe, win, posted: () => post.mock.calls.map((call) => call[0] as Record<string, unknown>) };
}

function send(win: Window, data: Record<string, unknown>) {
	window.dispatchEvent(new MessageEvent('message', { origin: ORIGIN, source: win, data }));
}

const ready = (win: Window) => send(win, { type: 'kilasflow:embed-ready', protocol: 2 });
const sessionsPosted = (posted: Record<string, unknown>[]) =>
	posted.filter((message) => message.type === 'kilasflow:embed-session').map((message) => message.token);
const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

/** Live `message` listeners on window, counted through add/removeEventListener. */
let messageListeners = 0;
beforeEach(() => {
	messageListeners = 0;
	const add = window.addEventListener.bind(window);
	const remove = window.removeEventListener.bind(window);
	vi.spyOn(window, 'addEventListener').mockImplementation((type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions) => {
		if (type === 'message') messageListeners += 1;
		add(type, listener, options);
	});
	vi.spyOn(window, 'removeEventListener').mockImplementation((type: string, listener: EventListenerOrEventListenerObject, options?: boolean | EventListenerOptions) => {
		if (type === 'message') messageListeners -= 1;
		remove(type, listener, options);
	});
});

afterEach(() => {
	destroy();
	document.body.replaceChildren();
	vi.restoreAllMocks();
});

describe('<KilasFlowEditor> (Svelte)', () => {
	it('mounts one sandboxed frame on the session workflow and removes it, and its listener, on unmount', () => {
		render(KilasFlowEditor, { baseUrl: ORIGIN, session: session(), class: 'shell', style: 'height: 640px', frameClass: 'frame', title: 'Flow' });
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1`);
		expect(iframe.className).toBe('frame');
		expect(iframe.title).toBe('Flow');
		expect(iframe.getAttribute('sandbox')).toBeTruthy();
		expect(iframe.parentElement?.className).toBe('shell');
		expect(iframe.parentElement?.style.height).toBe('640px');
		expect(iframe.parentElement?.dataset.kilasflow).toBe('editor');
		expect(messageListeners).toBe(1);

		destroy();
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
		expect(messageListeners).toBe(0);
	});

	it('routes every event to onEvent and its typed callback, reading the newest callbacks without remounting', () => {
		const first = vi.fn();
		const onEvent = vi.fn();
		const onReady = vi.fn();
		const { props } = render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session(),
			onWorkflowSaved: first,
			onEvent,
			onReady
		} as Record<string, unknown>);
		const { iframe, win } = frame();
		ready(win);
		expect(onReady).toHaveBeenCalledWith({ type: 'ready', workflowId: 'wf-1', protocol: 2 });

		const second = vi.fn();
		const handlers = {
			onWorkflowPublished: vi.fn(),
			onDirtyChange: vi.fn(),
			onExecutionStarted: vi.fn(),
			onExecutionFinished: vi.fn(),
			onEditorError: vi.fn()
		};
		props.onWorkflowSaved = second;
		Object.assign(props, handlers);
		flushSync();
		expect(frame().iframe).toBe(iframe);

		send(win, { type: 'kilasflow:workflow-saved', workflowId: 'wf-1', revision: 4 });
		send(win, { type: 'kilasflow:workflow-published', workflowId: 'wf-1', versionId: 'v1', revision: 4 });
		send(win, { type: 'kilasflow:dirty-changed', workflowId: 'wf-1', dirty: true });
		send(win, { type: 'kilasflow:execution-started', workflowId: 'wf-1', executionId: 'ex-1' });
		send(win, { type: 'kilasflow:execution-finished', workflowId: 'wf-1', executionId: 'ex-1', status: 'failed' });
		send(win, { type: 'kilasflow:error', workflowId: 'wf-1', code: 'run-failed' });

		expect(first).not.toHaveBeenCalled();
		expect(second).toHaveBeenCalledWith({ type: 'workflow-saved', workflowId: 'wf-1', revision: 4 });
		expect(handlers.onWorkflowPublished).toHaveBeenCalledWith(expect.objectContaining({ versionId: 'v1' }));
		expect(handlers.onDirtyChange).toHaveBeenCalledWith({ type: 'dirty-changed', workflowId: 'wf-1', dirty: true });
		expect(handlers.onExecutionStarted).toHaveBeenCalledWith(expect.objectContaining({ executionId: 'ex-1' }));
		expect(handlers.onExecutionFinished).toHaveBeenCalledWith(expect.objectContaining({ status: 'failed' }));
		expect(handlers.onEditorError).toHaveBeenCalledWith(expect.objectContaining({ code: 'run-failed' }));
		expect(onEvent.mock.calls.map((call) => call[0].type)).toEqual([
			'ready',
			'workflow-saved',
			'workflow-published',
			'dirty-changed',
			'execution-started',
			'execution-finished',
			'error'
		]);
	});

	it('hands a new session for the same workflow to the open frame, and remounts for another workflow', () => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session('t1') });
		const { iframe, win, posted } = frame();
		ready(win);

		props.session = session('t2');
		flushSync();
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);

		props.session = session('t3', 'wf-2');
		flushSync();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-2`);
		// The old frame's listener went with it.
		expect(messageListeners).toBe(1);
	});

	it('hands over a session that changed while the frame was loading, once it is ready', () => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session('t1') });
		const { win, posted } = frame();
		props.session = session('t2');
		flushSync();
		expect(sessionsPosted(posted())).toEqual([]);
		ready(win);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('hands a session held in parent $state to the frame as a cloneable copy, and a write into it in place as a new token', () => {
		const onError = vi.fn();
		const { props } = render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session('t1', 'wf-1', { branding: { colors: { primary: '#123456' }, fonts: ['Inter'] } }),
			onError
		} as Record<string, unknown>);
		const { iframe, win, posted } = frame();
		ready(win);
		expect(onError).not.toHaveBeenCalled();
		expect(posted().find((message) => message.type === 'kilasflow:embed-session')).toMatchObject({
			token: 't1',
			scopes: ['workflow:read', 'workflow:write'],
			branding: { colors: { primary: '#123456' }, fonts: ['Inter'] }
		});

		(props.session as EmbedSessionHandle).token = 't2';
		flushSync();
		(props.session as EmbedSessionHandle).scopes.push('workflow:run');
		flushSync();
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2', 't2']);
		expect(posted().filter((message) => message.type === 'kilasflow:embed-session').at(-1)).toMatchObject({
			scopes: ['workflow:read', 'workflow:write', 'workflow:run']
		});
		expect(onError).not.toHaveBeenCalled();
	});

	it('hands a refreshed session the host keeps in $state to the frame', async () => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session('t1') } as Record<string, unknown>);
		props.refreshSession = async () => props.session as EmbedSessionHandle;
		flushSync();
		const { win, posted } = frame();
		ready(win);
		props.session = session('t2');
		flushSync();
		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		await flush();
		// The refresher answered with the $state proxy itself: still cloneable.
		expect(sessionsPosted(posted())).toEqual(['t1', 't2', 't2']);
	});

	it.each([
		['baseUrl', 'https://other.example', 'https://other.example/embed/wf-1'],
		['workflowId', 'wf-7', `${ORIGIN}/embed/wf-7`],
		['executionId', 'ex 1', `${ORIGIN}/embed/wf-1?execution=ex%201`],
		['locale', 'id', null],
		['frameClass', 'other', null],
		['title', 'Other title', null],
		['allowPopups', true, null],
		['handshakeTimeoutMs', 1234, null],
		['commandTimeoutMs', 4321, null]
	])('remounts the frame when %s changes', (name, value, src) => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session() } as Record<string, unknown>);
		const before = frame().iframe;
		props[name] = value;
		flushSync();
		const after = frame().iframe;
		expect(after).not.toBe(before);
		if (src) expect(after.src).toBe(src);
		expect(document.querySelectorAll('iframe')).toHaveLength(1);
		expect(messageListeners).toBe(1);
	});

	it('opens links in a tab of their own only with allowPopups', () => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session() } as Record<string, unknown>);
		expect(frame().iframe.getAttribute('sandbox')).not.toContain('allow-popups');
		props.allowPopups = true;
		flushSync();
		expect(frame().iframe.getAttribute('sandbox')).toContain('allow-popups allow-popups-to-escape-sandbox');
	});

	it('keeps the frame when only the wrapper class or style changes', () => {
		const { props } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session(), class: 'a' } as Record<string, unknown>);
		const before = frame().iframe;
		props.class = 'b';
		props.style = 'height: 1px';
		flushSync();
		expect(frame().iframe).toBe(before);
		expect(before.parentElement?.className).toBe('b');
	});

	it('refreshes the session once on expiry, using the newest refresher, and hands the new one over', async () => {
		let resolve!: (value: EmbedSessionHandle) => void;
		const stale = vi.fn(async () => session('stale'));
		const refreshSession = vi.fn(() => new Promise<EmbedSessionHandle>((r) => (resolve = r)));
		const onSessionExpiring = vi.fn();
		const { props } = render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session('t1'),
			refreshSession: stale,
			onSessionExpiring
		} as Record<string, unknown>);
		const { iframe, win, posted } = frame();
		ready(win);
		props.refreshSession = refreshSession;
		flushSync();
		expect(frame().iframe).toBe(iframe);

		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		expect(onSessionExpiring).toHaveBeenCalledTimes(1);
		await flush();
		// The second event arrived while the first refresh was in flight.
		expect(refreshSession).toHaveBeenCalledTimes(1);
		expect(stale).not.toHaveBeenCalled();

		resolve(session('t2'));
		await flush();
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('reports a failed refresh through onError', async () => {
		const onError = vi.fn();
		render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session(),
			refreshSession: () => Promise.reject(new Error('backend down')),
			onError
		});
		const { win } = frame();
		ready(win);
		send(win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		await flush();
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: 'backend down' }));
	});

	it('drops a refresh that resolves after unmount', async () => {
		let resolve!: (value: EmbedSessionHandle) => void;
		const onError = vi.fn();
		render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session('t1'),
			refreshSession: () => new Promise<EmbedSessionHandle>((r) => (resolve = r)),
			onError
		});
		const { win, posted } = frame();
		ready(win);
		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		await flush();
		destroy();
		resolve(session('t2'));
		await flush();
		expect(sessionsPosted(posted())).toEqual(['t1']);
		expect(onError).not.toHaveBeenCalled();
	});

	it('reports a refused mount through onError instead of throwing', () => {
		const onError = vi.fn();
		render(KilasFlowEditor, {
			baseUrl: ORIGIN,
			session: session('t', 'wf-1', { embedUrl: '', scopes: ['datastore:read'], datastoreId: 'ds-1' }),
			onError
		});
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('datastore-scoped session') }));
	});

	it('sends commands through bind:this and refuses them once unmounted', async () => {
		const { instance } = render(KilasFlowEditor, { baseUrl: ORIGIN, session: session() });
		const editor = instance as unknown as KilasFlowEditorHandle;
		const { win, posted, iframe } = frame();
		expect(editor.getIframe()).toBe(iframe);
		await expect(editor.save()).rejects.toThrow(/not ready yet/);

		ready(win);
		const ran = editor.run();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'run' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: true, executionId: 'ex-1', status: 'succeeded' });
		await expect(ran).resolves.toEqual({ ok: true, executionId: 'ex-1', status: 'succeeded' });

		const focused = editor.focusNode('n1');
		const focusCommand = posted().filter((message) => message.type === 'kilasflow:command').at(-1)!;
		expect(focusCommand).toMatchObject({ command: 'focusNode', nodeId: 'n1' });
		send(win, { type: 'kilasflow:command-result', requestId: focusCommand.requestId, ok: true });
		await expect(focused).resolves.toEqual({ ok: true });

		destroy();
		expect(editor.getIframe()).toBeNull();
		await expect(editor.save()).rejects.toThrow('<KilasFlowEditor> is not mounted, so save() has nothing to answer it.');
	});
});

describe('<KilasFlowExecutions> (Svelte)', () => {
	it('opens the run list with its filters, reports the selected run and remounts only for new filter values', () => {
		const onExecutionSelected = vi.fn();
		const { props, instance } = render(KilasFlowExecutions, {
			baseUrl: ORIGIN,
			session: session(),
			filters: { status: 'failed', trigger: 'webhook' },
			onExecutionSelected
		} as Record<string, unknown>);
		const { iframe, win } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=failed&trigger=webhook`);
		expect(iframe.title).toBe('Workflow runs');
		expect(iframe.parentElement?.dataset.kilasflow).toBe('executions');
		expect((instance as unknown as KilasFlowExecutionsHandle).getIframe()).toBe(iframe);
		ready(win);
		send(win, { type: 'kilasflow:execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });
		expect(onExecutionSelected).toHaveBeenCalledWith({ type: 'execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });

		// A new object with the same values is the same frame.
		props.filters = { status: 'failed', trigger: 'webhook' };
		props.onEvent = () => {};
		flushSync();
		expect(frame().iframe).toBe(iframe);

		props.filters = { status: 'succeeded', trigger: '' };
		flushSync();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=succeeded`);
		expect(messageListeners).toBe(1);
	});

	it('ignores an executionId it does not take', () => {
		const { props } = render(KilasFlowExecutions, { baseUrl: ORIGIN, session: session() } as Record<string, unknown>);
		const before = frame().iframe;
		props.executionId = 'ex-1';
		flushSync();
		expect(frame().iframe).toBe(before);
	});
});

function datastoreSession(token = 'kfe1.d.s', table = 'ds-1', extra: Partial<EmbedSessionHandle> = {}): EmbedSessionHandle {
	return session(token, 'unused', {
		embedUrl: `/embed/datastores/${table}`,
		scopes: ['datastore:read', 'datastore:write'],
		datastoreId: table,
		...extra
	});
}

describe('<KilasFlowDatastore> (Svelte)', () => {
	it('mounts the grid on the session table and removes it, and its listener, on unmount', () => {
		render(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession(), class: 'shell', frameClass: 'grid' });
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-1`);
		expect(iframe.className).toBe('grid');
		expect(iframe.parentElement?.className).toBe('shell');
		expect(iframe.parentElement?.getAttribute('data-kilasflow')).toBe('datastore');
		expect(iframe.getAttribute('sandbox')).toContain('allow-downloads');
		expect(messageListeners).toBe(1);

		destroy();
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
		expect(messageListeners).toBe(0);
	});

	it('routes grid events to onEvent and the newest typed callbacks without remounting', () => {
		const first = vi.fn();
		const { props } = render(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession(), onRowsChanged: first } as Record<string, unknown>);
		const { iframe, win } = frame();
		const onRowsChanged = vi.fn();
		const onGridError = vi.fn();
		const onEvent = vi.fn();
		props.onRowsChanged = onRowsChanged;
		props.onGridError = onGridError;
		props.onEvent = onEvent;
		flushSync();
		expect(frame().iframe).toBe(iframe);

		ready(win);
		send(win, { type: 'kilasflow:rows-changed', datastoreId: 'ds-1', change: 'imported', count: 12 });
		send(win, { type: 'kilasflow:error', datastoreId: 'ds-1', code: 'not-found' });
		expect(first).not.toHaveBeenCalled();
		expect(onRowsChanged).toHaveBeenCalledWith({ type: 'rows-changed', datastoreId: 'ds-1', change: 'imported', count: 12 });
		expect(onGridError).toHaveBeenCalledWith(expect.objectContaining({ code: 'not-found' }));
		expect(onEvent.mock.calls.map((call) => call[0].type)).toEqual(['ready', 'rows-changed', 'error']);
	});

	it('hands a $state session for the same table over as a copy, and remounts for another table', () => {
		const onError = vi.fn();
		const { props } = render(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession('t1'), onError } as Record<string, unknown>);
		const { iframe, win, posted } = frame();
		ready(win);

		(props.session as EmbedSessionHandle).token = 't2';
		flushSync();
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
		expect(onError).not.toHaveBeenCalled();

		props.session = datastoreSession('t3', 'ds-2');
		flushSync();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-2`);
		expect(messageListeners).toBe(1);
	});

	it('refreshes an expiring session once and hands the new one to the grid', async () => {
		const refreshSession = vi.fn(async () => datastoreSession('t2'));
		render(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession('t1'), refreshSession });
		const { win, posted } = frame();
		ready(win);
		send(win, { type: 'kilasflow:session-expiring', datastoreId: 'ds-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', datastoreId: 'ds-1' });
		await flush();
		expect(refreshSession).toHaveBeenCalledTimes(1);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('reports a workflow session through onError instead of mounting', () => {
		const onError = vi.fn();
		render(KilasFlowDatastore, { baseUrl: ORIGIN, session: session(), onError });
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('needs a datastore session') }));
	});

	it('sends refresh through bind:this and refuses it once unmounted', async () => {
		const { instance } = render(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession() });
		const grid = instance as unknown as KilasFlowDatastoreHandle;
		const { win, posted, iframe } = frame();
		expect(grid.getIframe()).toBe(iframe);
		await expect(grid.refresh()).rejects.toThrow(/not ready yet/);

		ready(win);
		const refreshed = grid.refresh();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'refresh' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: true });
		await expect(refreshed).resolves.toEqual({ ok: true });

		destroy();
		expect(grid.getIframe()).toBeNull();
		await expect(grid.refresh()).rejects.toThrow('<KilasFlowDatastore> is not mounted, so refresh() has nothing to answer it.');
	});
});
