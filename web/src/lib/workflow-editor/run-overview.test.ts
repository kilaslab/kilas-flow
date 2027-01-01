import { describe, expect, it } from 'vitest';

import type { Connection, ExecutionNodeRunResource, ExecutionResource } from '#lib/api/generated/models/index.js';

import type { AiCall } from './ai-log.svelte';
import type { ExecutionEvent } from './event-stream.svelte';
import { RunLog } from './run-log.svelte';
import { isRunLifecycleEvent, LiveRunFold, runOverview, stepRows, type RunRow } from './run-overview';

// The Logs column's list of a run's steps. The closest test, event-stream's
// runOverlayViews, folds the same record and feed into one view per node for
// the canvas; this keeps the order the nodes ran in and what each took, which
// the canvas has no use for.

function run(nodeId: string, sequence: number, fields: Partial<ExecutionNodeRunResource> = {}): ExecutionNodeRunResource {
	return { nodeId, sequence, attempt: 1, runIndex: 0, status: 'succeeded', startedAt: '2026-12-21T10:00:00.000Z', ...fields };
}

/** The rows a whole feed adds up to, folded the way RunLog folds it as it arrives. */
function liveRunRows(events: ExecutionEvent[]): RunRow[] {
	const fold = new LiveRunFold();
	for (const event of events) fold.apply(event);
	return [...fold.rows.values()];
}

let id = 0;
function event(type: string, nodeId: string | undefined, at: string, fields: Partial<ExecutionEvent> = {}): ExecutionEvent {
	id += 1;
	return { id, type, executionId: 'exec_1', nodeId, at, ...fields };
}

