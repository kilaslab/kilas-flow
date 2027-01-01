import { describe, expect, it } from 'vitest';

import type { Connection, Definition, ExecutionNodeRunResource, Node } from '#lib/api/generated/models/index.js';
import { applyEvents, beforeStartingOver, isTerminal, isTerminalStatus, latestExecutionStatus, liveConsole, runOverlayViews, startsOver, waitsForMemory, type ExecutionEvent } from './event-stream.svelte';
import { syncRunViews } from './run-overlay.svelte';

function event(overrides: Partial<ExecutionEvent> & { type: string }): ExecutionEvent {
	return { id: 1, executionId: 'exec-1', at: '2026-09-05T01:00:00Z', ...overrides };
}

function run(nodeId: string, status: string): ExecutionNodeRunResource {
	return { nodeId, attempt: 1, runIndex: 0, sequence: 1, status, startedAt: '2026-09-05T01:00:00Z' };
}

// The subscription gate: a trace that already ended must not open a stream, or
// every finished execution page holds an idle connection until the server
// hangs up on it.
describe('isTerminalStatus', () => {
	it('recognizes a trace that will never emit another event', () => {
		expect(isTerminalStatus('succeeded')).toBe(true);
		expect(isTerminalStatus('failed')).toBe(true);
		expect(isTerminalStatus('cancelled')).toBe(true);
	});

	it('keeps streaming a run that can still move', () => {
		expect(isTerminalStatus('running')).toBe(false);
		expect(isTerminalStatus('queued')).toBe(false);
		// A wait is not an end: the run resumes when its timer or webhook does.
		expect(isTerminalStatus('waiting')).toBe(false);
		expect(isTerminalStatus(undefined)).toBe(false);
	});
});

describe('isTerminal', () => {
	it('recognizes the events that end a stream', () => {
		expect(isTerminal('execution.completed')).toBe(true);
		expect(isTerminal('execution.failed')).toBe(true);
		expect(isTerminal('execution.cancelled')).toBe(true);
		expect(isTerminal('node.completed')).toBe(false);
		expect(isTerminal('execution.started')).toBe(false);
	});
});

describe('applyEvents', () => {
	it('starts from the durable trace', () => {
		const statuses = applyEvents(new Map([['a', run('a', 'succeeded')]]), []);

		expect(statuses.get('a')).toBe('succeeded');
	});

	it('advances a node as its events arrive', () => {
		const statuses = applyEvents(
			new Map([['a', run('a', 'running')]]),
			[event({ type: 'node.completed', nodeId: 'a', status: 'succeeded' })]
		);

		expect(statuses.get('a')).toBe('succeeded');
	});

	it('adds nodes the fetched trace did not yet contain', () => {
		const statuses = applyEvents(new Map(), [event({ type: 'node.failed', nodeId: 'b', status: 'failed' })]);

		expect(statuses.get('b')).toBe('failed');
	});

	it('ignores execution-level events, which carry no node', () => {
		const statuses = applyEvents(new Map([['a', run('a', 'succeeded')]]), [
			event({ type: 'execution.completed', status: 'succeeded' })
		]);

		expect([...statuses.keys()]).toEqual(['a']);
	});

	// The feed last said "waiting" about the wait node; a Stop that lands
	// there must not leave it reading Waiting beside a Cancelled execution.
	it('settles a node still waiting or running as cancelled when the execution is cancelled', () => {
		const statuses = applyEvents(new Map([['a', run('a', 'succeeded')]]), [
			event({ id: 1, type: 'execution.waiting', nodeId: 'wait', status: 'waiting' }),
			event({ id: 2, type: 'node.started', nodeId: 'b', status: 'running' }),
			event({ id: 3, type: 'execution.cancelled', status: 'cancelled' })
		]);

		expect(statuses.get('wait')).toBe('cancelled');
		expect(statuses.get('b')).toBe('cancelled');
		expect(statuses.get('a')).toBe('succeeded');
	});

	it('keeps the last status when a node reports more than once', () => {
		const statuses = applyEvents(new Map(), [
			event({ id: 1, type: 'node.started', nodeId: 'a', status: 'running' }),
			event({ id: 2, type: 'node.completed', nodeId: 'a', status: 'succeeded' })
		]);

		expect(statuses.get('a')).toBe('succeeded');
	});
});

