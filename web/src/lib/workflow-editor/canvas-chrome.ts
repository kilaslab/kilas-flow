/**
 * Where the canvas's floating chrome sits, and how the view follows a node.
 *
 * The zoom controls and the minimap are two overlays on one canvas. Left to
 * their defaults the minimap was drawn exactly over the zoom, fit and tidy
 * buttons on any workflow past twelve nodes, so none of them could be clicked
 * (BUG-bcahaj). Each now owns a corner: the controls bottom-left and the
 * minimap bottom-right as in n8n. The run buttons hold the bottom centre, and
 * the chat lives in the dock under the canvas (FEAT-rwitwa), not over it.
 */

/** Svelte Flow's own `.svelte-flow__panel` margin, which places both the controls and the minimap. */
export const PANEL_MARGIN = 15;
/** The minimap's size, passed to `<MiniMap>`. */
export const MINIMAP_WIDTH = 200;
export const MINIMAP_HEIGHT = 150;
/**
 * The minimap's distance from the canvas's bottom edge. The panel margin alone
 * left it over the bottom-right "Svelte Flow" attribution, about 19 px tall.
 */
export const MINIMAP_BOTTOM = 26;

/** The run buttons' bottom offset with nothing beneath them (`bottom-4`). */
export const RUN_BUTTONS_BOTTOM = 16;
/** Space kept between the run buttons and the minimap, beside it or below them. */
const RUN_BUTTONS_GAP = 12;

/** Where the run buttons sit, and whether the minimap stays to make room for them. */
export type RunButtonsPlacement = {
	/** Pixels between the canvas's bottom edge and the run buttons. */
	bottom: number;
	/** The minimap is drawn; false where it gives way to the run buttons. */
	minimap: boolean;
};

/**
 * Where the run buttons (Execute and Open chat) sit, centred at the bottom
 * of a canvas `canvas` in size, and whether the minimap keeps its corner.
 *
 * In a canvas narrow enough that the centred group would reach into the
 * minimap in the bottom-right corner — a 1024 px window with the right rail
 * open is enough — the group lifts above the minimap instead of covering it.
 * Lifted, it needs about 230 px of height, which a short window with the
 * dock open does not leave the canvas: there the group stays down and the
 * minimap is not drawn, because running the workflow matters more than the
 * overview. Before the canvas's width or the group is measured (0) the
 * group stays down; before the canvas's height is, it lifts as it would in a
 * tall canvas. Either way the minimap stays.
 */
export function runButtonsPlacement(canvas: { width: number; height: number }, buttons: { width: number; height: number }, minimap: boolean): RunButtonsPlacement {
	const down = { bottom: RUN_BUTTONS_BOTTOM, minimap };
	if (!minimap || canvas.width <= 0 || buttons.width <= 0) return down;
	const buttonsRight = (canvas.width + buttons.width) / 2;
	const minimapLeft = canvas.width - PANEL_MARGIN - MINIMAP_WIDTH;
	if (buttonsRight + RUN_BUTTONS_GAP <= minimapLeft) return down;
	const lifted = MINIMAP_BOTTOM + MINIMAP_HEIGHT + RUN_BUTTONS_GAP;
	// The lifted group keeps the same margin above it as below it unlifted.
	if (canvas.height > 0 && lifted + buttons.height + RUN_BUTTONS_BOTTOM > canvas.height) return { bottom: RUN_BUTTONS_BOTTOM, minimap: false };
	return { bottom: lifted, minimap };
}

/** A minimap over a few nodes is noise; on a 63-node import it is the only way to know where you are. */
export function showsMinimap(nodeCount: number, narrow: boolean): boolean {
	return nodeCount > 12 && !narrow;
}

export type Viewport = { x: number; y: number; zoom: number };
export type Box = { x: number; y: number; width: number; height: number };

/** Whether all of a box (flow coordinates) is inside a canvas of `area`'s size. */
export function showsBox(box: Box, { x, y, zoom }: Viewport, area: { width: number; height: number }): boolean {
	return box.x * zoom + x >= 0 && box.y * zoom + y >= 0 && (box.x + box.width) * zoom + x <= area.width && (box.y + box.height) * zoom + y <= area.height;
}

/** Whether two views are the same to the eye. */
export function sameView(one: Viewport, other: Viewport): boolean {
	return Math.abs(one.x - other.x) < 1 && Math.abs(one.y - other.y) < 1 && Math.abs(one.zoom - other.zoom) < 0.005;
}

/**
 * The viewport that brings `node` (flow coordinates) fully into a canvas of
 * `area`'s size, or null when it is already there.
 *
 * Opening the inspector narrows the canvas, and a node near the right edge
 * ended up behind it while the view stayed put. Only an axis the node is out
 * of moves, and it moves to centre the node on that axis; the zoom is kept so
 * selecting never feels like the view jumped.
 */
export function viewportRevealing(node: Box, viewport: Viewport, area: { width: number; height: number }, margin = 16): Viewport | null {
	if (area.width <= 0 || area.height <= 0) return null;
	const { zoom } = viewport;
	const axis = (start: number, size: number, offset: number, extent: number): number => {
		const from = start * zoom + offset;
		const to = from + size * zoom;
		if (from >= margin && to <= extent - margin) return offset;
		return extent / 2 - (start + size / 2) * zoom;
	};
	const x = axis(node.x, node.width, viewport.x, area.width);
	const y = axis(node.y, node.height, viewport.y, area.height);
	if (x === viewport.x && y === viewport.y) return null;
	return { x, y, zoom };
}

