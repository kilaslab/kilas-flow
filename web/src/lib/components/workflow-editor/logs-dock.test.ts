import { render } from 'svelte/server';
import { afterEach, describe, expect, it } from 'vitest';

import type { Definition, ExecutionResource, Node } from '#lib/api/generated/models/index.js';
import { AiLog } from '#lib/workflow-editor/ai-log.svelte.js';
import { ChatSession, type ChatMessage } from '#lib/workflow-editor/chat-session.svelte.js';
import { CopyFeedback } from '#lib/workflow-editor/copy-feedback.svelte.js';
import { dockLayout } from '#lib/workflow-editor/logs-dock.svelte.js';
import { RunLog } from '#lib/workflow-editor/run-log.svelte.js';

import ChatColumn from './chat-column.svelte';
import LogsDock from './logs-dock.svelte';

/**
 * The dock under the canvas and its Chat column, rendered on the server as
 * workflow-title.test.ts and the panel tests do: what is pinned is which
 * controls exist, what they are called and what they show for a given state.
 * The behaviour behind them is ChatSession's, CopyFeedback's and the dock
 * layout's, whose own tests drive it; the browser half is
 * e2e/tests/canvas-chat-dock.spec.ts.
 */

const NODES: Node[] = [
	{ id: 'chat', name: 'When chat message received', type: 'kilasflow.chatTrigger', typeVersion: 1, position: { x: 0, y: 0 } },
	{ id: 'agent', name: 'Sales agent', type: 'kilasflow.agent', typeVersion: 1, position: { x: 240, y: 0 } }
];

const SET: Definition = {
	category: 'data',
	displayName: 'Set',
	group: ['transform'],
	inputs: [],
	outputs: [],
	parameters: [],
	sharedSettings: [],
	source: 'builtin',
	type: 'kilasflow.agent',
	version: 1
};

function clean(body: string): string {
	return body.replace(/<!--.*?-->/g, '');
}

function dock(extra: Record<string, unknown> = {}): string {
	const props = {
		chatTriggerId: 'chat',
		chatNodes: NODES.map((node) => ({ id: node.id, name: node.name })),
		onSendChat: async () => {
			throw new Error('not sent in a render');
		},
		aiLog: new AiLog(),
		runLog: new RunLog(),
		nodes: NODES,
		definitions: [SET],
		nodeName: (id: string) => (id === 'gone' ? 'Deleted step' : id),
		onSelectNode: () => {},
		...extra
	};
	return clean(render(LogsDock, { props }).body);
}

/** The opening tag of the first element carrying `attribute`. */
function tag(body: string, attribute: string): string {
	return new RegExp(`<[a-z]+[^>]*${attribute}[^>]*>`).exec(body)?.[0] ?? '';
}