describe('liveConsole', () => {
	it('folds every code.console event for a node into one ordered list', () => {
		const merged = liveConsole('a', [
			event({ id: 1, type: 'code.console', nodeId: 'a', data: { lines: [{ level: 'log', text: 'first' }] } }),
			event({ id: 2, type: 'node.started', nodeId: 'a', status: 'running' }),
			event({ id: 3, type: 'code.console', nodeId: 'a', data: { lines: [{ level: 'error', text: 'second' }], truncated: true } })
		]);

		expect(merged.lines.map((line) => line.text)).toEqual(['first', 'second']);
		expect(merged.truncated).toBe(true);
	});

	it('ignores console events belonging to a different node', () => {
		const merged = liveConsole('a', [
			event({ type: 'code.console', nodeId: 'b', data: { lines: [{ level: 'log', text: 'not mine' }] } })
		]);

		expect(merged.lines).toEqual([]);
	});

	it('reports nothing printed rather than throwing when no console event has arrived', () => {
		expect(liveConsole('a', [])).toEqual({ lines: [], truncated: false });
	});
});

describe('latestExecutionStatus', () => {
	it('reports the most recent execution-level status', () => {
		expect(
			latestExecutionStatus([
				event({ id: 1, type: 'execution.started', status: 'running' }),
				event({ id: 2, type: 'node.completed', nodeId: 'a', status: 'succeeded' }),
				event({ id: 3, type: 'execution.failed', status: 'failed' })
			])
		).toBe('failed');
	});

	it('has nothing to report before any execution event', () => {
		expect(latestExecutionStatus([])).toBeNull();
		expect(latestExecutionStatus([event({ type: 'node.started', nodeId: 'a', status: 'running' })])).toBeNull();
	});
});

