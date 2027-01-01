import { act, createRef, StrictMode, type ReactNode } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';

import {
	KilasFlowDatastore,
	KilasFlowEditor,
	KilasFlowExecutions,
	type EmbedSessionHandle,
	type KilasFlowDatastoreHandle,
	type KilasFlowEditorHandle
} from '../src/index.js';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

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

let root: Root | null = null;
let host: HTMLDivElement;

function render(node: ReactNode) {
	if (!root) {
		host = document.createElement('div');
		document.body.appendChild(host);
		root = createRoot(host);
	}
	act(() => root!.render(node));
}

/**
 * The mounted iframe with a stand-in window: `contentWindow` is not writable
 * on a jsdom iframe, and what matters is what the SDK posts to it.
 */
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
	act(() => {
		window.dispatchEvent(new MessageEvent('message', { origin: ORIGIN, source: win, data }));
	});
}

const ready = (win: Window) => send(win, { type: 'kilasflow:embed-ready', protocol: 2 });
const sessionsPosted = (posted: Record<string, unknown>[]) =>
	posted.filter((message) => message.type === 'kilasflow:embed-session').map((message) => message.token);

afterEach(() => {
	if (root) act(() => root!.unmount());
	root = null;
	document.body.replaceChildren();
	vi.restoreAllMocks();
});

