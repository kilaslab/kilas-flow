import { describe, expect, it } from 'vitest';

import type { AICall, Connection, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
import { AiLog, MAX_CALLS_PER_NODE, callIdsOfSubNode, callTag, callsOfEvent, hasAiNodes, mergeCall, rootKey, subNodeCalls, totalTokens } from './ai-log.svelte';
import type { ExecutionEvent } from './event-stream.svelte';

// Standalone: the closest existing test, chat-stream.test.ts, folds the same
// ai.* events but into a chat transcript rebuilt whole per event; this log is
// keyed and incremental, which is the behaviour under test.

let sequence = 0;
function event(type: string, data: Record<string, unknown>, nodeId = 'agent'): ExecutionEvent {
	sequence += 1;
	return { id: sequence, type, executionId: 'ex_1', nodeId, at: '2026-12-03T00:00:00Z', data };
}

function call(id: string, fields: Partial<AICall> = {}): AICall {
	return { id, kind: 'model', name: 'gpt-test', item: 0, status: 'running', startedAt: '2026-12-03T00:00:00Z', ...fields };
}

const run = (): ExecutionEvent[] => [
	event('ai.model.started', { call: call('m1', { messages: [{ role: 'user', content: 'hi' }] }) }),
	event('ai.model.delta', { delta: 'thinking' }),
	event('ai.model.completed', { call: call('m1', { status: 'completed', durationMs: 120, response: { role: 'assistant', content: '' }, usage: { promptTokens: 20, completionTokens: 7, totalTokens: 27 } }) }),
	event('ai.tool.started', { call: call('t1', { kind: 'tool', name: 'ask_docs', parentId: 'm1', source: 'Docs', input: { q: 'x' } }) }),
	event('ai.tool.completed', {
		call: call('t1', { kind: 'tool', name: 'ask_docs', parentId: 'm1', source: 'Docs', status: 'completed', durationMs: 4, output: 'answer', truncated: { output: 90_000 } }),
		nested: [call('n1', { parentId: 't1', name: 'inner', status: 'completed', durationMs: 3 })]
	}),
	event('ai.model.started', { call: call('m2', { previousMessages: 3 }) })
];

describe('callsOfEvent', () => {
	it('reads the entry an ai event carries and the calls nested in it, and nothing from other events', () => {
		const events = run();
		expect(callsOfEvent(events[0]).map((entry) => entry.id)).toEqual(['m1']);
		expect(callsOfEvent(events[1])).toEqual([]);
		expect(callsOfEvent(events[4]).map((entry) => entry.id)).toEqual(['t1', 'n1']);
		expect(callsOfEvent(event('node.completed', { call: call('x') }))).toEqual([]);
		expect(callsOfEvent(event('ai.model.started', { call: { id: 7 } }))).toEqual([]);
	});
});

describe('mergeCall', () => {
	it('lays the later half over the earlier and keeps both halves of what was cut', () => {
		const started = mergeCall(undefined, call('t', { kind: 'tool', input: 'cut', truncated: { input: 20_000 } }), 'agent');
		const merged = mergeCall(started, call('t', { kind: 'tool', status: 'failed', error: 'no', truncated: { error: 9_000 } }), 'agent');
		expect(merged).toMatchObject({ nodeId: 'agent', status: 'failed', input: 'cut', error: 'no', truncated: { input: 20_000, error: 9_000 } });
	});
});

describe('AiLog', () => {
	it('folds a live feed into a tree: tools under the model call that asked, a tool’s own calls under the tool', () => {
		const log = new AiLog();
		for (const item of run()) log.applyEvent(item);

		expect(log.nodeIds).toEqual(['agent']);
		expect(log.children.get(rootKey('agent'))).toEqual(['m1', 'm2']);
		expect(log.children.get('m1')).toEqual(['t1']);
		expect(log.children.get('t1')).toEqual(['n1']);
		expect(log.calls.get('m1')).toMatchObject({ status: 'completed', durationMs: 120, messages: [{ role: 'user', content: 'hi' }] });
		expect(log.calls.get('t1')).toMatchObject({ status: 'completed', input: { q: 'x' }, output: 'answer', truncated: { output: 90_000 } });
		expect(log.calls.get('m2')?.status).toBe('running');
	});

	it('writes only the call an event is about', () => {
		const log = new AiLog();
		const events = run();
		for (const item of events.slice(0, 2)) log.applyEvent(item);
		const first = log.calls.get('m1');
		const roots = log.children.get(rootKey('agent'));

		// The tool's events leave the model call's object and the root list alone.
		log.applyEvent(events[3]);
		log.applyEvent(events[4]);
		expect(log.calls.get('m1')).toBe(first);
		expect(log.children.get(rootKey('agent'))).toBe(roots);
	});

	it('applies a growing feed once, and starts over when the feed is another run’s', () => {
		const log = new AiLog();
		const events = run();
		log.applyFeed(events.slice(0, 3));
		log.applyFeed(events);
		log.applyFeed(events);
		expect(log.children.get(rootKey('agent'))).toEqual(['m1', 'm2']);

		log.applyFeed([event('ai.model.started', { call: call('other') })]);
		expect([...log.calls.keys()]).toEqual(['other']);
	});

	it('takes the stored log over the live one, and alone when nothing was streamed', () => {
		const stored: ExecutionNodeRunResource[] = [
			{ nodeId: 'trigger', attempt: 1, runIndex: 0, sequence: 1, status: 'succeeded', startedAt: '' },
			{
				nodeId: 'agent', attempt: 1, runIndex: 0, sequence: 2, status: 'succeeded', startedAt: '',
				aiLog: { entries: [call('m1', { status: 'completed', durationMs: 118 }), call('t1', { kind: 'tool', name: 'ask_docs', parentId: 'm1', status: 'completed' })], droppedEntries: 3 }
			}
		];
		const live = new AiLog();
		for (const item of run()) live.applyEvent(item);
		live.seed(stored);
		expect(live.calls.get('m1')).toMatchObject({ durationMs: 118, nodeId: 'agent' });
		// The record replaces the entry whole: the live half's fields do not linger.
		expect(live.calls.get('m1')?.messages).toBeUndefined();
		expect(live.children.get('m1')).toEqual(['t1']);
		expect(live.dropped.get('agent')).toBe(3);

		const replay = new AiLog();
		replay.seed(stored);
		expect(replay.children.get(rootKey('agent'))).toEqual(['m1']);
		expect(replay.children.get('m1')).toEqual(['t1']);
	});

	it('lists a call whose parent never arrived at the top instead of losing it', () => {
		const log = new AiLog();
		log.apply('agent', call('t9', { kind: 'tool', parentId: 'gone' }));
		expect(log.children.get(rootKey('agent'))).toEqual(['t9']);
	});

	it('stops at the per-node limit and counts each further call once', () => {
		const log = new AiLog();
		for (let index = 0; index < MAX_CALLS_PER_NODE + 2; index += 1) {
			log.apply('agent', call(`c${index}`));
			log.apply('agent', call(`c${index}`, { status: 'completed' }));
		}
		expect(log.calls.size).toBe(MAX_CALLS_PER_NODE);
		expect(log.dropped.get('agent')).toBe(2);
	});
});

describe('sub-node calls', () => {
	const connections: Connection[] = [
		{ id: 'c1', kind: 'main', source: { nodeId: 'trigger', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
		{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
		{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'docs', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } }
	];

	it('knows a chat model and a tool from an ordinary node', () => {
		expect(subNodeCalls(connections, 'model')).toEqual({ parents: ['agent'], kind: 'model' });
		expect(subNodeCalls(connections, 'docs')).toEqual({ parents: ['agent'], kind: 'tool' });
		expect(subNodeCalls(connections, 'trigger')).toBeNull();
		expect(hasAiNodes(connections)).toBe(true);
		expect(hasAiNodes(connections.slice(0, 1))).toBe(false);
	});

	it('gives a chat model the agent’s own model calls and a tool the calls it provided', () => {
		const log = new AiLog();
		for (const item of run()) log.applyEvent(item);
		// Not `inner`: that call was made by the tool, through the tool's own model.
		expect(callIdsOfSubNode(log, { parents: ['agent'], kind: 'model' }, 'Chat Model')).toEqual(['m1', 'm2']);
		expect(callIdsOfSubNode(log, { parents: ['agent'], kind: 'tool' }, 'Docs')).toEqual(['t1']);
		expect(callIdsOfSubNode(log, { parents: ['agent'], kind: 'tool' }, 'Another tool')).toEqual([]);
	});
});

describe('totalTokens', () => {
	it('is the provider’s total, the sum when it sent none, and nothing when it sent no usage', () => {
		expect(totalTokens({ usage: { promptTokens: 20, completionTokens: 7, totalTokens: 27 } })).toBe(27);
		expect(totalTokens({ usage: { promptTokens: 20, completionTokens: 7 } })).toBe(27);
		expect(totalTokens({ usage: {} })).toBeNull();
		expect(totalTokens({})).toBeNull();
	});
});

describe('callTag', () => {
	it('tells two calls to the same model apart by the agent turn or the repair they were', () => {
		// Two turns of one agent's loop: same model, same item, different tag.
		const first = call('a1', { purpose: 'step', iteration: 1 });
		const second = call('a2', { purpose: 'step', iteration: 2 });
		expect(callTag(first)).toEqual({ kind: 'step', n: 1 });
		expect(callTag(second)).toEqual({ kind: 'step', n: 2 });
		expect(callTag(first)).not.toEqual(callTag(second));
		// A chain's answer and its first repair: attempt 2 is repair 1.
		expect(callTag(call('c1', { purpose: 'answer', iteration: 1 }))).toBeNull();
		expect(callTag(call('c2', { purpose: 'repair', iteration: 2 }))).toEqual({ kind: 'repair', n: 1 });
		expect(callTag(call('c3', { purpose: 'repair', iteration: 3 }))).toEqual({ kind: 'repair', n: 2 });
	});

	it('says which call only shortened the conversation', () => {
		expect(callTag(call('s1', { purpose: 'summary', iteration: 4 }))).toEqual({ kind: 'summary', n: 4 });
	});

	it('tags no tool call, no call a tool made, and no call from a log stored before calls said why', () => {
		expect(callTag(call('t1', { kind: 'tool', iteration: 1 }))).toBeNull();
		expect(callTag(call('n1', { parentId: 't1' }))).toBeNull();
		expect(callTag(call('old', { iteration: 2 }))).toBeNull();
	});
});
