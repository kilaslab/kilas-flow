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

/**
 * Pixels between the canvas's bottom edge and the run buttons (Execute and
 * Open chat), which sit centred at the bottom. In a canvas narrow enough that
 * the centred group would reach into the minimap in the bottom-right corner
 * — a 1024 px window with the right rail open is enough — the group lifts
 * above the minimap instead of covering it. Unmeasured (0), it stays down.
 */
export function runButtonsBottom(canvasWidth: number, buttonsWidth: number, minimap: boolean): number {
	if (!minimap || canvasWidth <= 0 || buttonsWidth <= 0) return RUN_BUTTONS_BOTTOM;
	const buttonsRight = (canvasWidth + buttonsWidth) / 2;
	const minimapLeft = canvasWidth - PANEL_MARGIN - MINIMAP_WIDTH;
	return buttonsRight + RUN_BUTTONS_GAP > minimapLeft ? MINIMAP_BOTTOM + MINIMAP_HEIGHT + RUN_BUTTONS_GAP : RUN_BUTTONS_BOTTOM;
}

/** A minimap over a few nodes is noise; on a 63-node import it is the only way to know where you are. */
export function showsMinimap(nodeCount: number, narrow: boolean): boolean {
	return nodeCount > 12 && !narrow;
}

export type Viewport = { x: number; y: number; zoom: number };
export type Box = { x: number; y: number; width: number; height: number };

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