describe('<KilasFlowEditor>', () => {
	it('mounts one sandboxed frame on the session workflow and removes it on unmount', () => {
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session()} className="shell" frameClassName="frame" />);
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1`);
		expect(iframe.className).toBe('frame');
		expect(iframe.parentElement?.className).toBe('shell');
		expect(iframe.getAttribute('sandbox')).toContain('allow-scripts');

		act(() => root!.unmount());
		root = null;
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
	});

	it('leaves exactly one frame and one listener under StrictMode', () => {
		const onReady = vi.fn();
		render(
			<StrictMode>
				<KilasFlowEditor baseUrl={ORIGIN} session={session()} onReady={onReady} />
			</StrictMode>
		);
		const { win, posted } = frame();
		ready(win);
		expect(onReady).toHaveBeenCalledTimes(1);
		expect(sessionsPosted(posted())).toEqual(['kfe1.a.b']);
	});

	it('routes every event to onEvent and to its typed callback, reading the newest callbacks', () => {
		const first = vi.fn();
		const onEvent = vi.fn();
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session()} onWorkflowSaved={first} onEvent={onEvent} />);
		const { iframe, win } = frame();
		ready(win);

		const second = vi.fn();
		const onDirty = vi.fn();
		const onExecutionFinished = vi.fn();
		const onEditorError = vi.fn();
		render(
			<KilasFlowEditor
				baseUrl={ORIGIN}
				session={session()}
				onWorkflowSaved={second}
				onDirtyChange={onDirty}
				onExecutionFinished={onExecutionFinished}
				onEditorError={onEditorError}
				onEvent={onEvent}
			/>
		);
		// New callbacks did not remount the frame.
		expect(frame().iframe).toBe(iframe);

		send(win, { type: 'kilasflow:workflow-saved', workflowId: 'wf-1', revision: 4 });
		send(win, { type: 'kilasflow:dirty-changed', workflowId: 'wf-1', dirty: true });
		send(win, { type: 'kilasflow:execution-finished', workflowId: 'wf-1', executionId: 'ex-1', status: 'succeeded' });
		send(win, { type: 'kilasflow:error', workflowId: 'wf-1', code: 'save-failed' });

		expect(first).not.toHaveBeenCalled();
		expect(second).toHaveBeenCalledWith({ type: 'workflow-saved', workflowId: 'wf-1', revision: 4 });
		expect(onDirty).toHaveBeenCalledWith({ type: 'dirty-changed', workflowId: 'wf-1', dirty: true });
		expect(onExecutionFinished).toHaveBeenCalledWith(expect.objectContaining({ executionId: 'ex-1', status: 'succeeded' }));
		expect(onEditorError).toHaveBeenCalledWith(expect.objectContaining({ code: 'save-failed' }));
		expect(onEvent.mock.calls.map((call) => call[0].type)).toEqual(['ready', 'workflow-saved', 'dirty-changed', 'execution-finished', 'error']);
	});

	it('hands a new session for the same workflow to the open frame without a reload', () => {
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t1')} />);
		const { iframe, win, posted } = frame();
		ready(win);

		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t2')} />);
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('hands over a session that changed while the frame was still loading, once it is ready', () => {
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t1')} />);
		const { win, posted } = frame();
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t2')} />);
		expect(sessionsPosted(posted())).toEqual([]);

		ready(win);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('remounts the frame for a session minted for another workflow', () => {
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t1', 'wf-1')} />);
		const before = frame().iframe;
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t2', 'wf-2')} />);
		const after = frame().iframe;
		expect(after).not.toBe(before);
		expect(after.src).toBe(`${ORIGIN}/embed/wf-2`);
	});

	it('hands allowPopups to every frame, and remounts when it changes', () => {
		for (const Component of [KilasFlowEditor, KilasFlowExecutions]) {
			render(<Component baseUrl={ORIGIN} session={session()} />);
			const before = frame().iframe;
			expect(before.getAttribute('sandbox')).not.toContain('allow-popups');
			render(<Component baseUrl={ORIGIN} session={session()} allowPopups={false} />);
			expect(frame().iframe).toBe(before);
			render(<Component baseUrl={ORIGIN} session={session()} allowPopups />);
			expect(frame().iframe).not.toBe(before);
			expect(frame().iframe.getAttribute('sandbox')).toContain('allow-popups allow-popups-to-escape-sandbox');
		}
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession()} allowPopups />);
		expect(frame().iframe.getAttribute('sandbox')).toContain('allow-popups allow-popups-to-escape-sandbox');
	});

	it('refreshes the session once when it is expiring, and hands the new one over', async () => {
		let resolve!: (value: EmbedSessionHandle) => void;
		const refreshSession = vi.fn(() => new Promise<EmbedSessionHandle>((r) => (resolve = r)));
		const onSessionExpiring = vi.fn();
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session('t1')} refreshSession={refreshSession} onSessionExpiring={onSessionExpiring} />);
		const { win, posted } = frame();
		ready(win);

		send(win, { type: 'kilasflow:session-expiring', workflowId: 'wf-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		expect(onSessionExpiring).toHaveBeenCalledTimes(1);
		await act(async () => {
			await Promise.resolve();
		});
		// The second event arrived while the first refresh was in flight.
		expect(refreshSession).toHaveBeenCalledTimes(1);

		await act(async () => {
			resolve(session('t2'));
			await Promise.resolve();
		});
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('reports a refresh that failed through onError', async () => {
		const onError = vi.fn();
		const refreshSession = vi.fn(async () => {
			throw new Error('backend down');
		});
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session()} refreshSession={refreshSession} onError={onError} />);
		const { win } = frame();
		ready(win);
		send(win, { type: 'kilasflow:unauthorized', workflowId: 'wf-1' });
		await act(async () => {
			await new Promise((r) => setTimeout(r, 0));
		});
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: 'backend down' }));
	});

	it('reports a refused mount through onError instead of throwing out of the tree', () => {
		const onError = vi.fn();
		render(
			<KilasFlowEditor
				baseUrl={ORIGIN}
				session={session('t', 'wf-1', { embedUrl: '', scopes: ['datastore:read'], datastoreId: 'ds-1' })}
				onError={onError}
			/>
		);
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('datastore-scoped session') }));
	});

	it('sends commands through its ref and resolves them with the frame answer', async () => {
		const ref = createRef<KilasFlowEditorHandle>();
		render(<KilasFlowEditor ref={ref} baseUrl={ORIGIN} session={session()} />);
		const { win, posted, iframe } = frame();
		expect(ref.current?.iframe).toBe(iframe);
		await expect(ref.current!.save()).rejects.toThrow(/not ready yet/);

		ready(win);
		const saved = ref.current!.save();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'save' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: true, saved: true, dirty: false, revision: 5 });
		await expect(saved).resolves.toEqual({ ok: true, saved: true, dirty: false, revision: 5 });

		const focused = ref.current!.focusNode('n1');
		const focusCommand = posted().filter((message) => message.type === 'kilasflow:command').at(-1)!;
		expect(focusCommand).toMatchObject({ command: 'focusNode', nodeId: 'n1' });
		send(win, { type: 'kilasflow:command-result', requestId: focusCommand.requestId, ok: true });
		await expect(focused).resolves.toEqual({ ok: true });

		act(() => root!.unmount());
		root = null;
		expect(ref.current).toBeNull();
	});

	it('opens a run trace with executionId', () => {
		render(<KilasFlowEditor baseUrl={ORIGIN} session={session()} executionId="ex 1" locale="id" />);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-1?execution=ex%201`);
	});
});

