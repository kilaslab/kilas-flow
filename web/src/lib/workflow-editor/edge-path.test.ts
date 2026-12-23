import { Position } from '@xyflow/svelte';
import { describe, expect, it } from 'vitest';

import {
	attachmentEdgeGeometry,
	BACKWARD_DROP,
	FORWARD_GAP,
	mainEdgeGeometry,
	NAMED_CURVE,
	NAMED_STRETCH,
	roundedPolyline,
	type EdgeEnds
} from './edge-path';

function ends(sourceX: number, sourceY: number, targetX: number, targetY: number): EdgeEnds {
	return { sourceX, sourceY, targetX, targetY, sourcePosition: Position.Right, targetPosition: Position.Left };
}

const isCurve = (path: string) => /\bC\b|C\s*-?\d/.test(path) && !/L/.test(path);
const isStepped = (path: string) => /L/.test(path);

describe('mainEdgeGeometry', () => {
	it('draws a forward wire whose handles are a few pixels apart as one curve, not a kinked step', () => {
		// The case from the screenshot: trigger handle at y=957, agent handle at y=950.
		const [path] = mainEdgeGeometry(ends(228, 957, 568, 950));
		expect(isCurve(path)).toBe(true);
		expect(path.startsWith('M228,957')).toBe(true);
		expect(path.endsWith('568,950')).toBe(true);
	});

	it('draws a level forward wire as a curve too', () => {
		expect(isCurve(mainEdgeGeometry(ends(0, 100, 300, 100))[0])).toBe(true);
	});

	it('draws a forward wire with a large vertical drop as a curve', () => {
		expect(isCurve(mainEdgeGeometry(ends(0, 0, 300, 400))[0])).toBe(true);
	});

	it('runs a wire with a name on it straight past the name, and leaves room for the curve', () => {
		const [far, , labelY] = mainEdgeGeometry(ends(0, 0, 400, 300), true);
		expect(far.startsWith(`M0,0 L${NAMED_STRETCH},0`)).toBe(true);
		expect(far.endsWith('400,300')).toBe(true);
		expect(labelY).toBeCloseTo(150);
		const [near] = mainEdgeGeometry(ends(0, 0, 150, 300), true);
		expect(near.startsWith(`M0,0 L${150 - NAMED_CURVE},0`)).toBe(true);
		// With no room at all it is the wire it always was.
		expect(mainEdgeGeometry(ends(0, 0, 60, 300), true)).toEqual(mainEdgeGeometry(ends(0, 0, 60, 300)));
	});

	it('puts the label at the midpoint of a forward wire', () => {
		const [, labelX, labelY] = mainEdgeGeometry(ends(100, 200, 500, 300));
		expect(labelX).toBeCloseTo(300);
		expect(labelY).toBeCloseTo(250);
	});

	it('uses a curve exactly at the forward gap and a stepped route one pixel short of it', () => {
		expect(isCurve(mainEdgeGeometry(ends(0, 0, FORWARD_GAP, 50))[0])).toBe(true);
		expect(isStepped(mainEdgeGeometry(ends(0, 0, FORWARD_GAP - 1, 50))[0])).toBe(true);
	});

	it('routes a level backward wire under both nodes instead of straight back through them', () => {
		// A loop back: the target sits left of the source, at the same height.
		const [path, labelX, labelY] = mainEdgeGeometry(ends(600, 100, 100, 100));
		expect(isStepped(path)).toBe(true);
		expect(path).toMatch(/Q/); // rounded corners
		expect(path.startsWith('M600 100')).toBe(true);
		expect(path.endsWith('L100 100')).toBe(true);
		expect(labelY).toBe(100 + BACKWARD_DROP);
		expect(labelX).toBe(350);
		// Every point on the return run is below the handles.
		const ys = [...path.matchAll(/-?\d+(?:\.\d+)?/g)].map(Number).filter((_, i) => i % 2 === 1);
		expect(Math.max(...ys)).toBe(100 + BACKWARD_DROP);
	});

	it('runs a backward wire between two rows that are far apart vertically', () => {
		const [, , labelY] = mainEdgeGeometry(ends(600, 0, 100, 600));
		expect(labelY).toBe(300);
	});

	it('runs a backward wire under the lower handle when the rows are close', () => {
		const [, , labelY] = mainEdgeGeometry(ends(600, 0, 100, 150));
		expect(labelY).toBe(150 + BACKWARD_DROP);
	});

	it('returns finite label coordinates for zero-length and backward wires', () => {
		for (const e of [ends(10, 10, 10, 10), ends(500, 0, 0, 300)]) {
			const [path, x, y] = mainEdgeGeometry(e);
			expect(path.length).toBeGreaterThan(0);
			expect(Number.isFinite(x)).toBe(true);
			expect(Number.isFinite(y)).toBe(true);
		}
	});
});

describe('roundedPolyline', () => {
	it('draws a straight segment without corners', () => {
		expect(roundedPolyline([[0, 0], [10, 0]], 16)).toBe('M0 0L10 0');
	});

	it('shrinks the radius to half the shorter segment at a tight corner', () => {
		// Segments of 10 and 40: radius 16 would overshoot the first, so 5 is used.
		expect(roundedPolyline([[0, 0], [10, 0], [10, 40]], 16)).toBe('M0 0L5 0Q10 0 10 5L10 40');
	});

	it('leaves a sharp corner where a segment has zero length', () => {
		expect(roundedPolyline([[0, 0], [0, 0], [10, 0]], 16)).toBe('M0 0L0 0L10 0');
	});

	it('returns an empty path for no points', () => {
		expect(roundedPolyline([], 16)).toBe('');
	});
});

describe('attachmentEdgeGeometry', () => {
	it('is always a curve, whatever the direction', () => {
		const bottomToTop = { sourceX: 300, sourceY: 400, targetX: 200, targetY: 100, sourcePosition: Position.Top, targetPosition: Position.Bottom };
		expect(isCurve(attachmentEdgeGeometry(bottomToTop)[0])).toBe(true);
	});
});
