import { describe, expect, it } from 'vitest';

import type { Connection, Node } from '#lib/api/generated/models/index.js';

import { staleRunNodes, type RunGraph } from './stale-run';

const node = (id: string, parameters: Record<string, unknown> = {}): Node => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, parameters });
const wire = (source: string, target: string, port = 'main'): Connection => ({ id: `${source}-${target}`, kind: 'main', source: { nodeId: source, port }, target: { nodeId: target, port: 'main' } });

// trigger → a → b, and trigger → c on a branch of its own.
const run: RunGraph = {
	nodes: [node('trigger'), node('a', { value: 1 }), node('b'), node('c')],
	connections: [wire('trigger', 'a'), wire('a', 'b'), wire('trigger', 'c')]
};

describe('staleRunNodes (FEAT-p1k6ve)', () => {
	it('finds nothing stale when only positions and names moved', () => {
		const moved: RunGraph = { ...run, nodes: run.nodes!.map((n) => ({ ...n, name: `${n.name} renamed`, position: { x: 40, y: 80 } })) };
		expect(staleRunNodes(run, moved).size).toBe(0);
	});

	it('marks an edited node and everything downstream of it, and nothing else', () => {
		const edited: RunGraph = { ...run, nodes: run.nodes!.map((n) => (n.id === 'a' ? { ...n, parameters: { value: 2 } } : n)) };
		expect([...staleRunNodes(run, edited)].sort()).toEqual(['a', 'b']);
	});

	it('marks a node whose wiring changed, a new node, and a node switched off', () => {
		const rewired: RunGraph = { ...run, connections: [wire('trigger', 'a'), wire('c', 'b'), wire('trigger', 'c')] };
		expect([...staleRunNodes(run, rewired)]).toEqual(['b']);

		const grown: RunGraph = { nodes: [...run.nodes!, node('d')], connections: [...run.connections!, wire('c', 'd')] };
		expect([...staleRunNodes(run, grown)]).toEqual(['d']);

		const off: RunGraph = { ...run, nodes: run.nodes!.map((n) => (n.id === 'c' ? { ...n, disabled: true } : n)) };
		expect([...staleRunNodes(run, off)]).toEqual(['c']);
	});

	it('marks a node whose pinned data changed since the run', () => {
		const pinned: RunGraph = { ...run, pinData: { a: [{ json: { pinned: true } }] } };
		expect([...staleRunNodes(run, pinned)].sort()).toEqual(['a', 'b']);
		expect(staleRunNodes(pinned, pinned).size).toBe(0);
	});
});
