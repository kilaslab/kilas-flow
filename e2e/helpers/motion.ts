import type { Page } from '@playwright/test';

import { expect } from '../fixtures';

// Reading the editor's motion: tokens, the flow's viewport and its trail.
// Shared by motion.spec.ts and motion-frames.spec.ts.

export const CANVAS = '[data-testid="workflow-canvas"]';

/** A token's value on the document root, as written in app.css. */
export function token(page: Page, name: string): Promise<string> {
	return page.evaluate((property) => getComputedStyle(document.documentElement).getPropertyValue(property).trim(), name);
}

export function ms(value: string): number {
	const match = /^(\d*\.?\d+)(ms|s)$/.exec(value.trim());
	if (!match) throw new Error(`not a CSS time: ${JSON.stringify(value)}`);
	return Number(match[1]) * (match[2] === 's' ? 1000 : 1);
}

/** The flow viewport's transform. */
export function viewport(page: Page): Promise<{ x: number; y: number; zoom: number }> {
	return page.locator(`${CANVAS} .svelte-flow__viewport`).evaluate((element) => {
		const matrix = new DOMMatrixReadOnly(getComputedStyle(element).transform);
		return { x: matrix.e, y: matrix.f, zoom: matrix.a };
	});
}

/** Waits until two reads of the viewport a frame or more apart agree: the initial fit has settled. */
export async function settleViewport(page: Page): Promise<void> {
	let last = '';
	await expect
		.poll(
			async () => {
				const now = JSON.stringify(await viewport(page));
				const same = now === last;
				last = now;
				return same;
			},
			{ intervals: [150] }
		)
		.toBe(true);
}

/**
 * Starts recording the viewport's x after every change of its style, with
 * the time since the recording began. Read it with `viewportTrail`.
 */
export async function watchViewport(page: Page): Promise<void> {
	await page.evaluate(() => {
		const element = document.querySelector('.svelte-flow__viewport') as HTMLElement;
		const xOf = () => new DOMMatrixReadOnly(getComputedStyle(element).transform).e;
		const start = performance.now();
		const trail = [{ x: xOf(), at: 0 }];
		(window as unknown as { __kfTrail: typeof trail }).__kfTrail = trail;
		new MutationObserver(() => trail.push({ x: xOf(), at: performance.now() - start })).observe(element, { attributes: true, attributeFilter: ['style'] });
	});
}

export function viewportTrail(page: Page): Promise<{ x: number; at: number }[]> {
	return page.evaluate(() => (window as unknown as { __kfTrail: { x: number; at: number }[] }).__kfTrail.slice());
}

/** Whether the node's tile lies wholly inside the canvas's visible box. */
export async function nodeInsideCanvas(page: Page, id: string): Promise<boolean> {
	const canvas = (await page.locator(CANVAS).boundingBox())!;
	const node = (await page.locator(`${CANVAS} .svelte-flow__node[data-id="${id}"]`).boundingBox())!;
	return node.x >= canvas.x - 0.5 && node.x + node.width <= canvas.x + canvas.width + 0.5 && node.y >= canvas.y - 0.5 && node.y + node.height <= canvas.y + canvas.height + 0.5;
}