describe('<KilasFlowExecutions>', () => {
	it('opens the run list with its filters and reports the run the reader opens', () => {
		const onExecutionSelected = vi.fn();
		render(<KilasFlowExecutions baseUrl={ORIGIN} session={session()} filters={{ status: 'failed', trigger: 'webhook' }} onExecutionSelected={onExecutionSelected} />);
		const { iframe, win } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=failed&trigger=webhook`);
		expect(iframe.title).toBe('Workflow runs');
		ready(win);
		send(win, { type: 'kilasflow:execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });
		expect(onExecutionSelected).toHaveBeenCalledWith({ type: 'execution-selected', workflowId: 'wf-1', executionId: 'ex-9' });
	});

	it('remounts when the filters change and keeps the frame when only callbacks do', () => {
		render(<KilasFlowExecutions baseUrl={ORIGIN} session={session()} filters={{ status: 'failed' }} onEvent={() => {}} />);
		const first = frame().iframe;
		render(<KilasFlowExecutions baseUrl={ORIGIN} session={session()} filters={{ status: 'failed' }} onEvent={() => {}} />);
		expect(frame().iframe).toBe(first);
		render(<KilasFlowExecutions baseUrl={ORIGIN} session={session()} filters={{ status: 'succeeded' }} />);
		expect(frame().iframe).not.toBe(first);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/wf-1/executions?status=succeeded`);
	});
});

