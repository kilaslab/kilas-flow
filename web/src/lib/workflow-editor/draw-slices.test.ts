import { describe, expect, it } from 'vitest';

import { leaveOut, TILES_PER_FRAME, tilesToFollow } from './draw-slices';

const pane = { width: 1000, height: 500 };
const tile = (id: string, x: number, y = 0) => ({ id, position: { x, y }, measured: { width: 68, height: 68 } });

describe('drawing a new view in slices', () => {
	it('lets the first frame have its share, and leaves out what is drawn or out of view', () => {
		const nodes = Array.from({ length: 300 }, (_, index) => tile(`n${index}`, index * 100));
		// At a tenth of its size the pane shows 100 of them, and 10 are on the page.
		const drawn = new Set(nodes.slice(0, 10).map((node) => node.id));
		const follow = tilesToFollow(nodes, drawn, { x: 0, y: 0, zoom: 0.1 }, pane);
		expect(follow).toHaveLength(100 - 10 - TILES_PER_FRAME);
		expect(follow[0]).toBe(`n${10 + TILES_PER_FRAME}`);
		expect(follow.at(-1)).toBe('n99');
	});

	it('counts a tile that is partly in view', () => {
		const nodes = [...Array.from({ length: TILES_PER_FRAME }, (_, index) => tile(`n${index}`, 0)), tile('left', -60), tile('above', 0, -60), tile('gone', -70)];
		expect(tilesToFollow(nodes, new Set(), { x: 0, y: 0, zoom: 1 }, pane)).toEqual(['left', 'above']);
	});

	it('hides a tile with its wires, and gives back both', () => {
		const canvas = { nodes: [tile('a', 0), tile('b', 1), tile('c', 2)], edges: [{ source: 'a', target: 'b' }, { source: 'b', target: 'c' }] };
		const less = leaveOut(canvas, new Set(['c']));
		expect(less.nodes.map((node) => Boolean((node as { hidden?: boolean }).hidden))).toEqual([false, false, true]);
		expect(less.edges.map((edge) => Boolean((edge as { hidden?: boolean }).hidden))).toEqual([false, true]);
		expect(less.nodes[0]).toBe(canvas.nodes[0]);
		expect(less.edges[0]).toBe(canvas.edges[0]);
		const all = leaveOut(less, new Set());
		expect(all).toEqual(canvas);
		expect(all.nodes[1]).toBe(canvas.nodes[1]);
		// Nothing to change is no change, so nothing is drawn anew.
		expect(leaveOut(canvas, new Set()).nodes).toBe(canvas.nodes);
	});
});
