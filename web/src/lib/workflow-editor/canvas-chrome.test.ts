import { describe, expect, it } from 'vitest';

import { boxAround, boxReaching, fitPadding, MINIMAP_BOTTOM, MINIMAP_HEIGHT, MINIMAP_WIDTH, PANEL_MARGIN, RUN_BUTTONS_BOTTOM, runButtonsPlacement, sameView, showsBox, showsMinimap, toolbarShift, viewportClearOfMinimap, viewportRevealing } from './canvas-chrome';

type Rect = { left: number; top: number; right: number; bottom: number };

function overlaps(a: Rect, b: Rect): boolean {
	return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
}

/**
 * The floating pieces of canvas chrome in the corners, laid out the way the
 * editor places them: controls bottom-left, minimap bottom-right, and Svelte
 * Flow's attribution under the minimap. The chat is in the dock under the
 * canvas, so no corner has to make room for it.
 */
function chrome(width: number, height: number, nodeCount: number) {
	const controls: Rect = { left: PANEL_MARGIN, top: height - PANEL_MARGIN - 4 * 26, right: PANEL_MARGIN + 26, bottom: height - PANEL_MARGIN };
	const minimap: Rect | null = showsMinimap(nodeCount, false)
		? { left: width - PANEL_MARGIN - MINIMAP_WIDTH, top: height - MINIMAP_BOTTOM - MINIMAP_HEIGHT, right: width - PANEL_MARGIN, bottom: height - MINIMAP_BOTTOM }
		: null;
	// Svelte Flow's attribution link, bottom-right, measured at about 59x19.
	const attribution: Rect = { left: width - 60, top: height - 20, right: width, bottom: height };
	return { controls, minimap, attribution };
}

describe('the run buttons', () => {
	// Execute and Open chat, centred at the bottom; 28 px tall (h-7), 32 on a coarse pointer.
	function buttons(width: number, height: number, buttonsWidth: number, minimap: boolean, buttonsHeight = 28) {
		const placement = runButtonsPlacement({ width, height }, { width: buttonsWidth, height: buttonsHeight }, minimap);
		const bottom = height - placement.bottom;
		const rect: Rect = { left: (width - buttonsWidth) / 2, top: bottom - buttonsHeight, right: (width + buttonsWidth) / 2, bottom };
		return { rect, minimap: placement.minimap };
	}

	it('never overlap the minimap, lifting above it on a canvas too narrow for both side by side', () => {
		for (const width of [520, 648, 720, 900, 1100, 1384]) {
			for (const buttonsWidth of [170, 300, 340]) {
				const { minimap } = chrome(width, 640, 63);
				const placed = buttons(width, 640, buttonsWidth, true);
				expect(placed.minimap, `${buttonsWidth}px buttons in ${width}px`).toBe(true);
				expect(overlaps(placed.rect, minimap!), `${buttonsWidth}px buttons in ${width}px`).toBe(false);
			}
		}
	});

	it('stay inside the canvas, and on one too short to lift them the minimap gives way instead', () => {
		for (const height of [160, 200, 231, 232, 236, 260, 400, 640]) {
			for (const width of [520, 648, 900, 1384]) {
				for (const buttonsHeight of [28, 32]) {
					const placed = buttons(width, height, 300, true, buttonsHeight);
					const where = `${width}x${height}, ${buttonsHeight}px buttons`;
					expect(placed.rect.top, where).toBeGreaterThanOrEqual(RUN_BUTTONS_BOTTOM);
					if (placed.minimap) expect(overlaps(placed.rect, chrome(width, height, 63).minimap!), where).toBe(false);
				}
			}
		}
		// Lifted, 28 px buttons need 188 + 28 + 16 px.
		expect(runButtonsPlacement({ width: 648, height: 231 }, { width: 300, height: 28 }, true)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: false });
		expect(runButtonsPlacement({ width: 648, height: 232 }, { width: 300, height: 28 }, true)).toEqual({ bottom: MINIMAP_BOTTOM + MINIMAP_HEIGHT + 12, minimap: true });
		// A short canvas wide enough for both keeps its minimap: nothing has to move.
		expect(runButtonsPlacement({ width: 1384, height: 200 }, { width: 300, height: 28 }, true)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: true });
	});

	it('stay down where they clear the minimap, or where there is none, or before they are measured', () => {
		const tall = { width: 0, height: 640 };
		expect(runButtonsPlacement({ ...tall, width: 1384 }, { width: 300, height: 28 }, true)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: true });
		expect(runButtonsPlacement({ ...tall, width: 648 }, { width: 300, height: 28 }, true).bottom).toBeGreaterThan(MINIMAP_BOTTOM + MINIMAP_HEIGHT);
		expect(runButtonsPlacement({ ...tall, width: 648 }, { width: 300, height: 28 }, false)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: false });
		expect(runButtonsPlacement(tall, { width: 300, height: 28 }, true)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: true });
		expect(runButtonsPlacement({ ...tall, width: 648 }, { width: 0, height: 0 }, true)).toEqual({ bottom: RUN_BUTTONS_BOTTOM, minimap: true });
		// A canvas whose height is not measured yet lifts them as a tall one would.
		expect(runButtonsPlacement({ width: 648, height: 0 }, { width: 300, height: 28 }, true)).toEqual({ bottom: MINIMAP_BOTTOM + MINIMAP_HEIGHT + 12, minimap: true });
	});
});