describe('the dock under the canvas', () => {
	afterEach(() => {
		dockLayout.open = false;
	});

	it('is its header strip while collapsed: both column titles and a chevron that opens it', () => {
		const body = dock();

		expect(body).toContain('data-testid="logs-dock"');
		expect(body).toContain('>Chat<');
		expect(body).toContain('>Logs<');
		expect(tag(body, 'data-testid="logs-dock-toggle"')).toContain('aria-expanded="false"');
		expect(tag(body, 'data-testid="logs-dock-toggle"')).toContain('title="Expand the panel"');
		expect(body).not.toContain('data-testid="workflow-chat-session"');
		expect(body).not.toContain('id="logs-dock-body"');
		expect(body).not.toContain('data-testid="logs-dock-resize"');
	});

	it('open, shows the session chip, the reset, both resize handles, the chat and the empty logs', () => {
		dockLayout.open = true;
		const body = dock();

		const chip = tag(body, 'data-testid="workflow-chat-session"');
		const id = /title="([0-9a-f-]{36})"/.exec(chip)?.[1];
		expect(id).toBeDefined();
		// The accessible name starts with the visible label (WCAG 2.5.3); the
		// whole id is the tooltip and what a click copies.
		expect(chip).toContain(`aria-label="Session ${id!.slice(0, 5)}…, copy the full session ID"`);
		expect(body).toContain(`Session ${id!.slice(0, 5)}…`);
		expect(body).not.toContain('data-testid="workflow-chat-session-copied"');
		expect(tag(body, 'data-testid="workflow-chat-new"')).toContain('aria-label="Reset session"');

		const height = tag(body, 'data-testid="logs-dock-resize"');
		expect(height).toContain('role="separator"');
		expect(height).toContain('aria-orientation="horizontal"');
		expect(height).toContain('aria-valuenow="320"');
		expect(height).toContain('tabindex="0"');
		expect(tag(body, 'data-testid="logs-dock-split"')).toContain('aria-valuenow="380"');

		expect(tag(body, 'data-testid="workflow-chat-input"')).toContain('placeholder="Type a message, or press ↑ for the previous one"');
		expect(body).toContain('Send a message or execute the workflow to see each step of the run here.');
		expect(tag(body, 'data-testid="logs-dock-toggle"')).toContain('aria-expanded="true"');
	});

	it('lists the latest run’s steps in order, each a button that selects its node, and one the canvas lost as text', () => {
		dockLayout.open = true;
		const runLog = new RunLog();
		runLog.settle({
			id: 'exec_1',
			status: 'succeeded',
			trigger: 'manual',
			startedAt: '2026-12-21T10:00:00.000Z',
			nodeRuns: [
				{ nodeId: 'chat', sequence: 1, attempt: 1, runIndex: 0, status: 'succeeded', startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.004Z' },
				{ nodeId: 'agent', sequence: 2, attempt: 1, runIndex: 0, status: 'failed', startedAt: '2026-12-21T10:00:00.010Z', finishedAt: '2026-12-21T10:00:01.510Z' },
				{ nodeId: 'gone', sequence: 3, attempt: 1, runIndex: 0, status: 'skipped', startedAt: '2026-12-21T10:00:01.600Z' }
			]
		} as ExecutionResource);
		const body = dock({ runLog, selectedNodeId: 'agent' });

		const list = body.slice(body.indexOf('data-testid="chat-logs-overview"'));
		expect(list.indexOf('When chat message received')).toBeLessThan(list.indexOf('Sales agent'));
		expect(list.indexOf('Sales agent')).toBeLessThan(list.indexOf('Deleted step'));
		expect(list).toContain('Failed:');
		expect(list).toContain('1.5 s');
		expect(tag(list, 'title="Select Sales agent on the canvas"')).toContain('aria-current="true"');
		expect(list).toContain('title="Deleted step is no longer on the canvas"');
		expect(list.match(/<button/g)).toHaveLength(2);
	});

	it('without a chat trigger is the AI logs alone, as the strip it replaces was', () => {
		dockLayout.open = true;
		const body = dock({ chatTriggerId: null });

		expect(body).toContain('aria-label="AI logs"');
		expect(body).not.toContain('>Chat<');
		expect(body).not.toContain('data-testid="workflow-chat-panel"');
		expect(body).not.toContain('data-testid="logs-dock-split"');
		expect(body).toContain('No model or tool calls yet.');
	});
});

describe('the Chat column', () => {
	function column(messages: ChatMessage[], extra: Record<string, unknown> = {}) {
		const session = new ChatSession({ send: async () => ({}) as ExecutionResource, triggerNodeId: () => 'chat', nodes: () => [], busy: () => false });
		session.messages = messages;
		const body = clean(render(ChatColumn, { props: { session, copy: new CopyFeedback(async () => true), ...extra } }).body);
		return { session, body };
	}

	const execution = { id: 'exec_9', status: 'succeeded', trigger: 'manual', startedAt: '', nodeRuns: [] } as unknown as ExecutionResource;

	it('offers Send again and Copy to input on a user message, and Copy on a reply, each named', () => {
		const { body } = column([
			{ id: 'u1', role: 'user', text: 'price of the blue mug?' },
			{ id: 'a1', role: 'assistant', text: 'It is **Rp 45.000**.', tools: [], execution, seconds: 1.2 }
		]);

		expect(tag(body, 'data-testid="workflow-chat-repost"')).toContain('aria-label="Send again"');
		expect(tag(body, 'data-testid="workflow-chat-copy-to-input"')).toContain('aria-label="Copy to input"');
		expect(tag(body, 'data-testid="workflow-chat-copy"')).toContain('aria-label="Copy"');
		expect(body).toContain('role="group" aria-label="Message actions"');
		// The reply is markdown on the column, not a bubble.
		expect(body).toContain('<strong class="font-semibold">Rp 45.000</strong>');
		expect(body).toContain('1.2s');
		expect(tag(body, 'data-testid="workflow-chat-show-run"')).toContain('aria-pressed="false"');
		expect(body).toContain('href="/executions/exec_9"');
	});

	it('marks the message whose run the logs show', () => {
		const { body } = column([
			{ id: 'u1', role: 'user', text: 'hi' },
			{ id: 'a1', role: 'assistant', text: 'hello', tools: [], execution, seconds: 0.4 }
		]);
		expect(body).not.toContain('aria-pressed="true"');

		const picked = column([
			{ id: 'u1', role: 'user', text: 'hi' },
			{ id: 'a1', role: 'assistant', text: 'hello', tools: [], execution, seconds: 0.4 }
		]);
		picked.session.selectRun('a1');
		const rerendered = clean(render(ChatColumn, { props: { session: picked.session, copy: new CopyFeedback(async () => true) } }).body);
		expect(tag(rerendered, 'data-testid="workflow-chat-show-run"')).toContain('aria-pressed="true"');
	});

	it('keeps an error’s node, reason and detail, and adds Try again', () => {
		const { body } = column([
			{ id: 'u1', role: 'user', text: 'hi' },
			{ id: 'e1', role: 'error', text: "model 'x' not found", prompt: 'hi', node: 'Sales agent', detail: 'model turn 1: 404' }
		]);

		expect(body).toContain('Sales agent could not finish');
		expect(body).toContain("model 'x' not found");
		expect(body).toContain('model turn 1: 404');
		expect(body).toContain('data-testid="workflow-chat-retry"');
		expect(body).toContain('Try again');
	});

	it('says the conversation is remembered only when a memory node is wired, and that sending saves edits', () => {
		expect(column([]).body).not.toContain('workflow-chat-memory-notice');
		const { body } = column([], { hasMemory: true, dirty: true });
		expect(body).toContain('data-testid="workflow-chat-memory-notice"');
		expect(body).toContain('data-testid="workflow-chat-unsaved"');
	});
});
