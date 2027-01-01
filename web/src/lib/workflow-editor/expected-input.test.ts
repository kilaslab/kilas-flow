import { describe, expect, it } from 'vitest';

import type { Connection, Definition, Node } from '#lib/api/generated/models/index.js';

import { expectedInput } from './expected-input';

const port = (name: string) => ({ name, kind: 'main', label: name });
const definitions = [
	{ type: 'test.start', version: 1, inputs: [], outputs: [port('main')] },
	{ type: 'test.if', version: 1, inputs: [port('main')], outputs: [port('true'), port('false')] },
	{ type: 'test.merge', version: 1, inputs: [port('input1'), port('input2')], outputs: [port('main')] },
	{ type: 'test.step', version: 1, inputs: [port('main')], outputs: [port('main')] }
] as unknown as Definition[];
const node = (id: string, type: string) => ({ id, name: id.toUpperCase(), type, typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} }) as unknown as Node;
const wire = (source: string, from: string, target: string, to = 'main', kind = 'main'): Connection => ({ id: `${source}-${from}-${target}`, kind, source: { nodeId: source, port: from }, target: { nodeId: target, port: to } }) as Connection;
const item = (json: unknown) => ({ json });
const outputs = (held: Record<string, unknown>) => (id: string) => held[id];

describe('what a step would receive before it ran', () => {
	const graph = { nodes: [node('a', 'test.start'), node('b', 'test.step')], connections: [wire('a', 'main', 'b')] };

	it('is what the step before it put out', () => {
		expect(expectedInput(graph, definitions, 'b', outputs({ a: [[item({ total: 3 })]] }))).toEqual({ value: { main: [item({ total: 3 })] }, from: ['A'], behind: { nodeID: 'a', output: 0 } });
	});

	it('comes from the output the wire leaves, not from the first', () => {
		const branches = { nodes: [node('if', 'test.if'), node('b', 'test.step')], connections: [wire('if', 'false', 'b')] };
		expect(expectedInput(branches, definitions, 'b', outputs({ if: [[item({ kept: 1 })], [item({ dropped: 1 })]] }))).toEqual({ value: { main: [item({ dropped: 1 })] }, from: ['IF'], behind: { nodeID: 'if', output: 1 } });
		// Nothing went that way: an empty list, which is not "no data yet".
		expect(expectedInput(branches, definitions, 'b', outputs({ if: [[item({ kept: 1 })], []] }))?.value).toEqual({ main: [] });
	});

	it('keeps the inputs of a merge apart and joins two wires into one input', () => {
		const merge = {
			nodes: [node('a', 'test.start'), node('c', 'test.start'), node('m', 'test.merge'), node('b', 'test.step')],
			connections: [wire('a', 'main', 'm', 'input1'), wire('c', 'main', 'm', 'input2'), wire('a', 'main', 'b'), wire('c', 'main', 'b')]
		};
		const ran = outputs({ a: [[item(1)]], c: [[item(2)]] });
		expect(expectedInput(merge, definitions, 'm', ran)?.value).toEqual({ input1: [item(1)], input2: [item(2)] });
		expect(expectedInput(merge, definitions, 'b', ran)).toEqual({ value: { main: [item(1), item(2)] }, from: ['A', 'C'] });
	});

	it('takes the pinned data of a step that has not run', () => {
		const pinned = { ...graph, pinData: { A: [item({ pinned: true })] } } as unknown as Parameters<typeof expectedInput>[0];
		// No run holds it, so there is nothing for the server to evaluate against.
		expect(expectedInput(pinned, definitions, 'b', outputs({}))).toEqual({ value: { main: [item({ pinned: true })] }, from: ['A'] });
		expect(expectedInput(pinned, definitions, 'b', outputs({ a: [[item({ ran: true })]] }))?.value).toEqual({ main: [item({ ran: true })] });
	});

	it('is nothing where no step before it has data, and ignores an agent’s parts', () => {
		expect(expectedInput(graph, definitions, 'b', outputs({}))).toBeNull();
		expect(expectedInput(graph, definitions, 'a', outputs({}))).toBeNull();
		const tool = { ...graph, connections: [wire('a', 'main', 'b', 'tools', 'ai_tool')] };
		expect(expectedInput(tool, definitions, 'b', outputs({ a: [[item(1)]] }))).toBeNull();
	});
});
