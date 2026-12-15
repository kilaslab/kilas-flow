import { describe, expect, it } from 'vitest';

import { cellText, fieldExpression, highlightParts, itemCount, lineageOf, matchingItems, pairedWith, runBranches, schemaOf, tableColumns, valueKind, withoutLineage } from './run-data.js';

const lineage = { itemIndex: 0, runIndex: 0, sourceNodeId: 'manual' };

describe('runBranches', () => {
	it('reads an output as one branch per port, items unwrapped from {json}', () => {
		const branches = runBranches([[{ json: { a: 1 }, pairedItem: lineage }], [{ json: { a: 2 }, binary: { file: { id: 'b1' } } }]], 'out');
		expect(branches).toEqual([
			{ key: '0', port: 0, items: [{ json: { a: 1 }, binary: [], lineage: lineageOf(lineage) }] },
			{ key: '1', port: 1, items: [{ json: { a: 2 }, binary: ['file'] }] }
		]);
		expect(itemCount(branches!)).toBe(2);
	});

	it('reads an input map as one branch per destination port', () => {
		expect(runBranches({ main: [{ json: {}, pairedItem: lineage }] }, 'in')).toEqual([{ key: 'main', port: 'main', items: [{ json: {}, binary: [], lineage: lineageOf(lineage) }] }]);
	});

	it('keeps an empty port as an empty branch, so an IF shows "0 items" on false', () => {
		expect(runBranches([[{ json: { a: 1 } }], []], 'out')?.map((branch) => branch.items.length)).toEqual([1, 0]);
	});

	it('reads a flat output list as one stream', () => {
		expect(runBranches([{ json: { a: 1 } }, { json: { a: 2 } }], 'out')?.[0].items).toHaveLength(2);
	});

	it('gives up on shapes it does not know, so the caller shows JSON', () => {
		expect(runBranches('text', 'out')).toBeNull();
		expect(runBranches({ main: 'oops' }, 'in')).toBeNull();
		expect(runBranches(null, 'in')).toEqual([]);
	});
});

describe('lineage', () => {
	// Stamps shaped as the engine writes them (seen on a real run: a manual
	// trigger, a Code node making three items of one, a Code node mapping
	// them one to one, a Code node dropping one, then a Set node).
	const origin = (sourceNodeId: string, itemIndex: number, extra: Record<string, unknown> = {}) => ({ sourceNodeId, runIndex: 0, itemIndex, ...extra });
	const fanned = (itemIndex: number) => origin('prepare', itemIndex, { sourcePort: 'main', parent: origin('manual', 0) });
	const lost = (sourceNodeId: string, itemIndex: number) => origin(sourceNodeId, itemIndex, { lost: true });

	it('reads the nearest origin first, then the fan-outs it came through', () => {
		const keys = lineageOf(fanned(2));
		expect(keys).toHaveLength(2);
		expect(keys![1]).toBe(lineageOf(origin('manual', 0))![0]);
	});

	it('has nothing to pair by when the item is unstamped or malformed', () => {
		expect(lineageOf(undefined)).toBeUndefined();
		expect(lineageOf({ sourceNodeId: 'x', itemIndex: '0', runIndex: 0 })).toBeUndefined();
		expect(lineageOf('manual')).toBeUndefined();
	});

	it('keeps a lost level as the last key, since nothing is known above it', () => {
		expect(lineageOf(lost('shape', 0))).toHaveLength(1);
		expect(lineageOf(origin('split', 1, { parent: { ...lost('merge', 0), parent: origin('manual', 0) } }))).toHaveLength(2);
	});

	it('reads at most sixteen levels of a cyclic or runaway chain', () => {
		const loop: Record<string, unknown> = origin('loop', 0);
		loop.parent = loop;
		expect(lineageOf(loop)).toHaveLength(16);
	});

	it('keeps node ids and ports with colons apart', () => {
		const a = lineageOf(origin('a:b', 0, { sourcePort: 'c' }));
		const b = lineageOf(origin('a', 0, { sourcePort: 'b:c' }));
		expect(pairedWith(a, b)).toBe(false);
	});

	it('pairs a one-to-one item with the input it inherited its origin from', () => {
		expect(pairedWith(lineageOf(fanned(1)), lineageOf(fanned(1)))).toBe(true);
		expect(pairedWith(lineageOf(fanned(1)), lineageOf(fanned(0)))).toBe(false);
	});

	it('pairs every item of a fan-out with the one input it came from, in both directions', () => {
		const input = lineageOf(origin('manual', 0));
		expect(pairedWith(lineageOf(fanned(0)), input)).toBe(true);
		expect(pairedWith(input, lineageOf(fanned(2)))).toBe(true);
		// Siblings share an ancestor but are not the same item.
		expect(pairedWith(lineageOf(fanned(0)), lineageOf(fanned(1)))).toBe(false);
	});

	it('does not pair an item whose lineage the node lost with anything it read', () => {
		for (const index of [0, 1, 2]) {
			expect(pairedWith(lineageOf(lost('shape', 0)), lineageOf(fanned(index)))).toBe(false);
		}
	});

	it('pairs items after a lost node when the next node passes the stamp on', () => {
		expect(pairedWith(lineageOf(lost('shape', 1)), lineageOf(lost('shape', 1)))).toBe(true);
		expect(pairedWith(lineageOf(lost('shape', 1)), lineageOf(lost('shape', 0)))).toBe(false);
	});

	it('pairs a lost input with the pointer the engine stamps on its output', () => {
		const pointer = lineageOf(origin('shape', 1, { sourcePort: 'main' }));
		expect(pairedWith(lineageOf(lost('shape', 1)), pointer)).toBe(true);
		expect(pairedWith(pointer, lineageOf(lost('shape', 1)))).toBe(true);
		expect(pairedWith(lineageOf(lost('shape', 0)), pointer)).toBe(false);
		expect(pairedWith(lineageOf(lost('other', 1)), pointer)).toBe(false);
		// Two different ports of one node are still different items.
		expect(pairedWith(pointer, lineageOf(origin('shape', 1, { sourcePort: 'other' })))).toBe(false);
	});

	it('never pairs an item without lineage', () => {
		const some = lineageOf(origin('manual', 0));
		expect(pairedWith(undefined, some)).toBe(false);
		expect(pairedWith(some, null)).toBe(false);
		expect(pairedWith([], [])).toBe(false);
	});
});

