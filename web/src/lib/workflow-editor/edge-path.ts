import { getBezierPath, type Position } from '@xyflow/svelte';

export interface EdgeEnds {
	sourceX: number;
	sourceY: number;
	targetX: number;
	targetY: number;
	sourcePosition: Position;
	targetPosition: Position;
}

/** [path, labelX, labelY] — the part of xyflow's path result the canvas uses. */
export type EdgeGeometry = [path: string, labelX: number, labelY: number];

/**
 * How much room, in flow pixels, a forward wire needs between its two
 * handles before a curve reads well. Below it the target sits level with or
 * behind the source, and a bezier would bow back through both nodes.
 */
export const FORWARD_GAP = 40;

/**
 * How far a wire that carries its output's name on it (a Switch with four
 * outputs or more) runs straight before it curves: past the longest name, and
 * less where the next step is so near that no room would be left for the curve.
 */
export const NAMED_STRETCH = 120;
export const NAMED_CURVE = 72;

/**
 * A wire that runs backwards leaves its source to the right, drops below the
 * nodes, runs back along there and climbs into its target from the left.
 * BACKWARD_OFFSET is how far it travels straight out of a handle before
 * turning; BACKWARD_DROP is how far below the lower handle the return run
 * sits, enough to clear a node body and its name. BACKWARD_RADIUS rounds each
 * corner so the turns read as bends, not kinks.
 */
export const BACKWARD_OFFSET = 24;
export const BACKWARD_DROP = 110;
export const BACKWARD_RADIUS = 16;

/**
 * The path for a main (item-carrying) wire.
 *
 * A wire whose target is ahead of its source is a smooth curve. The stepped
 * path it used to be bent twice whenever the two handles were a few pixels
 * apart vertically, which read as a broken line. A wire that runs backwards
 * (a loop, or a node dragged behind its source) cannot be a curve without
 * bowing through both nodes, so it is routed around them instead.
 */
export function mainEdgeGeometry(ends: EdgeEnds, named = false): EdgeGeometry {
	const gap = ends.targetX - ends.sourceX;
	if (gap >= FORWARD_GAP) {
		// Where names sit on the wires, one under the other, a wire that bent at
		// once ran behind the names of its neighbours and came out in pieces.
		const straight = named ? Math.max(0, Math.min(NAMED_STRETCH, gap - NAMED_CURVE)) : 0;
		const [path, labelX, labelY] = getBezierPath({ ...ends, sourceX: ends.sourceX + straight });
		return [straight > 0 ? `M${ends.sourceX},${ends.sourceY} L${path.slice(1)}` : path, labelX, labelY];
	}
	return backwardGeometry(ends);
}

/** The path for an attachment wire (model, memory, tool, parser): always a curve. */
export function attachmentEdgeGeometry(ends: EdgeEnds): EdgeGeometry {
	const [path, labelX, labelY] = getBezierPath(ends);
	return [path, labelX, labelY];
}

function backwardGeometry({ sourceX, sourceY, targetX, targetY }: EdgeEnds): EdgeGeometry {
	const outX = sourceX + BACKWARD_OFFSET;
	const inX = targetX - BACKWARD_OFFSET;
	// Far enough apart vertically, the return run fits between the two rows;
	// otherwise it goes under both, so it never crosses a node body.
	const runY =
		Math.abs(targetY - sourceY) > 2 * BACKWARD_DROP ? (sourceY + targetY) / 2 : Math.max(sourceY, targetY) + BACKWARD_DROP;
	const points: Array<[number, number]> = [
		[sourceX, sourceY],
		[outX, sourceY],
		[outX, runY],
		[inX, runY],
		[inX, targetY],
		[targetX, targetY]
	];
	return [roundedPolyline(points, BACKWARD_RADIUS), (outX + inX) / 2, runY];
}

/**
 * An SVG path through the points with each interior corner replaced by a
 * quadratic curve of the given radius. The radius shrinks at a corner whose
 * neighbouring segments are too short for it, so the curve never overshoots.
 */
export function roundedPolyline(points: Array<[number, number]>, radius: number): string {
	const [first, ...rest] = points;
	if (!first) return '';
	let d = `M${first[0]} ${first[1]}`;
	for (let i = 1; i < points.length - 1; i++) {
		const [px, py] = points[i - 1];
		const [cx, cy] = points[i];
		const [nx, ny] = points[i + 1];
		const inLength = Math.hypot(cx - px, cy - py);
		const outLength = Math.hypot(nx - cx, ny - cy);
		const r = Math.min(radius, inLength / 2, outLength / 2);
		if (r <= 0) {
			d += `L${cx} ${cy}`;
			continue;
		}
		const ax = cx - ((cx - px) / inLength) * r;
		const ay = cy - ((cy - py) / inLength) * r;
		const bx = cx + ((nx - cx) / outLength) * r;
		const by = cy + ((ny - cy) / outLength) * r;
		d += `L${ax} ${ay}Q${cx} ${cy} ${bx} ${by}`;
	}
	const last = rest[rest.length - 1];
	if (last) d += `L${last[0]} ${last[1]}`;
	return d;
}