// FEAT-ktasef: one fold of trace and feed for the editor canvas and the replay.
describe('runOverlayViews', () => {
	const definitions: Definition[] = [
		{
			type: 'kilasflow.set',
			version: 1,
			displayName: 'Set',
			category: 'Core',
			group: ['transform'],
			source: 'builtin',
			description: '',
			inputs: [{ name: 'main', kind: 'main' }],
			outputs: [{ name: 'main', kind: 'main' }],
			parameters: [],
			sharedSettings: []
		}
	];
	const nodes: Node[] = ['a', 'b', 'c'].map((id) => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 } }));
	const connections: Connection[] = [
		{ id: 'a-b', kind: 'main', source: { nodeId: 'a', port: 'main' }, target: { nodeId: 'b', port: 'main' } },
		{ id: 'b-c', kind: 'main', source: { nodeId: 'b', port: 'main' }, target: { nodeId: 'c', port: 'main' } }
	];
	const document = { nodes, connections };
	const items = (count: number) => Array.from({ length: count }, () => ({ json: {} }));

	it('shows nothing for a run that has said nothing yet', () => {
		const views = runOverlayViews(document, definitions, null, []);
		expect(views.nodes.size).toBe(0);
		expect(views.edges.size).toBe(0);
	});

	it('follows the feed alone: running with a marching wire, then the count the node put out', () => {
		const started = [event({ id: 1, type: 'node.started', nodeId: 'a', status: 'running' })];
		let views = runOverlayViews(document, definitions, null, started);
		expect(views.nodes.get('a')).toEqual({ status: 'running' });
		expect(views.edges.get('a-b')).toEqual({ running: true });

		const completed = [...started, event({ id: 2, type: 'node.completed', nodeId: 'a', status: 'succeeded', sequence: 1, data: [items(4)] }), event({ id: 3, type: 'node.started', nodeId: 'b', status: 'running' })];
		views = runOverlayViews(document, definitions, null, completed);
		expect(views.nodes.get('a')).toEqual({ status: 'succeeded', items: 4, runs: 1 });
		expect(views.edges.get('a-b')).toEqual({ items: 4 });
		expect(views.nodes.get('b')).toEqual({ status: 'running' });
		expect(views.edges.get('b-c')).toEqual({ running: true });
	});

	it('shows a step whose data was left out as finished, and its count once the saved run has it', () => {
		const feed = [event({ id: 2, type: 'node.completed', nodeId: 'a', status: 'succeeded', sequence: 1, dataOmitted: true })];
		const views = runOverlayViews(document, definitions, null, feed);
		// Not "no items": nothing says how many there were.
		expect(views.nodes.get('a')).toEqual({ status: 'succeeded', runs: 1 });
		expect(views.edges.has('a-b')).toBe(false);
		const saved = [{ ...run('a', 'succeeded'), output: [items(4)] }];
		expect(runOverlayViews(document, definitions, saved, feed).nodes.get('a')).toEqual({ status: 'succeeded', items: 4, runs: 1 });
	});

	it('counts a loop body’s runs and sums its wire as the iterations arrive', () => {
		const feed = [
			event({ id: 1, type: 'node.completed', nodeId: 'b', status: 'succeeded', sequence: 2, data: [items(1)] }),
			event({ id: 2, type: 'node.completed', nodeId: 'b', status: 'succeeded', sequence: 5, runIndex: 1, data: [items(2)] }),
			event({ id: 3, type: 'node.started', nodeId: 'b', status: 'running' })
		];
		const views = runOverlayViews(document, definitions, null, feed);
		// Running again, with what the earlier iterations already carried.
		expect(views.nodes.get('b')).toEqual({ status: 'running', items: 3, runs: 2 });
		expect(views.edges.get('b-c')).toEqual({ items: 3, running: true });
	});

	it('counts the tries of a retried node as one run while it is live', () => {
		const feed = [
			event({ id: 1, type: 'node.failed', nodeId: 'a', status: 'failed', sequence: 1, runIndex: 0 }),
			event({ id: 2, type: 'node.completed', nodeId: 'a', status: 'succeeded', sequence: 2, runIndex: 0, data: [items(2)] })
		];
		expect(runOverlayViews(document, definitions, null, feed).nodes.get('a')).toEqual({ status: 'succeeded', items: 2, runs: 1 });
	});

	it('lets the fetched trace win over the event that announced the same row', () => {
		const trace: ExecutionNodeRunResource[] = [{ ...run('a', 'succeeded'), sequence: 1, output: [items(2)] }];
		const feed = [event({ id: 1, type: 'node.completed', nodeId: 'a', status: 'succeeded', sequence: 1, data: [items(2)] })];
		expect(runOverlayViews(document, definitions, trace, feed).nodes.get('a')).toEqual({ status: 'succeeded', items: 2, runs: 1 });
	});

	it('marks the failing node, and stops its wire marching', () => {
		const feed = [event({ id: 1, type: 'node.started', nodeId: 'a', status: 'running' }), event({ id: 2, type: 'node.failed', nodeId: 'a', status: 'failed', sequence: 1 })];
		const views = runOverlayViews(document, definitions, null, feed);
		expect(views.nodes.get('a')).toEqual({ status: 'failed', runs: 1 });
		expect(views.edges.has('a-b')).toBe(false);
	});

	it('shows a timer wait with when it resumes, and an approval wait only when the run goes on without it', () => {
		const timer = [event({ id: 1, type: 'execution.waiting', nodeId: 'b', status: 'waiting', data: { nodeId: 'b', mode: 'interval', expiresAt: '2026-09-05T02:00:00Z' } })];
		expect(runOverlayViews(document, definitions, null, timer).nodes.get('b')).toEqual({ status: 'waiting', resumeAt: '2026-09-05T02:00:00Z' });
		// The approval registry publishes the event without a status.
		const approval = [event({ id: 1, type: 'execution.waiting', nodeId: 'b', data: { nodeId: 'b', mode: 'approval', expiresAt: '2026-09-05T02:00:00Z' } })];
		expect(runOverlayViews(document, definitions, null, approval).nodes.get('b')).toEqual({ status: 'waiting' });
		const limited = [event({ id: 1, type: 'execution.waiting', nodeId: 'b', data: { nodeId: 'b', mode: 'approval', expiresAt: '2026-09-05T02:00:00Z', continuesAtLimit: true } })];
		expect(runOverlayViews(document, definitions, null, limited).nodes.get('b')).toEqual({ status: 'waiting', resumeAt: '2026-09-05T02:00:00Z' });
	});

	it('ends a wait when the node finishes, and settles it as cancelled when the run is stopped there', () => {
		const waiting = event({ id: 1, type: 'execution.waiting', nodeId: 'b', status: 'waiting', data: { mode: 'until', expiresAt: '2026-09-05T02:00:00Z' } });
		const resumed = [waiting, event({ id: 2, type: 'node.completed', nodeId: 'b', status: 'succeeded', sequence: 2, data: [items(1)] })];
		expect(runOverlayViews(document, definitions, null, resumed).nodes.get('b')).toEqual({ status: 'succeeded', items: 1, runs: 1 });
		const stopped = [waiting, event({ id: 2, type: 'execution.cancelled', status: 'cancelled' })];
		expect(runOverlayViews(document, definitions, null, stopped).nodes.get('b')).toEqual({ status: 'cancelled' });
	});

	// BUG-q3jhz8: the engine runs every sub-node of an agent before the agent,
	// only to hand over its configuration. That handoff is a node run of its
	// own, and read as one it lit up every tool with "1 item" whether the
	// model called it or not. What a sub-node did is the agent's calls.
	describe('an agent and its sub-nodes', () => {
		const agentDefinitions: Definition[] = [
			{ ...definitions[0], type: 'test.trigger', inputs: [] },
			{
				...definitions[0],
				type: 'test.agent',
				inputs: [
					{ name: 'main', kind: 'main' },
					{ name: 'model', kind: 'ai_languageModel' },
					{ name: 'memory', kind: 'ai_memory' },
					{ name: 'tools', kind: 'ai_tool' }
				]
			},
			{ ...definitions[0], type: 'test.model', inputs: [], outputs: [{ name: 'model', kind: 'ai_languageModel' }] },
			{ ...definitions[0], type: 'test.memory', inputs: [], outputs: [{ name: 'memory', kind: 'ai_memory' }] },
			{ ...definitions[0], type: 'test.tool', inputs: [], outputs: [{ name: 'tool', kind: 'ai_tool' }] }
		];
		const node = (id: string, name: string, type: string): Node => ({ id, name, type, typeVersion: 1, position: { x: 0, y: 0 } });
		const agentDocument = {
			nodes: [
				node('chat', 'Chat', 'test.trigger'),
				node('agent', 'AI Agent', 'test.agent'),
				node('model', 'Model', 'test.model'),
				node('memory', 'Memory', 'test.memory'),
				node('calc', 'Calculator', 'test.tool'),
				node('find', 'Find products', 'test.tool')
			],
			connections: [
				{ id: 'chat-agent', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
				{ id: 'model-agent', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
				{ id: 'memory-agent', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } },
				{ id: 'calc-agent', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
				{ id: 'find-agent', kind: 'ai_tool', source: { nodeId: 'find', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } }
			] satisfies Connection[]
		};
		const handoff = (nodeId: string, sequence: number): ExecutionNodeRunResource => ({ ...run(nodeId, 'succeeded'), sequence, output: [[{ json: { $ai: { kind: nodeId } } }]] });
		const at = '2026-09-05T01:00:01Z';
		const modelCall = (id: string) => ({ id, kind: 'model' as const, name: 'gpt', item: 0, iteration: 1, status: 'completed' as const, startedAt: at });
		const trace: ExecutionNodeRunResource[] = [
			{ ...run('chat', 'succeeded'), sequence: 1, output: [items(1)] },
			handoff('model', 2),
			handoff('calc', 3),
			handoff('find', 4),
			handoff('memory', 5),
			{
				...run('agent', 'succeeded'),
				sequence: 6,
				output: [items(1)],
				aiLog: {
					entries: [
						modelCall('c1'),
						{ id: 'c2', parentId: 'c1', kind: 'tool', name: 'find_products', source: 'Find products', item: 0, iteration: 1, status: 'completed', startedAt: at },
						modelCall('c3')
					]
				}
			}
		];

		it('lights up only the sub-nodes the agent used, with no item count on their wires', () => {
			const views = runOverlayViews(agentDocument, agentDefinitions, trace, []);
			expect(views.nodes.get('model')).toEqual({ status: 'succeeded', runs: 2 });
			expect(views.nodes.get('find')).toEqual({ status: 'succeeded', runs: 1 });
			// Memory leaves no call of its own, and is read and written on every run of its agent.
			expect(views.nodes.get('memory')).toEqual({ status: 'succeeded' });
			expect(views.nodes.has('calc')).toBe(false);
			expect(views.nodes.get('agent')).toEqual({ status: 'succeeded', items: 1, runs: 1 });
			expect(views.edges.get('chat-agent')).toEqual({ items: 1 });
			for (const wire of ['model-agent', 'memory-agent', 'calc-agent', 'find-agent']) expect(views.edges.has(wire)).toBe(false);
		});

		it('keeps a sub-node whose handoff failed as failed, and follows a tool call the feed says is running', () => {
			const failed = trace.map((row) => (row.nodeId === 'calc' ? { ...row, status: 'failed', output: undefined } : row));
			expect(runOverlayViews(agentDocument, agentDefinitions, failed, []).nodes.get('calc')).toEqual({ status: 'failed', runs: 1 });

			const feed = [
				event({ id: 1, type: 'node.completed', nodeId: 'find', status: 'succeeded', sequence: 4, data: [[{ json: { $ai: {} } }]] }),
				event({ id: 2, type: 'node.started', nodeId: 'agent', status: 'running' }),
				event({ id: 3, type: 'ai.tool.started', nodeId: 'agent', data: { call: { id: 'c9', kind: 'tool', name: 'find_products', source: 'Find products', item: 0, iteration: 1, status: 'running', startedAt: at } } })
			];
			const live = runOverlayViews(agentDocument, agentDefinitions, null, feed);
			expect(live.nodes.get('find')).toEqual({ status: 'running', runs: 1 });
			expect(live.nodes.get('agent')).toEqual({ status: 'running' });
		});
	});
});

