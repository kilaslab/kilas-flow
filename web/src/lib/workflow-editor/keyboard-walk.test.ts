import { describe, expect, it } from 'vitest';

import type { Document } from '#lib/api/generated/models/index.js';

import { flowOrder } from './keyboard-walk';

type At = [id: string, x: number, y: number];
const main = (wire: string) => {
	const [source, port, target] = wire.split(' ');
	return { id: wire, kind: 'main', source: { nodeId: source, port }, target: { nodeId: target, port: 'main' } };
};
const attach = (wire: string) => {
	const [source, target] = wire.split(' ');
	return { id: wire, kind: 'ai_tool', source: { nodeId: source, port: 'ai' }, target: { nodeId: target, port: 'ai' } };
};
const flow = (nodes: At[], connections: unknown[]) => ({ nodes: nodes.map(([id, x, y]) => ({ id, name: id, type: 't', position: { x, y } })), connections }) as unknown as Document;
const steps = (document: Document, notes: string[] = []) =>
	flowOrder(document, new Set(notes))
		.filter((stop) => stop.kind === 'node')
		.map((stop) => stop.id)
		.join(' ');

describe('the order Tab goes through a workflow', () => {
	it('follows the flow, whatever order the nodes are saved in, with each connection after the step it leaves', () => {
		const document = flow([['c', 400, 0], ['a', 0, 0], ['b', 200, 0]], [main('b main c'), main('a main b')]);
		expect(flowOrder(document, new Set())).toEqual([
			{ kind: 'node', id: 'a' },
			{ kind: 'edge', id: 'a main b' },
			{ kind: 'node', id: 'b' },
			{ kind: 'edge', id: 'b main c' },
			{ kind: 'node', id: 'c' }
		]);
	});

	it('reads one branch to its end before the next, by output, and what joins them after both', () => {
		const nodes: At[] = [['start', 0, 0], ['switch', 1, 0], ['two', 2, -100], ['one', 2, 100], ['after one', 3, 100], ['ten', 2, 200], ['failed', 2, -300], ['join', 4, 0]];
		const wires = ['switch error failed', 'switch 10 ten', 'switch 1 two', 'switch 0 one', 'start main switch', 'two main join'].map(main);
		const document = flow(nodes, [...wires, { ...main('one main x'), target: { nodeId: 'after one', port: 'main' } }, { ...main('x main join'), source: { nodeId: 'after one', port: 'main' } }]);
		expect(steps(document)).toBe('start switch one after one two join ten failed');
	});

	it('takes outputs named by a word from the top down', () => {
		expect(steps(flow([['if', 0, 0], ['no', 1, 100], ['yes', 1, -100]], [main('if false no'), main('if true yes')]))).toBe('if yes no');
	});

	it('puts what is attached to a step right after it', () => {
		const document = flow([['tool', 0, 100], ['model', -50, 100], ['end', 200, 0], ['agent', 0, 0], ['start', -200, 0]], [attach('model agent'), attach('tool agent'), main('agent main end'), main('start main agent')]);
		expect(steps(document)).toBe('start agent model tool end');
	});

	it('reads separate flows from the top down, and the notes last', () => {
		const document = flow([['low', 0, 500], ['note', -100, -100], ['high', 0, 0], ['next', 200, 0]], [main('high main next')]);
		expect(steps(document, ['note'])).toBe('high next low note');
	});

	it('holds every step once where the flow runs in a ring', () => {
		const loop = flow([['start', 0, 0], ['loop', 1, 0], ['work', 2, 100], ['done', 2, -100]], [main('start main loop'), main('loop 0 done'), main('loop 1 work'), main('work main loop')]);
		expect(steps(loop)).toBe('start loop done work');
		expect(steps(flow([['b', 1, 0], ['a', 0, 0]], [main('a main b'), main('b main a')]))).toBe('a b');
	});

	it('leaves out a connection to a step that is not there, and takes a chain of any length', () => {
		expect(flowOrder(flow([['a', 0, 0]], [main('a main gone')]), new Set())).toEqual([{ kind: 'node', id: 'a' }]);
		const long = Array.from({ length: 20_000 }, (_, index): At => [`n${index}`, index, 0]);
		expect(flowOrder(flow(long, long.slice(1).map((_, index) => main(`n${index} main n${index + 1}`))), new Set())).toHaveLength(39_999);
	});
});