describe('frameWorkflow', () => {
	it('reads the workflow from an editor or run-list URL, never from the data table grid URL', async () => {
		// core.ts is shared byte for byte with sdk-vue (make wrappers-core-check),
		// so this covers both wrappers' frame identity.
		const { frameWorkflow } = await import('../src/core.js');
		expect(frameWorkflow(undefined, session('t', 'wf-1'))).toBe('wf-1');
		expect(frameWorkflow(undefined, session('t', 'wf-1', { embedUrl: '/embed/wf%201/executions' }))).toBe('wf 1');
		expect(frameWorkflow('wf-9', session('t', 'wf-1'))).toBe('wf-9');
		expect(frameWorkflow(undefined, session('t', 'x', { embedUrl: '/embed/datastores/ds-1', datastoreId: 'ds-1' }))).toBe('');
		expect(frameWorkflow(undefined, undefined)).toBe('');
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

describe('<KilasFlowDatastore>', () => {
	it('mounts the grid on the session table with the download sandbox, and removes it on unmount', () => {
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession()} className="shell" frameClassName="grid" locale="id" />);
		const { iframe } = frame();
		expect(iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-1`);
		expect(iframe.className).toBe('grid');
		expect(iframe.title).toBe('Data table');
		expect(iframe.parentElement?.getAttribute('data-kilasflow')).toBe('datastore');
		expect(iframe.getAttribute('sandbox')).toContain('allow-downloads');

		act(() => root!.unmount());
		root = null;
		expect(document.querySelectorAll('iframe')).toHaveLength(0);
	});

	it('routes grid events to onEvent and the typed callbacks, reading the newest callbacks', () => {
		const first = vi.fn();
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession()} onRowsChanged={first} />);
		const { iframe, win } = frame();
		const onReady = vi.fn();
		const onRowsChanged = vi.fn();
		const onGridError = vi.fn();
		const onEvent = vi.fn();
		render(
			<KilasFlowDatastore
				baseUrl={ORIGIN}
				session={datastoreSession()}
				onReady={onReady}
				onRowsChanged={onRowsChanged}
				onGridError={onGridError}
				onEvent={onEvent}
			/>
		);
		expect(frame().iframe).toBe(iframe);

		ready(win);
		send(win, { type: 'kilasflow:rows-changed', datastoreId: 'ds-1', change: 'inserted', count: 1 });
		send(win, { type: 'kilasflow:error', datastoreId: 'ds-1', code: 'write-failed' });

		expect(first).not.toHaveBeenCalled();
		expect(onReady).toHaveBeenCalledWith(expect.objectContaining({ type: 'ready', datastoreId: 'ds-1' }));
		expect(onRowsChanged).toHaveBeenCalledWith({ type: 'rows-changed', datastoreId: 'ds-1', change: 'inserted', count: 1 });
		expect(onGridError).toHaveBeenCalledWith(expect.objectContaining({ code: 'write-failed' }));
		expect(onEvent.mock.calls.map((call) => call[0].type)).toEqual(['ready', 'rows-changed', 'error']);
	});

	it('swaps a new session for the same table in place and remounts for another table', () => {
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession('t1')} />);
		const { iframe, win, posted } = frame();
		ready(win);
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession('t2')} />);
		expect(frame().iframe).toBe(iframe);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);

		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession('t3', 'ds-2')} />);
		expect(frame().iframe).not.toBe(iframe);
		expect(frame().iframe.src).toBe(`${ORIGIN}/embed/datastores/ds-2`);
	});

	it('refreshes an expiring session once and hands the new one to the grid', async () => {
		const refreshSession = vi.fn(async () => datastoreSession('t2'));
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={datastoreSession('t1')} refreshSession={refreshSession} />);
		const { win, posted } = frame();
		ready(win);
		send(win, { type: 'kilasflow:session-expiring', datastoreId: 'ds-1', expiresAt: 'soon' });
		send(win, { type: 'kilasflow:unauthorized', datastoreId: 'ds-1' });
		await act(async () => {
			await new Promise((r) => setTimeout(r, 0));
		});
		expect(refreshSession).toHaveBeenCalledTimes(1);
		expect(sessionsPosted(posted())).toEqual(['t1', 't2']);
	});

	it('refuses a workflow session through onError instead of mounting an editor', () => {
		const onError = vi.fn();
		render(<KilasFlowDatastore baseUrl={ORIGIN} session={session()} onError={onError} />);
		expect(host.querySelectorAll('iframe')).toHaveLength(0);
		expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('needs a datastore session') }));
	});

	it('sends refresh through its ref and resolves it with the grid answer', async () => {
		const ref = createRef<KilasFlowDatastoreHandle>();
		render(<KilasFlowDatastore ref={ref} baseUrl={ORIGIN} session={datastoreSession()} />);
		const { win, posted, iframe } = frame();
		expect(ref.current?.iframe).toBe(iframe);
		ready(win);
		const refreshed = ref.current!.refresh();
		const command = posted().find((message) => message.type === 'kilasflow:command')!;
		expect(command).toMatchObject({ command: 'refresh' });
		send(win, { type: 'kilasflow:command-result', requestId: command.requestId, ok: true });
		await expect(refreshed).resolves.toEqual({ ok: true });

		act(() => root!.unmount());
		root = null;
		expect(ref.current).toBeNull();
	});
});

describe('frameDatastore', () => {
	it('reads the table from the session, its grid URL or the prop, never from an editor URL', async () => {
		const { frameDatastore } = await import('../src/core.js');
		expect(frameDatastore(undefined, datastoreSession('t', 'ds-1'))).toBe('ds-1');
		expect(frameDatastore(undefined, datastoreSession('t', 'ds-1', { datastoreId: undefined, embedUrl: '/embed/datastores/ds%202' }))).toBe('ds 2');
		expect(frameDatastore('ds-9', datastoreSession('t', 'ds-1'))).toBe('ds-9');
		expect(frameDatastore(undefined, session('t', 'wf-1'))).toBe('');
		expect(frameDatastore(undefined, undefined)).toBe('');
	});
});