// FEAT-ktasef: the canvas reads run views by key from a reactive map, so the
// sync must write only what changed — a write wakes that key's tile.
describe('syncRunViews', () => {
	it('writes only the keys whose view changed, and removes the ones that went away', () => {
		const held = new Map<string, { status: string; items?: number }>([
			['a', { status: 'succeeded', items: 2 }],
			['b', { status: 'running' }],
			['gone', { status: 'failed' }]
		]);
		const kept = held.get('a');
		const writes = syncRunViews(
			held,
			new Map([
				['a', { status: 'succeeded', items: 2 }],
				['b', { status: 'succeeded', items: 1 }],
				['c', { status: 'running' }]
			])
		);
		expect(writes).toBe(3);
		// The unchanged view is the very object that was held.
		expect(held.get('a')).toBe(kept);
		expect(held.get('b')).toEqual({ status: 'succeeded', items: 1 });
		expect(held.has('gone')).toBe(false);
		expect(held.get('c')).toEqual({ status: 'running' });
	});

	it('writes nothing for one event on a 200-node canvas beyond the node and wires it is about', () => {
		const views = (running: number) => new Map(Array.from({ length: 200 }, (_, index) => [`n${index}`, { status: index === running ? 'running' : 'succeeded', items: 1 }] as const));
		const held = new Map(views(10));
		expect(syncRunViews(held, views(10))).toBe(0);
		expect(syncRunViews(held, views(11))).toBe(2);
	});
});

