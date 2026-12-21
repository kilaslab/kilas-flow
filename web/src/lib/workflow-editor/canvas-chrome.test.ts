import { describe, expect, it } from 'vitest';

import { MINIMAP_BOTTOM, MINIMAP_HEIGHT, MINIMAP_WIDTH, PANEL_MARGIN, RUN_BUTTONS_BOTTOM, runButtonsBottom, showsMinimap, viewportRevealing } from './canvas-chrome';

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
	// Execute and Open chat, centred at the bottom; 28 px tall (h-7).
	function buttons(width: number, height: number, buttonsWidth: number, minimap: boolean): Rect {
		const bottom = height - runButtonsBottom(width, buttonsWidth, minimap);
		return { left: (width - buttonsWidth) / 2, top: bottom - 28, right: (width + buttonsWidth) / 2, bottom };
	}

	it('never overlap the minimap, lifting above it on a canvas too narrow for both side by side', () => {
		for (const width of [520, 648, 720, 900, 1100, 1384]) {
			for (const buttonsWidth of [170, 300, 340]) {
				const { minimap } = chrome(width, 640, 63);
				expect(overlaps(buttons(width, 640, buttonsWidth, true), minimap!), `${buttonsWidth}px buttons in ${width}px`).toBe(false);
			}
		}
	});

	it('stay down where they clear the minimap, or where there is none, or before they are measured', () => {
		expect(runButtonsBottom(1384, 300, true)).toBe(RUN_BUTTONS_BOTTOM);
		expect(runButtonsBottom(648, 300, true)).toBeGreaterThan(MINIMAP_BOTTOM + MINIMAP_HEIGHT);
		expect(runButtonsBottom(648, 300, false)).toBe(RUN_BUTTONS_BOTTOM);
		expect(runButtonsBottom(0, 300, true)).toBe(RUN_BUTTONS_BOTTOM);
		expect(runButtonsBottom(648, 0, true)).toBe(RUN_BUTTONS_BOTTOM);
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
