import { describe, expect, it } from 'vitest';

import type { ExecutionEvent } from './event-stream.svelte';
import { reduceChatStream, settledTools } from './chat-stream';

let id = 0;
function ai(kind: string, data: Record<string, unknown> = {}): ExecutionEvent {
	id += 1;
	return { id, type: kind, executionId: 'ex_1', nodeId: 'agent', at: '2026-09-23T00:00:00Z', data: { kind, iteration: 1, ...data } };
}

describe('reduceChatStream', () => {
	it('is thinking once the model is asked and nothing has streamed', () => {
		expect(reduceChatStream([ai('ai.model.started')])).toMatchObject({ phase: 'thinking', text: '', tools: [] });
	});

	it('joins streamed deltas into the reply being written', () => {
		const state = reduceChatStream([ai('ai.model.started'), ai('ai.model.delta', { delta: 'Hel' }), ai('ai.model.delta', { delta: 'lo **Rina**' })]);
		expect(state).toMatchObject({ phase: 'writing', text: 'Hello **Rina**' });
	});

	it('starts the text over when the loop asks the model again', () => {
		const state = reduceChatStream([
			ai('ai.model.started', { iteration: 1 }),
			ai('ai.model.delta', { iteration: 1, delta: 'Let me check.' }),
			ai('ai.model.started', { iteration: 2 }),
			ai('ai.model.delta', { iteration: 2, delta: 'There are 3.' })
		]);
		expect(state.text).toBe('There are 3.');
	});

	it('tracks a tool call from start to result', () => {
		const running = reduceChatStream([ai('ai.tool.started', { tool: 'calculator', detail: { expression: '2*3' } })]);
		expect(running.phase).toBe('tool');
		expect(running.tools).toEqual([{ key: 'calculator#1', name: 'calculator', status: 'running', input: { expression: '2*3' } }]);

		const done = reduceChatStream([
			ai('ai.tool.started', { tool: 'calculator', detail: { expression: '2*3' } }),
			ai('ai.tool.completed', { tool: 'calculator', detail: '6' })
		]);
		expect(done.tools).toEqual([{ key: 'calculator#1', name: 'calculator', status: 'done', input: { expression: '2*3' }, output: '6' }]);
	});

	it('marks a failed tool call with its error', () => {
		const state = reduceChatStream([ai('ai.tool.started', { tool: 'list_users' }), ai('ai.tool.failed', { tool: 'list_users', error: 'blocked' })]);
		expect(state.tools[0]).toMatchObject({ name: 'list_users', status: 'failed', error: 'blocked' });
	});

	it('keeps two calls to the same tool apart', () => {
		const state = reduceChatStream([
			ai('ai.tool.started', { tool: 'calculator' }),
			ai('ai.tool.completed', { tool: 'calculator', detail: '1' }),
			ai('ai.tool.started', { tool: 'calculator' })
		]);
		expect(state.tools.map((tool) => tool.status)).toEqual(['done', 'running']);
	});

	it('gives each of two calls to one tool that ran together its own result', () => {
		const state = reduceChatStream([
			ai('ai.tool.started', { tool: 'lookup', detail: { id: 1 }, call: { id: 'c1' } }),
			ai('ai.tool.started', { tool: 'lookup', detail: { id: 2 }, call: { id: 'c2' } }),
			ai('ai.tool.completed', { tool: 'lookup', detail: 'first', call: { id: 'c1' } }),
			ai('ai.tool.failed', { tool: 'lookup', error: 'no second', call: { id: 'c2' } })
		]);
		expect(state.tools).toEqual([
			{ key: 'lookup#1', call: 'c1', name: 'lookup', status: 'done', input: { id: 1 }, output: 'first' },
			{ key: 'lookup#2', call: 'c2', name: 'lookup', status: 'failed', input: { id: 2 }, error: 'no second' }
		]);
	});

	it('drops what a failed model had written when the fallback answers', () => {
		const state = reduceChatStream([
			ai('ai.model.started', { model: 'main' }),
			ai('ai.model.delta', { delta: 'Half an ans' }),
			ai('ai.model.failed', { model: 'main', error: 'cut off' }),
			ai('ai.model.delta', { delta: '\n\n' }),
			ai('ai.model.started', { model: 'spare' }),
			ai('ai.model.delta', { delta: 'The whole answer' })
		]);
		expect(state.text.trim()).toBe('The whole answer');
	});

	it('ignores events that are not about an AI step', () => {
		const state = reduceChatStream([
			{ id: 99, type: 'node.started', executionId: 'ex_1', nodeId: 'chat', at: '', status: 'running' },
			ai('ai.model.delta', { delta: 'ok' })
		]);
		expect(state.text).toBe('ok');
	});

	it('reads an event forwarded under the generic name by its type', () => {
		const state = reduceChatStream([{ ...ai('ai.model.delta', { delta: 'x' }), type: 'ai.model.delta' }]);
		expect(state.text).toBe('x');
	});
});

describe('settledTools', () => {
	const started = (tool: string, id: string) => ai('ai.tool.started', { tool, call: { id } });
	const run = (status: string, calls: object[] = []) => ({ status, nodeRuns: [{ nodeId: 'agent', aiLog: { entries: calls } }] }) as unknown as Parameters<typeof settledTools>[1];
	const statuses = (tools: ReturnType<typeof settledTools>) => tools.map((tool) => tool.status);

	it('gives a tool whose end the stream lost the outcome that the run recorded', () => {
		const { tools } = reduceChatStream([started('search', 'a'), started('search', 'b'), started('lookup', 'c'), ai('ai.tool.completed', { tool: 'lookup', call: { id: 'c' }, detail: 'kept' })]);
		const settled = settledTools(tools, run('succeeded', [{ id: 'a', status: 'completed', output: '3 rows' }, { id: 'b', status: 'failed', error: 'no answer' }]));
		expect(settled).toMatchObject([{ status: 'done', output: '3 rows' }, { status: 'failed', error: 'no answer' }, { status: 'done', output: 'kept' }]);
	});

	it('leaves none running once the run is over, and one of a run that waits as it is', () => {
		const { tools } = reduceChatStream([started('search', 'a')]);
		expect(statuses(settledTools(tools, run('succeeded')))).toEqual(['done']);
		expect(statuses(settledTools(tools, run('failed')))).toEqual(['failed']);
		expect(statuses(settledTools(tools, run('cancelled')))).toEqual(['failed']);
		expect(statuses(settledTools(tools, run('waiting')))).toEqual(['running']);
	});
});
