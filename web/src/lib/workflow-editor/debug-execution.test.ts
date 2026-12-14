import { describe, expect, it } from 'vitest';

import type { Definition, ExecutionNodeRunResource, Node as WorkflowNode } from '#lib/api/generated/models/index.js';

import { DATA_TABLE_NODE_TYPE, debugPins } from './debug-execution';
import { PINNED_DATA_LIMIT_BYTES } from './pinned-data';

const base: Definition = {
	type: 'kilasflow.set',
	version: 1,
	displayName: 'Set',
	category: 'Transform',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};
const note: Definition = { ...base, type: 'kilasflow.stickyNote', displayName: 'Sticky Note', category: 'Annotation', group: ['organization'] };
const table: Definition = { ...base, type: DATA_TABLE_NODE_TYPE, displayName: 'Data table' };
const definitions = [base, note, table];

function node(id: string, type = 'kilasflow.set', name = id): WorkflowNode {
	return { id, name, type, typeVersion: 1, position: { x: 0, y: 0 } };
}

let sequence = 0;
function ran(nodeId: string, output: unknown, status = 'succeeded'): ExecutionNodeRunResource {
	sequence += 1;
	return { nodeId, output, status, attempt: 0, runIndex: 0, sequence, startedAt: '2026-12-14T00:00:00Z' };
}

describe('debugPins', () => {
	it('pins each node with what it put out in the run, by node ID', () => {
		const nodes = [node('a', 'kilasflow.set', 'Renamed since'), node('b')];
		const result = debugPins(nodes, definitions, [ran('a', [[{ json: { x: 1 } }]]), ran('b', [[{ json: { y: 2 } }, { json: { y: 3 } }]])], undefined);
		expect(result.pins).toEqual(
			new Map([
				['a', [{ json: { x: 1 } }]],
				['b', [{ json: { y: 2 } }, { json: { y: 3 } }]]
			])
		);
		expect(result.skipped).toEqual([]);
	});

	it('uses the attempt that decided the node, not a failed earlier one', () => {
		const result = debugPins([node('a')], definitions, [ran('a', [[{ json: { try: 1 } }]], 'failed'), ran('a', [[{ json: { try: 2 } }]])], undefined);
		expect(result.pins.get('a')).toEqual([{ json: { try: 2 } }]);
	});

	it('keeps a pin that is already there, and passes over nodes the run never reached', () => {
		const result = debugPins([node('a'), node('b'), node('c')], definitions, [ran('a', [[{ json: {} }]]), ran('c', undefined, 'failed')], { a: [{ json: { typed: true } }] });
		expect(result.pins.size).toBe(0);
		expect(result.skipped).toEqual([]);
	});

	it('names each node whose output cannot be pinned faithfully, and pins none of it', () => {
		const big = 'x'.repeat(PINNED_DATA_LIMIT_BYTES);
		const nodes = [node('bin'), node('big'), node('secret'), node('rows', DATA_TABLE_NODE_TYPE), node('ok')];
		const runs = [
			ran('bin', [[{ json: {}, binary: { data: { mimeType: 'image/png' } } }]]),
			ran('big', [[{ json: { big } }]]),
			ran('secret', [[{ json: { apiKey: '[redacted]' } }]]),
			ran('rows', [[{ json: { count: 3 } }]]),
			ran('ok', [[{ json: { fine: true } }]])
		];
		const result = debugPins(nodes, definitions, runs, undefined);
		expect([...result.pins.keys()]).toEqual(['ok']);
		expect(result.skipped.map((skip) => [skip.nodeID, skip.reason])).toEqual([
			['bin', 'binary'],
			['big', 'too-large'],
			['secret', 'redacted'],
			['rows', 'data-table']
		]);
	});

	it('never pins an annotation, and ignores runs of nodes deleted since', () => {
		const result = debugPins([node('n', 'kilasflow.stickyNote')], definitions, [ran('n', [[{ json: {} }]]), ran('gone', [[{ json: {} }]])], undefined);
		expect(result.pins.size).toBe(0);
	});
});
