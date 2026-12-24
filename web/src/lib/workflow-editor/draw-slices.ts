import type { Viewport } from './motion';

/**
 * Draws the steps that a new view brings in a few at a time.
 *
 * Undo of a Tidy up goes from a view with some steps in it back to one with all
 * of them. For 300 steps that put 200 tiles and their wires on the page in one
 * go, and the page stood still for a fifth of a second. The ones already there
 * now move at once, and the rest follow over the next frames.
 */

/** How many tiles are put on the page in one frame. */
export const TILES_PER_FRAME = 40;

type Tile = { id: string; position: { x: number; y: number }; hidden?: boolean; measured?: { width?: number; height?: number } };
type Wire = { source: string; target: string; hidden?: boolean };
type Canvas<N extends Tile, E extends Wire> = { nodes: N[]; edges: E[] };

/**
 * The tiles that `view` shows and the page does not hold yet, after the first
 * frame's worth, in the order of the document.
 */
export function tilesToFollow(nodes: readonly Tile[], drawn: ReadonlySet<string>, view: Viewport, pane: { width: number; height: number }): string[] {
	const right = (pane.width - view.x) / view.zoom;
	const bottom = (pane.height - view.y) / view.zoom;
	const left = -view.x / view.zoom;
	const top = -view.y / view.zoom;
	return nodes
		.filter(({ id, position, measured }) => !drawn.has(id) && position.x < right && position.y < bottom && position.x + (measured?.width ?? 0) > left && position.y + (measured?.height ?? 0) > top)
		.slice(TILES_PER_FRAME)
		.map((node) => node.id);
}

/** The canvas with exactly these tiles left out, and the wires that end at one. What does not change keeps its object, a list too. */
export function leaveOut<N extends Tile, E extends Wire>(canvas: Canvas<N, E>, left: ReadonlySet<string>): Canvas<N, E> {
	return {
		nodes: changed(canvas.nodes, (node) => withHidden(node, left.has(node.id))),
		edges: changed(canvas.edges, (edge) => withHidden(edge, left.has(edge.source) || left.has(edge.target)))
	};
}

function changed<T>(items: T[], change: (item: T) => T): T[] {
	const next = items.map(change);
	return next.every((item, index) => item === items[index]) ? items : next;
}

function withHidden<T extends { hidden?: boolean }>(item: T, hidden: boolean): T {
	if (Boolean(item.hidden) === hidden) return item;
	const next = { ...item };
	if (hidden) next.hidden = true;
	else delete next.hidden;
	return next;
}