describe('canvas chrome', () => {
	it('shows the minimap only past twelve nodes and never on a narrow canvas', () => {
		expect(showsMinimap(12, false)).toBe(false);
		expect(showsMinimap(13, false)).toBe(true);
		expect(showsMinimap(300, true)).toBe(false);
	});

	it('never lets the minimap overlap the controls or the attribution', () => {
		for (const width of [480, 648, 900, 1100, 1384]) {
			for (const nodeCount of [0, 5, 12, 13, 63, 300]) {
				const { controls, minimap, attribution } = chrome(width, 640, nodeCount);
				if (minimap) {
					expect(overlaps(controls, minimap), `controls/minimap at ${width}px`).toBe(false);
					expect(overlaps(minimap, attribution), `minimap/attribution at ${width}px`).toBe(false);
				}
			}
		}
	});
});

describe('viewportRevealing', () => {
	const area = { width: 600, height: 500 };
	const tile = { x: 100, y: 100, width: 64, height: 64 };

	it('leaves the view alone when the node is already in sight', () => {
		expect(viewportRevealing(tile, { x: 0, y: 0, zoom: 1 }, area)).toBeNull();
	});

	it('pans a node hidden past the right edge back into the canvas', () => {
		// At x=0 the tile sits at 900..964 on screen, beyond a 600 px canvas:
		// this is the node that disappeared behind the opening inspector.
		const next = viewportRevealing({ ...tile, x: 900 }, { x: 0, y: 0, zoom: 1 }, area);
		expect(next).not.toBeNull();
		const left = 900 * next!.zoom + next!.x;
		expect(left).toBeGreaterThanOrEqual(0);
		expect(left + 64).toBeLessThanOrEqual(area.width);
		// Only the axis that was out of view moves.
		expect(next!.y).toBe(0);
		expect(next!.zoom).toBe(1);
	});

	it('pans a node above the canvas down into view and keeps the zoom', () => {
		const next = viewportRevealing(tile, { x: 0, y: -400, zoom: 0.5 }, area);
		expect(next).not.toBeNull();
		const top = 100 * 0.5 + next!.y;
		expect(top).toBeGreaterThanOrEqual(0);
		expect(top + 32).toBeLessThanOrEqual(area.height);
		expect(next!.x).toBe(0);
		expect(next!.zoom).toBe(0.5);
	});

	it('treats a node that is only partly visible as hidden', () => {
		expect(viewportRevealing({ ...tile, x: 560 }, { x: 0, y: 0, zoom: 1 }, area)).not.toBeNull();
	});

	it('does nothing before the canvas has a size', () => {
		expect(viewportRevealing(tile, { x: -5000, y: 0, zoom: 1 }, { width: 0, height: 0 })).toBeNull();
	});
});

describe('showsBox', () => {
	const area = { width: 800, height: 600 };
	const box = { x: 100, y: 100, width: 400, height: 300 };
	it('is for a box that is all in view, at the view\'s zoom', () => {
		expect(showsBox(box, { x: 0, y: 0, zoom: 1 }, area)).toBe(true);
		expect(showsBox(box, { x: 0, y: 0, zoom: 1 }, { ...area, height: 390 })).toBe(false);
		expect(showsBox(box, { x: 0, y: 0, zoom: 0.9 }, { ...area, height: 390 })).toBe(true);
		expect(showsBox(box, { x: -101, y: 0, zoom: 1 }, area)).toBe(false);
	});
	it('goes with sameView, which forgives what nobody sees', () => {
		expect(sameView({ x: 0.4, y: 0, zoom: 1 }, { x: 0, y: 0.3, zoom: 1.001 })).toBe(true);
		expect(sameView({ x: 0, y: 3, zoom: 1 }, { x: 0, y: 0, zoom: 1 })).toBe(false);
	});
});

