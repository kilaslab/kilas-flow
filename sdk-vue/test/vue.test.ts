import { createApp, h, nextTick, reactive, ref, type App } from 'vue';
import { afterEach, describe, expect, it, vi } from 'vitest';

import {
	KilasFlowDatastore,
	KilasFlowEditor,
	KilasFlowExecutions,
	type EmbedSessionHandle,
	type KilasFlowDatastoreExposed,
	type KilasFlowEditorExposed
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

let app: App | null = null;
let host: HTMLDivElement;

function mount(render: () => ReturnType<typeof h>) {
	host = document.createElement('div');
	document.body.appendChild(host);
	app = createApp({ render });
	app.mount(host);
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

afterEach(() => {
	app?.unmount();
	app = null;
	document.body.replaceChildren();
	vi.restoreAllMocks();
});

describe('<KilasFlowEditor> (Vue)', () => {
	it('mounts one sandboxed frame on the session workflow and removes it on unmount', () => {
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: session(), class: 'shell', frameClass: 'frame' }));
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1`);
		expect(iframe.className).toBe('frame');
		expect(iframe.parentElement?.className).toBe('shell');

		app!.unmount();
		app = null;
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
	});

	it('emits every event as `event` and under its own name', () => {
		const handlers = {
			onEvent: vi.fn(),
			onReady: vi.fn(),
			onWorkflowSaved: vi.fn(),
			onWorkflowPublished: vi.fn(),
			onDirtyChanged: vi.fn(),
			onExecutionStarted: vi.fn(),
			onExecutionFinished: vi.fn(),
			onEditorError: vi.fn()
		};
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: session(), ...handlers }));
		const { win } = frame();
		ready(win);
		send(win, { type: 'kilasflow:workflow-saved', workflowId: 'wf-1', revision: 4 });
		send(win, { type: 'kilasflow:workflow-published', workflowId: 'wf-1', versionId: 'v1', revision: 4 });
		send(win, { type: 'kilasflow:dirty-changed', workflowId: 'wf-1', dirty: true });
		send(win, { type: 'kilasflow:execution-started', workflowId: 'wf-1', executionId: 'ex-1' });
		send(win, { type: 'kilasflow:execution-finished', workflowId: 'wf-1', executionId: 'ex-1', status: 'failed' });
		send(win, { type: 'kilasflow:error', workflowId: 'wf-1', code: 'run-failed' });

		expect(handlers.onReady).toHaveBeenCalledWith({ type: 'ready', workflowId: 'wf-1', protocol: 2 });
		expect(handlers.onWorkflowSaved).toHaveBeenCalledWith({ type: 'workflow-saved', workflowId: 'wf-1', revision: 4 });
		expect(handlers.onWorkflowPublished).toHaveBeenCalledWith(expect.objectContaining({ versionId: 'v1' }));
		expect(handlers.onDirtyChanged).toHaveBeenCalledWith(expect.objectContaining({ dirty: true }));
		expect(handlers.onExecutionStarted).toHaveBeenCalledWith(expect.objectContaining({ executionId: 'ex-1' }));
		expect(handlers.onExecutionFinished).toHaveBeenCalledWith(expect.objectContaining({ status: 'failed' }));
		expect(handlers.onEditorError).toHaveBeenCalledWith(expect.objectContaining({ code: 'run-failed' }));
		expect(handlers.onEvent).toHaveBeenCalledTimes(7);
	});

	it('hands a new session to the open frame and remounts only for another workflow', async () => {
		const state = reactive({ session: session('t1') });
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: state.session }));
		const { iframe, win, posted } = frame();
		ready(win);

		state.session = session('t2');
		await nextTick();
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);

		state.session = session('t3', 'wf-2');
		await nextTick();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-2`);
	});

	it('hands allowPopups to every frame, and remounts when it changes', async () => {
		const state = reactive({ allowPopups: false });
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: session(), allowPopups: state.allowPopups }));
		const { iframe } = frame();
		expect(iframe.getAttribute('sandbox')).not.toContain('allow-popups');
		state.allowPopups = true;
		await nextTick();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.getAttribute('sandbox')).toContain('allow-popups allow-popups-to-escape-sandbox');
	});

	it('hands a session held in reactive state to the frame as a cloneable copy', async () => {
		const onError = vi.fn();
		const state = reactive({ session: session('t1', 'wf-1', { branding: { colors: { primary: '#123456' }, fonts: ['Inter'] } }) });
		const live = ref(session('t2'));
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: state.session, refreshSession: () => live.value, onError }));
		const { win, posted } = frame();
		ready(win);
		expect(onError).not.toHaveBeenCalled();
		expect(posted().find((message) => message.type === 'kilasflow:embed-session')).toMatchObject({
			token: 't1',
			scopes: ['workflow:read', 'workflow:write'],
			branding: { colors: { primary: '#123456' }, fonts: ['Inter'] }
		});

		// A new reactive session from the parent, and one a refresher returns
		// straight out of a ref: both arrive as proxies.
		state.session = reactive(session('t3'));
		await nextTick();
		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		await flush();
		expect(sessionsPosted(posted())).toEqual(['t1', 't3', 't2']);
		expect(onError).not.toHaveBeenCalled();
	});

	it('hands over a session that changed while the frame was loading, once it is ready', async () => {
		const state = reactive({ session: session('t1') });
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: state.session }));
		const { win, posted } = frame();
		state.session = session('t2');
		await nextTick();
		expect(sessionsPosted(posted())).toEqual([]);
		ready(win);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('refreshes the session once on expiry and reports a failed refresh as `error`', async () => {
		const refreshSession = vi.fn(async () => session('t2'));
		mount(() => h(KilasFlowEditor, { baseUrl: ORIGIN, session: session('t1'), refreshSession }));
		const { win, posted } = frame();
		ready(win);
		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		await flush();
		expect(refreshSession).toHaveBeenCalledTimes(1);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);

		app!.unmount();
		const onError = vi.fn();
		mount(() =>
			h(KilasFlowEditor, {
				baseUrl: ORIGIN,
				session: session(),
				refreshSession: () => Promise.reject(new Error('backend down')),
				onError
			})
		);
		const second = frame();
		ready(second.win);
		send(second.win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		await flush();
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: 'backend down' }));
	});

	it('reports a refused mount as `error`', () => {
		const onError = vi.fn();
		mount(() =>
			h(KilasFlowEditor, {
				baseUrl: ORIGIN,
				session: session('t', 'wf-1', { embedUrl: '', scopes: ['datastore:read'] }),
				onError
			})
		);
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('datastore-scoped session') }));
	});

	it('exposes save, run and focusNode on a template ref', async () => {
		const editor = ref<KilasFlowEditorExposed | null>(null);
		mount(() => h(KilasFlowEditor, { ref: editor, baseUrl: ORIGIN, session: session() }));
		const { win, posted, iframe } = frame();
		expect(editor.value?.iframe).toBe(iframe);
		ready(win);

		const ran = editor.value!.run();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'run' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: true, executionId: 'ex-1', status: 'succeeded' });
		await expect(ran).resolves.toEqual({ ok: true, executionId: 'ex-1', status: 'succeeded' });
	});
});