// A run that finds no memory goes back to the queue: the step that was refused has
// failed on the feed, and nothing on the canvas may keep saying so.
describe('a run that starts over', () => {
	const back = event({ type: 'execution.started', status: 'queued', data: { recovered: true } });

	it('is told from one that starts', () => {
		expect(startsOver(back)).toBe(true);
		expect(waitsForMemory(back)).toBe(true);
		const again = event({ type: 'execution.started', status: 'running', data: { recovered: true } });
		expect(startsOver(again)).toBe(true);
		expect(waitsForMemory(again)).toBe(false);
		expect(startsOver(event({ type: 'execution.started', status: 'running' }))).toBe(false);
		expect(startsOver(event({ type: 'node.started', status: 'running', data: { recovered: true } }))).toBe(false);
	});

	it('keeps only what came before its last wait', () => {
		const failed = event({ type: 'node.failed', nodeId: 'big', status: 'failed', sequence: 3 });
		expect(beforeStartingOver([event({ type: 'execution.started' }), failed])).toEqual([]);
		const done = event({ type: 'node.completed', nodeId: 'first', status: 'succeeded', sequence: 1 });
		const waits = event({ type: 'execution.waiting', nodeId: 'hold', status: 'waiting' });
		expect(beforeStartingOver([done, waits, event({ type: 'execution.started' }), failed])).toEqual([done, waits]);
		const statuses = applyEvents(new Map(), [...beforeStartingOver([done, waits, failed]), back]);
		expect([...statuses]).toEqual([['first', 'succeeded'], ['hold', 'waiting']]);
	});
});