describe('boxAround', () => {
	const owner = { x: 300, y: 0, width: 240, height: 56 };
	const added = { x: 300, y: 184, width: 48, height: 48 };
	const area = { width: 700, height: 600 };

	it('holds the new node, its toolbar and its name, and the node it was added to', () => {
		const box = boxAround(added, owner, { zoom: 1, area });
		expect(box.x).toBe(324 - 76);
		expect(box.x + box.width).toBe(540);
		expect(box.y).toBe(0);
		expect(box.y + box.height).toBeGreaterThan(added.y + added.height + 30);
	});

	it('is the new node alone where the two do not fit together', () => {
		expect(boxAround(added, { ...owner, x: 2000 }, { zoom: 1, area })).toEqual(added);
	});
});

describe('boxReaching', () => {
	const node = { x: 900, y: 100, width: 72, height: 72 };
	const area = { width: 1000, height: 600 };

	it('brings the + beside the last step into view, not only the step', () => {
		const at = { x: 0, y: 0, zoom: 1 };
		// The tile alone is in sight, so nothing moved and its + stayed under the panel.
		expect(viewportRevealing(node, at, area)).toBeNull();
		const next = viewportRevealing(boxReaching(node, { right: 56, below: 44 }, { zoom: 1, area }), at, area)!;
		expect(node.x + node.width + 56 + next.x).toBeLessThanOrEqual(area.width - 16);
	});

	it('is the node alone where both do not fit', () => {
		expect(boxReaching(node, { right: 56, below: 44 }, { zoom: 1, area: { width: 120, height: 600 } })).toEqual(node);
	});
});

describe('viewportClearOfMinimap', () => {
	const area = { width: 1200, height: 800 };

	it('moves a step out from under the minimap and leaves any other where it is', () => {
		const under = { x: 1080, y: 700, width: 68, height: 68 };
		const next = viewportClearOfMinimap(under, { x: 0, y: 0, zoom: 1 }, area)!;
		expect(viewportClearOfMinimap(under, next, area)).toBeNull();
		expect(viewportClearOfMinimap({ ...under, x: 500 }, { x: 0, y: 0, zoom: 1 }, area)).toBeNull();
		expect(viewportClearOfMinimap({ ...under, y: 300 }, { x: 0, y: 0, zoom: 1 }, area)).toBeNull();
	});
});

describe('toolbarShift', () => {
	const area = { width: 360, height: 680 };
	const toolbar = { width: 143, height: 26 };
	const placed = (tile: { x: number; y: number; width: number; height: number }, zoom = 0.575) => {
		const { x, y } = toolbarShift(tile, toolbar, zoom, area);
		const left = tile.x + (tile.width - toolbar.width) / 2 + x;
		const top = tile.y - 8 - toolbar.height + y;
		return { left, top, right: left + toolbar.width, bottom: top + toolbar.height };
	};

	it('keeps all of the toolbar of the first and the last step on a phone', () => {
		expect(placed({ x: 23, y: 320, width: 39, height: 39 }).left).toBe(8);
		expect(placed({ x: 298, y: 320, width: 39, height: 39 }).right).toBe(352);
	});

	it('leaves it centred over a step in the middle', () => {
		expect(toolbarShift({ x: 160, y: 320, width: 39, height: 39 }, toolbar, 0.575, area)).toEqual({ x: 0, y: 0 });
	});

	it('goes under the name of a step at the top edge', () => {
		const tile = { x: 160, y: 6, width: 39, height: 39 };
		expect(placed(tile).top).toBeGreaterThan(tile.y + tile.height);
		// In a canvas with no room there either, it stays.
		expect(toolbarShift(tile, toolbar, 0.575, { width: 360, height: 60 }).y).toBe(0);
	});

	it('leaves with a step that is panned off the canvas', () => {
		expect(placed({ x: -30, y: 320, width: 39, height: 39 }).left).toBeLessThan(0);
		expect(toolbarShift({ x: 0, y: 0, width: 39, height: 39 }, { width: 0, height: 0 }, 1, area)).toEqual({ x: 0, y: 0 });
	});
});

describe('fitPadding', () => {
	it('leaves a phone room for the + of the last step', () => {
		expect(fitPadding(1440)).toBe(0.15);
		expect(fitPadding(390)).toMatchObject({ right: '48px' });
	});
});