describe('withoutLineage', () => {
	it('drops pairedItem from output and input items and leaves the rest', () => {
		expect(withoutLineage([[{ json: { a: 1 }, pairedItem: lineage }]])).toEqual([[{ json: { a: 1 } }]]);
		expect(withoutLineage({ main: [{ json: {}, pairedItem: lineage }] })).toEqual({ main: [{ json: {} }] });
	});
});

describe('table', () => {
	it('collects columns in first-seen order across items', () => {
		const items = [{ json: { id: 1, name: 'a' }, binary: [] }, { json: { id: 2, email: 'x' }, binary: [] }];
		expect(tableColumns(items)).toEqual({ columns: ['id', 'name', 'email'], hidden: 0, scalar: false });
	});

	it('flags scalar items so they get a value column', () => {
		expect(tableColumns([{ json: 'hi', binary: [] }]).scalar).toBe(true);
	});

	it('shows strings bare and the rest as compact JSON, cut when long', () => {
		expect(cellText('x')).toBe('x');
		expect(cellText({ a: [1, 2] })).toBe('{"a":[1,2]}');
		expect(cellText(null)).toBe('null');
		expect(cellText(undefined)).toBe('');
		expect(cellText('y'.repeat(500))).toHaveLength(161);
	});

	it('names value kinds', () => {
		expect([1, 's', true, null, [], {}, undefined].map(valueKind)).toEqual(['number', 'string', 'boolean', 'null', 'array', 'object', 'empty']);
	});
});

describe('search', () => {
	const items = [{ json: { name: 'Ada' }, binary: [] }, { json: { name: 'Grace' }, binary: ['invoice'] }];

	it('matches keys and values case-insensitively, and binary property names', () => {
		expect(matchingItems(items, 'ada')).toEqual([0]);
		expect(matchingItems(items, 'NAME')).toEqual([0, 1]);
		expect(matchingItems(items, 'invoice')).toEqual([1]);
		expect(matchingItems(items, '  ')).toEqual([0, 1]);
	});

	it('splits text around matches for highlighting', () => {
		expect(highlightParts('Grace Hopper', 'ho')).toEqual([
			{ text: 'Grace ', match: false },
			{ text: 'Ho', match: true },
			{ text: 'pper', match: false }
		]);
		expect(highlightParts('abc', '')).toEqual([{ text: 'abc', match: false }]);
	});
});

describe('schemaOf', () => {
	it('merges fields across items with kinds, samples and nested paths', () => {
		const schema = schemaOf([
			{ json: { id: 1, customer: { name: 'Ada', 'first name': 'A' }, tags: ['x'] }, binary: [] },
			{ json: { id: 'two', customer: { name: 'Bo' }, extra: null }, binary: [] }
		]);
		expect(schema.map((field) => [field.key, field.kind])).toEqual([
			['id', 'mixed'],
			['customer', 'object'],
			['tags', 'array'],
			['extra', 'null']
		]);
		const customer = schema[1];
		expect(customer.children.map((field) => field.path)).toEqual(['customer.name', 'customer["first name"]']);
		expect(customer.children[0].sample).toBe('Ada');
		expect(schema[2].children[0]).toMatchObject({ path: 'tags[0]', kind: 'string', sample: 'x' });
	});

	it('turns a path into the expression a drag would insert', () => {
		expect(fieldExpression('customer.name')).toBe('{{ $json.customer.name }}');
		expect(fieldExpression('["first name"]')).toBe('{{ $json["first name"] }}');
	});
});