describe('<KilasFlowExecutions> (Vue)', () => {
	it('opens the run list with its filters, emits the selected run and remounts on a filter change', async () => {
		const state = reactive({ filters: { status: 'failed', trigger: 'webhook' } });
		const onExecutionSelected = vi.fn();
		mount(() => h(KilasFlowExecutions, { baseUrl: ORIGIN, session: session(), filters: state.filters, onExecutionSelected }));
		const { iframe, win } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=failed&trigger=webhook`);
		ready(win);
		send(win, { type: 'kilasflow:execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });
		expect(onExecutionSelected).toHaveBeenCalledWith({ type: 'execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });

		state.filters = { status: 'succeeded', trigger: '' };
		await nextTick();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=succeeded`);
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

describe('<KilasFlowDatastore> (Vue)', () => {
	it('mounts the grid on the session table and removes it on unmount', () => {
		mount(() => h(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession(), class: 'shell', frameClass: 'grid' }));
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-1`);
		expect(iframe.className).toBe('grid');
		expect(iframe.parentElement?.className).toBe('shell');
		expect(iframe.getAttribute('sandbox')).toContain('allow-downloads');

		app!.unmount();
		app = null;
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
	});

	it('emits every grid event as `event` and under its own name', () => {
		const handlers = {
			onEvent: vi.fn(),
			onReady: vi.fn(),
			onRowsChanged: vi.fn(),
			onSessionExpiring: vi.fn(),
			onUnauthorized: vi.fn(),
			onGridError: vi.fn()
		};
		mount(() => h(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession(), ...handlers }));
		const { win } = frame();
		ready(win);
		send(win, { type: 'kilasflow:rows-changed', datastoreId: 'ds-1', change: 'deleted', count: 3 });
		send(win, { type: 'kilasflow:session-expiring', datastoreId: 'ds-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', datastoreId: 'ds-1' });
		send(win, { type: 'kilasflow:error', datastoreId: 'ds-1', code: 'load-failed' });

		expect(handlers.onReady).toHaveBeenCalledWith(expect.objectContaining({ datastoreId: 'ds-1' }));
		expect(handlers.onRowsChanged).toHaveBeenCalledWith({ type: 'rows-changed', datastoreId: 'ds-1', change: 'deleted', count: 3 });
		expect(handlers.onSessionExpiring).toHaveBeenCalledTimes(1);
		expect(handlers.onUnauthorized).toHaveBeenCalledTimes(1);
		expect(handlers.onGridError).toHaveBeenCalledWith(expect.objectContaining({ code: 'load-failed' }));
		expect(handlers.onEvent.mock.calls.map((call) => call[0].type)).toEqual([
			'ready',
			'rows-changed',
			'session-expiring',
			'unauthorized',
			'error'
		]);
	});

	it('hands a reactive session for the same table over as a copy, and remounts for another table', async () => {
		const onError = vi.fn();
		const state = reactive({ session: datastoreSession('t1') });
		mount(() => h(KilasFlowDatastore, { baseUrl: ORIGIN, session: state.session, onError }));
		const { iframe, win, posted } = frame();
		ready(win);

		state.session = reactive(datastoreSession('t2'));
		await nextTick();
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
		expect(onError).not.toHaveBeenCalled();

		state.session = datastoreSession('t3', 'ds-2');
		await nextTick();
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-2`);
	});

	it('refreshes an expiring session once and reports a refused mount as `error`', async () => {
		const refreshSession = vi.fn(async () => datastoreSession('t2'));
		mount(() => h(KilasFlowDatastore, { baseUrl: ORIGIN, session: datastoreSession('t1'), refreshSession }));
		const { win, posted } = frame();
		ready(win);
		send(win, { type: 'kilasflow:session-expiring', datastoreId: 'ds-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', datastoreId: 'ds-1' });
		await flush();
		expect(refreshSession).toHaveBeenCalledTimes(1);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);

		app!.unmount();
		const onError = vi.fn();
		mount(() => h(KilasFlowDatastore, { baseUrl: ORIGIN, session: session(), onError }));
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('needs a datastore session') }));
	});

	it('exposes refresh on a template ref', async () => {
		const grid = ref<KilasFlowDatastoreExposed | null>(null);
		mount(() => h(KilasFlowDatastore, { ref: grid, baseUrl: ORIGIN, session: datastoreSession() }));
		const { win, posted, iframe } = frame();
		expect(grid.value?.iframe).toBe(iframe);
		ready(win);

		const refreshed = grid.value!.refresh();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'refresh' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: false, code: 'refresh-failed' });
		await expect(refreshed).resolves.toEqual({ ok: false, code: 'refresh-failed' });
	});
});
