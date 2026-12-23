import { describe, expect, it } from 'vitest';

import type { Connection, Definition, Document, Node } from '#lib/api/generated/models/index.js';

import { updateNodeProperty } from './document';
import { staleConnections } from './ports';
import { followRows } from './row-outputs';

const rule = (outputKey: string) => ({ outputKey, conditions: {} });
const wire = (port: number, to: string): Connection => ({ id: `${port}-${to}`, kind: 'main', source: { nodeId: 'route', port: String(port) }, target: { nodeId: to, port: 'main' } });
const graph = (node: Partial<Node>, connections: Connection[]): Document => ({
	id: 'w', schemaVersion: 1, name: 'w', settings: {}, connections,
	nodes: [{ id: 'route', name: 'Route', type: 'kilasflow.switch', typeVersion: 1, position: { x: 0, y: 0 }, ...node } as Node]
});
const wires = (document: Document) => (document.connections ?? []).map((connection) => `${connection.source.port}>${connection.target.nodeId}`);

/** The edit the form makes: the rows it was given, less or more one, in the wrapper it was given. */
function edit(document: Document, key: string, change: (rows: unknown[]) => unknown[]) {
	const parameters = document.nodes![0].parameters as Record<string, { values: unknown[] }>;
	const value = { ...parameters[key], values: change(parameters[key].values) };
	return followRows(document, updateNodeProperty(document, 'route', 'parameters', key, value), 'route', value);
}
const without = (index: number) => (rows: unknown[]) => rows.filter((_, position) => position !== index);

describe('the wires of a Switch when its rules change', () => {
	const three = () => graph({ parameters: { rules: { values: [rule('gold'), rule('silver'), rule('bronze')] }, fallbackOutput: 'extra' } }, [wire(0, 'A'), wire(1, 'B'), wire(2, 'C'), wire(3, 'rest')]);

	it('stay on their own rule when an earlier one is removed, and the fallback on the fallback', () => {
		const { document, dropped } = edit(three(), 'rules', without(0));
		expect(wires(document)).toEqual(['0>B', '1>C', '2>rest']);
		expect(dropped.map((connection) => connection.id)).toEqual(['0-A']);
		// The same wires, not new ones: the canvas moves them.
		expect((document.connections ?? []).map((connection) => connection.id)).toEqual(['1-B', '2-C', '3-rest']);
	});

	it('stay, and the fallback moves up, when a rule is added', () => {
		const { document, dropped } = edit(three(), 'rules', (rows) => [...rows, rule('')]);
		expect(wires(document)).toEqual(['0>A', '1>B', '2>C', '4>rest']);
		expect(dropped).toEqual([]);
	});

	it('tell two rules apart that say the same', () => {
		const blank = graph({ parameters: { rules: { values: [rule(''), rule(''), rule('')] } } }, [wire(0, 'A'), wire(1, 'B'), wire(2, 'C')]);
		expect(wires(edit(blank, 'rules', without(1)).document)).toEqual(['0>A', '1>C']);
	});

	it('stay where they are when a rule is edited in place', () => {
		const before = three();
		const { document, dropped } = edit(before, 'rules', (rows) => rows.map((row, index) => (index === 1 ? rule('renamed') : row)));
		expect(document.connections).toBe(before.connections);
		expect(dropped).toEqual([]);
	});

	it('follow a list written as JSON by what its rules say', () => {
		const bare = graph({ parameters: { rules: [rule('gold'), rule('silver'), rule('bronze')] } }, [wire(0, 'A'), wire(1, 'B'), wire(2, 'C')]);
		const value = [rule('gold'), rule('bronze')];
		const { document } = followRows(bare, updateNodeProperty(bare, 'route', 'parameters', 'rules', value), 'route', value);
		expect(wires(document)).toEqual(['0>A', '1>C']);
	});

	it('leave another node, another parameter and unreadable rules alone', () => {
		const before = three();
		const fallback = updateNodeProperty(before, 'route', 'parameters', 'fallbackOutput', 'none');
		expect(followRows(before, fallback, 'route', 'none').document).toBe(fallback);
		const typed = updateNodeProperty(before, 'route', 'parameters', 'rules', '[{');
		expect(followRows(before, typed, 'route', '[{').document).toBe(typed);
		const other = graph({ type: 'kilasflow.set', parameters: { rules: { values: [rule('a'), rule('b')] } } }, [wire(1, 'B')]);
		expect(wires(edit(other, 'rules', without(0)).document)).toEqual(['1>B']);
	});
});

describe('the wires of a Text Classifier when its categories change', () => {
	const category = (name: string) => ({ category: name, description: '' });
	const classifier = () => graph({ type: 'kilasflow.textClassifier', parameters: { categories: { values: [category('Billing'), category('Support')] }, options: { fallback: 'other' } } }, [wire(0, 'A'), wire(1, 'B'), wire(2, 'rest')]);
	const definition = { type: 'kilasflow.textClassifier', version: 1, inputs: [], outputs: [{ name: '0', kind: 'main' }], parameters: [], sharedSettings: [] } as unknown as Definition;

	it('stay on their own category, and Other on Other', () => {
		expect(wires(edit(classifier(), 'categories', without(0)).document)).toEqual(['0>B', '1>rest']);
	});

	// A new category has no name yet, which the server refuses as a whole: the
	// canvas has one placeholder output then, and all other wires were removed.
	it('are not strays while a new category has no name yet', () => {
		const { document } = edit(classifier(), 'categories', (rows) => [...rows, category('')]);
		expect(wires(document)).toEqual(['0>A', '1>B', '3>rest']);
		expect(staleConnections(document, 'route', [definition])).toEqual([]);
		expect(staleConnections({ ...document, connections: [wire(4, 'nowhere')] }, 'route', [definition])).toHaveLength(1);
	});
});