describe('runOverview from the record', () => {
	it('lists the nodes in the order they first ran, with the time each spent', () => {
		const rows = runOverview([
			run('reply', 3, { startedAt: '2026-12-21T10:00:02.000Z', finishedAt: '2026-12-21T10:00:02.010Z' }),
			run('chat', 0, { startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.004Z' }),
			run('agent', 2, { startedAt: '2026-12-21T10:00:00.100Z', finishedAt: '2026-12-21T10:00:01.600Z' }),
			run('model', 1, { startedAt: '2026-12-21T10:00:00.010Z', finishedAt: '2026-12-21T10:00:00.012Z' })
		]);
		expect(rows).toEqual([
			{ nodeId: 'chat', status: 'succeeded', durationMs: 4, runs: 1 },
			{ nodeId: 'model', status: 'succeeded', durationMs: 2, runs: 1 },
			{ nodeId: 'agent', status: 'succeeded', durationMs: 1500, runs: 1 },
			{ nodeId: 'reply', status: 'succeeded', durationMs: 10, runs: 1 }
		]);
	});

	it('sums a loop body’s runs, takes the retry that decided a node, and shows a pruned branch as skipped', () => {
		const rows = runOverview([
			run('loop', 1, { startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.100Z' }),
			run('loop', 2, { runIndex: 1, startedAt: '2026-12-21T10:00:01.000Z', finishedAt: '2026-12-21T10:00:01.050Z' }),
			run('call', 3, { status: 'failed', startedAt: '2026-12-21T10:00:02.000Z', finishedAt: '2026-12-21T10:00:02.200Z' }),
			run('call', 3, { attempt: 2, status: 'succeeded', startedAt: '2026-12-21T10:00:03.000Z', finishedAt: '2026-12-21T10:00:03.100Z' }),
			run('untaken', 4, { status: 'skipped' })
		]);
		expect(rows).toEqual([
			{ nodeId: 'loop', status: 'succeeded', durationMs: 150, runs: 2 },
			{ nodeId: 'call', status: 'succeeded', durationMs: 300, runs: 1 },
			{ nodeId: 'untaken', status: 'skipped', durationMs: null, runs: 0 }
		]);
	});
});

// BUG-q3jhz8: runOverview lists what the record holds, and the record holds a
// run for every sub-node of an agent, made before the agent to hand over its
// configuration. The Logs column puts the agent where it ran and, under it,
// what it used, in the order it used them.
describe('stepRows', () => {
	const connections: Connection[] = [
		{ id: 'c0', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
		{ id: 'c1', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
		{ id: 'c2', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } },
		{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
		{ id: 'c4', kind: 'ai_tool', source: { nodeId: 'find', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
		{ id: 'c5', kind: 'main', source: { nodeId: 'agent', port: 'main' }, target: { nodeId: 'reply', port: 'main' } }
	];
	const nodes = [
		{ id: 'model', name: 'Model' },
		{ id: 'memory', name: 'Memory' },
		{ id: 'calc', name: 'Calculator' },
		{ id: 'find', name: 'Find products' }
	];
	const call = (id: string, fields: Partial<AiCall>): AiCall => ({ id, nodeId: 'agent', kind: 'model', name: 'gpt', item: 0, iteration: 1, status: 'completed', startedAt: '2026-12-21T10:00:00.200Z', ...fields });
	const calls = [
		call('m1', { durationMs: 900 }),
		call('t1', { parentId: 'm1', kind: 'tool', name: 'find_products', source: 'Find products', startedAt: '2026-12-21T10:00:01.100Z', durationMs: 3 }),
		call('m2', { startedAt: '2026-12-21T10:00:01.110Z', durationMs: 400 })
	];
	const rows = runOverview([
		run('chat', 1, { startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.004Z' }),
		run('model', 2),
		run('calc', 3),
		run('find', 4),
		run('memory', 5),
		run('agent', 6, { startedAt: '2026-12-21T10:00:00.100Z', finishedAt: '2026-12-21T10:00:01.600Z' }),
		run('reply', 7, { startedAt: '2026-12-21T10:00:01.700Z', finishedAt: '2026-12-21T10:00:01.710Z' })
	]);

	it('nests what an agent used under it, call by call, and leaves out the tools it never called', () => {
		expect(stepRows(rows, connections, nodes, calls).map(({ key, nodeId, depth, status, durationMs }) => [key, nodeId, depth, status, durationMs])).toEqual([
			['chat', 'chat', 0, 'succeeded', 4],
			['agent', 'agent', 0, 'succeeded', 1500],
			['agent/memory', 'memory', 1, 'succeeded', null],
			['agent/m1', 'model', 1, 'succeeded', 900],
			['agent/t1', 'find', 1, 'succeeded', 3],
			['agent/m2', 'model', 1, 'succeeded', 400],
			['reply', 'reply', 0, 'succeeded', 10]
		]);
	});

	it('keeps a sub-node whose handoff failed under its agent, and a failed call as failed', () => {
		const failedHandoff = rows.map((row) => (row.nodeId === 'calc' ? { ...row, status: 'failed' } : row));
		const failedCall = [calls[0], { ...calls[1], status: 'failed' as const }];
		expect(stepRows(failedHandoff, connections, nodes, failedCall).map(({ key, status }) => [key, status])).toEqual([
			['chat', 'succeeded'],
			['agent', 'succeeded'],
			['agent/calc', 'failed'],
			['agent/memory', 'succeeded'],
			['agent/m1', 'succeeded'],
			['agent/t1', 'failed'],
			['reply', 'succeeded']
		]);
	});
});

describe('runOverview from the live feed', () => {
	it('adds a node as it starts and settles it, with its time, when it finishes', () => {
		const events = [
			event('execution.started', undefined, '2026-12-21T10:00:00.000Z'),
			event('node.started', 'chat', '2026-12-21T10:00:00.000Z', { status: 'running' }),
			event('node.completed', 'chat', '2026-12-21T10:00:00.005Z', { status: 'succeeded', sequence: 1 }),
			event('node.started', 'agent', '2026-12-21T10:00:00.010Z', { status: 'running' }),
			event('ai.model.delta', 'agent', '2026-12-21T10:00:00.500Z', { data: { delta: 'Hel' } })
		];
		expect(runOverview(null, liveRunRows(events))).toEqual([
			{ nodeId: 'chat', status: 'succeeded', durationMs: 5, runs: 1 },
			{ nodeId: 'agent', status: 'running', durationMs: null, runs: 0 }
		]);

		const failed = [...events, event('node.failed', 'agent', '2026-12-21T10:00:02.010Z', { status: 'failed', sequence: 2 })];
		expect(runOverview(null, liveRunRows(failed))[1]).toEqual({ nodeId: 'agent', status: 'failed', durationMs: 2000, runs: 1 });
	});

	it('marks a node that paused as waiting, and what was in flight as cancelled when the run is stopped', () => {
		const events = [
			event('node.started', 'approve', '2026-12-21T10:00:00.000Z', { status: 'running' }),
			event('execution.waiting', 'approve', '2026-12-21T10:00:00.100Z'),
			event('node.started', 'other', '2026-12-21T10:00:00.200Z', { status: 'running' })
		];
		expect(runOverview(null, liveRunRows(events)).map((row) => row.status)).toEqual(['waiting', 'running']);
		const stopped = [...events, event('execution.cancelled', undefined, '2026-12-21T10:00:01.000Z')];
		expect(runOverview(null, liveRunRows(stopped)).map((row) => row.status)).toEqual(['cancelled', 'cancelled']);
	});

	it('lets the record speak for every node it holds, and the feed only for the rest', () => {
		const rows = runOverview(
			[run('chat', 1, { startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.003Z' })],
			liveRunRows([event('node.started', 'chat', '2026-12-21T10:00:00.000Z'), event('node.started', 'agent', '2026-12-21T10:00:00.010Z')])
		);
		expect(rows).toEqual([
			{ nodeId: 'chat', status: 'succeeded', durationMs: 3, runs: 1 },
			{ nodeId: 'agent', status: 'running', durationMs: null, runs: 0 }
		]);
	});
});

describe('LiveRunFold', () => {
	it('reads only the lifecycle events, so a streaming reply never touches the list', () => {
		expect(isRunLifecycleEvent(event('ai.model.delta', 'agent', ''))).toBe(false);
		expect(isRunLifecycleEvent(event('node.output', 'agent', ''))).toBe(false);
		expect(isRunLifecycleEvent(event('node.completed', 'agent', ''))).toBe(true);

		const fold = new LiveRunFold();
		expect(fold.apply(event('node.started', 'chat', '2026-12-21T10:00:00.000Z'))).toBe(true);
		expect(fold.apply(event('ai.model.delta', 'chat', '2026-12-21T10:00:00.100Z', { data: { delta: 'Hi' } }))).toBe(false);
		expect(fold.apply(event('execution.cancelled', undefined, '2026-12-21T10:00:00.200Z'))).toBe(true);
		expect(fold.apply(event('execution.cancelled', undefined, '2026-12-21T10:00:00.300Z'))).toBe(false);
	});

	it('replaces a row an event changes and leaves the others as they were', () => {
		const fold = new LiveRunFold();
		fold.apply(event('node.started', 'chat', '2026-12-21T10:00:00.000Z'));
		fold.apply(event('node.completed', 'chat', '2026-12-21T10:00:00.002Z', { status: 'succeeded', sequence: 1 }));
		fold.apply(event('node.started', 'agent', '2026-12-21T10:00:00.010Z'));
		const chat = fold.rows.get('chat');
		const agent = fold.rows.get('agent');
		fold.apply(event('node.completed', 'agent', '2026-12-21T10:00:00.510Z', { status: 'succeeded', sequence: 2 }));
		expect(fold.rows.get('chat')).toBe(chat);
		expect(fold.rows.get('agent')).not.toBe(agent);
		expect(agent?.status).toBe('running');
		expect(fold.rows.get('agent')).toEqual({ nodeId: 'agent', status: 'succeeded', durationMs: 500, runs: 1 });
	});
});

describe('LiveRunFold counts', () => {
	it('counts a node’s runs by their index, as the record does, so live and settled agree', () => {
		const events = [
			event('node.started', 'loop', '2026-12-21T10:00:00.000Z'),
			event('node.completed', 'loop', '2026-12-21T10:00:00.100Z', { status: 'succeeded', sequence: 1 }),
			event('node.started', 'loop', '2026-12-21T10:00:01.000Z'),
			event('node.completed', 'loop', '2026-12-21T10:00:01.050Z', { status: 'succeeded', sequence: 2, runIndex: 1 }),
			// Announced twice: the run paused, then was cancelled where it stood.
			event('node.started', 'approve', '2026-12-21T10:00:02.000Z'),
			event('node.completed', 'approve', '2026-12-21T10:00:02.010Z', { status: 'waiting', sequence: 3 }),
			event('node.failed', 'approve', '2026-12-21T10:00:05.000Z', { status: 'cancelled', sequence: 3 }),
			// A pruned branch ends without running.
			event('node.completed', 'untaken', '2026-12-21T10:00:02.020Z', { status: 'skipped', sequence: 4 })
		];
		const live = runOverview(null, liveRunRows(events));
		const settled = runOverview([
			run('loop', 1, { startedAt: '2026-12-21T10:00:00.000Z', finishedAt: '2026-12-21T10:00:00.100Z' }),
			run('loop', 2, { runIndex: 1, startedAt: '2026-12-21T10:00:01.000Z', finishedAt: '2026-12-21T10:00:01.050Z' }),
			run('approve', 3, { status: 'cancelled', startedAt: '2026-12-21T10:00:02.000Z' }),
			run('untaken', 4, { status: 'skipped' })
		]);
		expect(live.map((row) => [row.nodeId, row.runs])).toEqual([
			['loop', 2],
			['approve', 1],
			['untaken', 0]
		]);
		expect(live.map((row) => [row.nodeId, row.runs])).toEqual(settled.map((row) => [row.nodeId, row.runs]));
		expect(live.map((row) => row.status)).toEqual(['succeeded', 'cancelled', 'skipped']);
	});

	it('counts the tries of a retried node as one run, live and settled', () => {
		const events = [
			event('node.started', 'call', '2026-12-21T10:00:00.000Z'),
			event('node.failed', 'call', '2026-12-21T10:00:00.100Z', { status: 'failed', sequence: 1, runIndex: 0 }),
			event('node.failed', 'call', '2026-12-21T10:00:00.200Z', { status: 'failed', sequence: 2, runIndex: 0 }),
			event('node.completed', 'call', '2026-12-21T10:00:00.300Z', { status: 'succeeded', sequence: 3, runIndex: 0 }),
			event('node.started', 'call', '2026-12-21T10:00:01.000Z'),
			event('node.completed', 'call', '2026-12-21T10:00:01.300Z', { status: 'succeeded', sequence: 4, runIndex: 1 })
		];
		const record = [
			run('call', 1, { status: 'failed' }),
			run('call', 2, { status: 'failed', attempt: 2 }),
			run('call', 3, { attempt: 3 }),
			run('call', 4, { runIndex: 1 })
		];
		expect(runOverview(null, liveRunRows(events)).map((row) => row.runs)).toEqual([2]);
		expect(runOverview(record).map((row) => row.runs)).toEqual([2]);
	});

	it('ignores a start that arrives after its own run ended, and still takes a new run’s start', () => {
		const fold = new LiveRunFold();
		fold.apply(event('node.completed', 'agent', '2026-12-21T10:00:00.500Z', { status: 'succeeded', sequence: 2 }));
		expect(fold.apply(event('node.started', 'agent', '2026-12-21T10:00:00.000Z', { status: 'running', sequence: 2 }))).toBe(false);
		expect(fold.rows.get('agent')).toEqual({ nodeId: 'agent', status: 'succeeded', durationMs: null, runs: 1 });

		expect(fold.apply(event('node.started', 'agent', '2026-12-21T10:00:01.000Z', { status: 'running', sequence: 5 }))).toBe(true);
		expect(fold.rows.get('agent')?.status).toBe('running');
		// The feed's own starts carry no sequence, and each is a run starting.
		fold.apply(event('node.completed', 'agent', '2026-12-21T10:00:01.200Z', { status: 'succeeded', sequence: 5, runIndex: 1 }));
		expect(fold.apply(event('node.started', 'agent', '2026-12-21T10:00:02.000Z', { status: 'running' }))).toBe(true);
		expect(fold.rows.get('agent')).toEqual({ nodeId: 'agent', status: 'running', durationMs: 200, runs: 2 });
	});
});

describe('RunLog', () => {
	it('offers the page a waiting run is answered on, a form as well as a question', () => {
		const log = new RunLog();
		const waiting = (fields: object) => ({ id: 'exec_1', status: 'waiting', ...fields }) as unknown as ExecutionResource;
		log.watch(waiting({ resumeUrl: '/form-waiting/tok' }));
		expect(log.asking).toEqual({ url: '/form-waiting/tok' });
		log.watch(waiting({ waitingQuestion: 'Refund?', resumeUrl: '/form-waiting/tok' }));
		expect(log.asking).toEqual({ question: 'Refund?', url: '/form-waiting/tok' });
		log.watch(waiting({ resumeUrl: '/resume/tok' }));
		expect(log.asking).toBeNull();
	});

	it('lists the run as its events arrive', () => {
		const log = new RunLog();
		log.apply(event('node.started', 'chat', '2026-12-21T10:00:00.000Z'));
		log.apply(event('ai.model.delta', 'agent', '2026-12-21T10:00:00.100Z'));
		expect(log.rows.map((row) => [row.nodeId, row.status])).toEqual([['chat', 'running']]);
		log.apply(event('node.completed', 'chat', '2026-12-21T10:00:00.004Z', { status: 'succeeded', sequence: 1 }));
		expect(log.rows).toEqual([{ nodeId: 'chat', status: 'succeeded', durationMs: 4, runs: 1 }]);
	});

	it('takes the fetched execution as the record once the run ends, and starts over on clear', () => {
		const log = new RunLog();
		log.apply(event('node.started', 'chat', '2026-12-21T10:00:00.000Z'));
		const execution = {
			id: 'exec_1',
			status: 'succeeded',
			trigger: 'manual',
			startedAt: '2026-12-21T10:00:00.000Z',
			nodeRuns: [run('chat', 1, { finishedAt: '2026-12-21T10:00:00.002Z' })]
		} as ExecutionResource;
		log.settle(execution);
		expect(log.rows).toEqual([{ nodeId: 'chat', status: 'succeeded', durationMs: 2, runs: 1 }]);
		log.clear();
		expect(log.rows).toEqual([]);
		expect(log.execution).toBeNull();
	});
});
