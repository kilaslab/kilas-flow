import type { Box, Viewport } from './canvas-chrome';

/**
 * Where the view goes when a Tidy up is undone or redone.
 *
 * Tidy up moves every step and then the view, so that all of them show. Undo
 * put the steps back and left the view: over a long chain that was an empty
 * stretch of canvas, zoomed far out. A Tidy up is one thing to a person, so
 * undo gives back what they saw before it, and redo what it showed.
 *
 * A view that was moved by hand since then is the person's own and stays.
 */
export type TidyViews = {
	/** Keeps the view of a Tidy up that turned `from` into `laidOut`. */
	keep: (laidOut: object, view: { from: object; before: Viewport; after: Viewport }) => void;
	/** The person moved the view by hand: from here on it is theirs. */
	letGo: () => void;
	/** The view for going from document `left` to `now`, or null where it stays as it is. */
	between: (left: object, now: object, shown: Viewport) => Viewport | null;
};

export function createTidyViews(): TidyViews {
	// Keyed by the document, which the undo history holds: it goes when that does.
	let held = new WeakMap<object, { from: object; before: Viewport; after: Viewport }>();
	return {
		letGo: () => void (held = new WeakMap()),
		keep: (laidOut, view) => void held.set(laidOut, view),
		between: (left, now, shown) => {
			const undone = held.get(left);
			if (undone?.from === now) return sameView(shown, undone.after) ? undone.before : null;
			const redone = held.get(now);
			if (redone?.from === left) return sameView(shown, redone.before) ? redone.after : null;
			return null;
		}
	};
}

/**
 * Whether two views show the same place. Height is left out: a notice that
 * comes or goes above the canvas moves the view by as much, so that the steps
 * stay where they are on screen, and nobody moved it. A pan by hand that only
 * goes up or down is told apart by letGo.
 */
function sameView(left: Viewport, right: Viewport): boolean {
	return Math.abs(left.x - right.x) < 1 && Math.abs(left.zoom - right.zoom) < 0.001;
}

/** The box around all of these, or null for none. */
export function boxOf(boxes: Iterable<Box>): Box | null {
	let left = Infinity;
	let top = Infinity;
	let right = -Infinity;
	let bottom = -Infinity;
	for (const box of boxes) {
		left = Math.min(left, box.x);
		top = Math.min(top, box.y);
		right = Math.max(right, box.x + box.width);
		bottom = Math.max(bottom, box.y + box.height);
	}
	return left === Infinity ? null : { x: left, y: top, width: right - left, height: bottom - top };
}