/**
 * The viewport that moves a node out from under the minimap, or null when it
 * is clear of it. Whoever goes from step to step with the keyboard has to see
 * the one that has the focus (WCAG 2.4.11).
 */
export function viewportClearOfMinimap(node: Box, viewport: Viewport, area: { width: number; height: number }): Viewport | null {
	const { x, y, zoom } = viewport;
	const right = (node.x + node.width) * zoom + x;
	const bottom = (node.y + node.height) * zoom + y;
	if (right <= area.width - PANEL_MARGIN - MINIMAP_WIDTH || bottom <= area.height - MINIMAP_BOTTOM - MINIMAP_HEIGHT) return null;
	return { x, y: area.height / 2 - (node.y + node.height / 2) * zoom, zoom };
}

/**
 * The box to bring into view for a node and the one it was added to: both,
 * with room for the new node's toolbar beside them and its name below. Where
 * the two do not fit the canvas together, the new node alone.
 */
export function boxAround(node: Box, owner: Box, view: { zoom: number; area: { width: number; height: number } }, margin = 16): Box {
	// The toolbar is drawn at its own size at any zoom, centred over the node;
	// the name is part of the graph.
	const half = Math.max(node.width / 2, 76 / view.zoom);
	const centre = node.x + node.width / 2;
	const x = Math.min(centre - half, owner.x);
	const y = Math.min(node.y, owner.y);
	const box = { x, y, width: Math.max(centre + half, owner.x + owner.width) - x, height: Math.max(node.y + node.height + 44, owner.y + owner.height) - y };
	const fits = box.width * view.zoom <= view.area.width - 2 * margin && box.height * view.zoom <= view.area.height - 2 * margin;
	return fits ? box : node;
}

/**
 * The box to bring into view for a node picked on the canvas: the node and
 * what hangs off it (its name below, the + of its free outputs beside it), as
 * far as `reach` goes past its right and bottom edges. A step whose + lies
 * under the panel reads as the last step there can be. Where all of it does
 * not fit, the node alone.
 */
export function boxReaching(node: Box, reach: { right: number; below: number }, view: { zoom: number; area: { width: number; height: number } }, margin = 16): Box {
	const box = { ...node, width: node.width + Math.max(0, reach.right), height: node.height + Math.max(0, reach.below) };
	const fits = box.width * view.zoom <= view.area.width - 2 * margin && box.height * view.zoom <= view.area.height - 2 * margin;
	return fits ? box : node;
}

/**
 * The room kept around the workflow when all of it is shown. On a phone the
 * share of the width that is left at the right was less than the + of the last
 * step takes, so it was cut.
 */
export function fitPadding(width: number = globalThis.innerWidth): number | { top: number; bottom: number; left: number; right: `${number}px` } {
	return width < 640 ? { top: 0.15, bottom: 0.15, left: 0.15, right: '48px' } : 0.15;
}

/**
 * The room kept around the workflow above an open dock, where height is scarce:
 * little at the top, and at the bottom the run buttons and the name under the
 * lowest step, which a tile's own box leaves out.
 */
export function dockPadding(width: number = globalThis.innerWidth) {
	const sides = fitPadding(width);
	const { left, right } = typeof sides === 'number' ? { left: sides, right: sides } : sides;
	return { top: '24px', bottom: '80px', left, right } as const;
}

/** What a node's toolbar keeps from the canvas's edge, and from the tile. */
export const TOOLBAR_GAP = 8;
/** The room a node's name takes under its tile, in the graph's units. */
const NAME_ROOM = 36;

/**
 * How far a node's toolbar moves from its place, centred over the tile, so that
 * all of it stays on the canvas.
 *
 * It is wider than the tile it belongs to, so on a phone the toolbar of the first
 * and the last step ran off the side and took a button with it. It moves
 * sideways by what is missing, and goes under the node's name where there is no
 * room above. `tile` is the node on screen. A tile that leaves the canvas takes
 * its toolbar along.
 */
export function toolbarShift(tile: Box, toolbar: { width: number; height: number }, zoom: number, area: { width: number; height: number }): { x: number; y: number } {
	if (area.width <= 0 || area.height <= 0 || toolbar.width <= 0) return { x: 0, y: 0 };
	const left = tile.x + (tile.width - toolbar.width) / 2;
	const wanted = Math.max(TOOLBAR_GAP, Math.min(left, area.width - TOOLBAR_GAP - toolbar.width));
	// No further than where it still touches the tile's own side.
	const held = Math.max(tile.x + tile.width - toolbar.width, Math.min(tile.x, wanted));
	const x = toolbar.width > tile.width ? held - left : 0;
	const above = tile.y - TOOLBAR_GAP - toolbar.height;
	const below = tile.y + tile.height + NAME_ROOM * zoom + TOOLBAR_GAP;
	const flips = above < 0 && below + toolbar.height <= area.height;
	return { x, y: flips ? below - above : 0 };
}
