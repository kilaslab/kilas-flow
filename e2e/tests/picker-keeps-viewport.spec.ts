import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-ys734v AC4: opening the node picker, by Tab, by N or by the "+" after a
// node, leaves the canvas where it is. The node the step is being added to
// stays at the same place on screen, so the author keeps their bearings.

const CANVAS = '[data-testid="workflow-canvas"]';

function tile(page: Page, name: string): Locator {
	return page.locator(`${CANVAS} .svelte-flow__node:is([aria-label="${name}"], [aria-label^="${name}: "])`);
}

type Box = { x: number; y: number };

/** The tile's place once it has stopped moving: two reads a frame apart agree. */
async function settled(page: Page, node: Locator): Promise<Box> {
	let last: Box | null = null;
	await expect
		.poll(async () => {
			const box = (await node.boundingBox())!;
			const same = last !== null && Math.abs(box.x - last.x) < 0.5 && Math.abs(box.y - last.y) < 0.5;
			last = { x: box.x, y: box.y };
			return same;
		}, { intervals: [100] })
		.toBe(true);
	return last!;
}

async function expectStill(page: Page, node: Locator, before: Box, how: string): Promise<void> {
	await expect(page.getByRole('dialog')).toBeVisible();
	// Read through the picker's whole entrance, not only its first frame.
	await page.waitForTimeout(400);
	const after = (await node.boundingBox())!;
	expect(Math.abs(after.x - before.x), `${how}: x`).toBeLessThan(1);
	expect(Math.abs(after.y - before.y), `${how}: y`).toBeLessThan(1);
	await page.keyboard.press('Escape');
	await expect(page.getByRole('dialog')).toBeHidden();
}

test('opening the node picker by Tab, N or the + after a node leaves the canvas where it is', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Picker Keeps Viewport',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: 200, y: 0 } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const wait = tile(page, 'Wait');
	await expect(wait).toBeVisible();

	// Selecting the node may open its inspector and move the canvas; the
	// picker is measured from where that leaves it.
	await wait.click();
	await expect(wait).toHaveClass(/selected/);
	const start = await settled(page, wait);

	await page.keyboard.press('Tab');
	await expectStill(page, wait, start, 'Tab');

	// Escape hands focus back; click the node again so the keys are the
	// canvas's, as they are for an author who just closed the picker.
	await wait.click();
	await expect(wait).toHaveClass(/selected/);
	await page.keyboard.press('n');
	await expectStill(page, wait, await settled(page, wait), 'N');

	const before = await settled(page, wait);
	await page.locator(`${CANVAS} [data-add-step="wait"]`).click();
	await expectStill(page, wait, before, 'the + after the node');
});
