import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A wire between two steps is a smooth curve when its target is ahead, even
// when the two handles sit a few pixels apart vertically (it used to bend
// twice into a small step there). A wire that runs backwards is routed under
// the nodes with rounded corners instead of straight back through them.

async function pathOf(page: Page, edgeId: string): Promise<string> {
	const path = page.locator(`.svelte-flow__edge[data-id="${edgeId}"] path.svelte-flow__edge-path`).first();
	await expect(path).toBeAttached();
	return (await path.getAttribute('d')) ?? '';
}

test('forward wires are curves and a backward wire goes under the nodes', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Edge Curves',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			// Slightly lower than the trigger: the offset that drew a kink.
			{ id: 'shape', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: { x: 320, y: 12 }, parameters: {} },
			// Behind its source, so its wire has to run backwards.
			{ id: 'behind', name: 'Behind', type: 'kilasflow.set', typeVersion: 1, position: { x: 40, y: 220 }, parameters: {} }
		],
		connections: [
			{ id: 'forward', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'shape', port: 'main' } },
			{ id: 'backward', kind: 'main', source: { nodeId: 'shape', port: 'main' }, target: { nodeId: 'behind', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('.svelte-flow__node').filter({ hasText: 'Shape' }).first()).toBeVisible();

	const forward = await pathOf(page, 'forward');
	expect(forward, forward).toMatch(/C/);
	expect(forward, forward).not.toMatch(/L/);

	const backward = await pathOf(page, 'backward');
	expect(backward, backward).toMatch(/Q/);

	// The backward wire's lowest point is below the bottom of both nodes it
	// joins, so it never crosses a node body.
	const wireBox = await page.locator('.svelte-flow__edge[data-id="backward"] path.svelte-flow__edge-path').first().boundingBox();
	const shapeBox = await page.locator('.svelte-flow__node[data-id="shape"]').boundingBox();
	const behindBox = await page.locator('.svelte-flow__node[data-id="behind"]').boundingBox();
	expect(wireBox && shapeBox && behindBox).toBeTruthy();
	const wireBottom = wireBox!.y + wireBox!.height;
	expect(wireBottom).toBeGreaterThan(shapeBox!.y + shapeBox!.height);
	expect(wireBottom).toBeGreaterThan(behindBox!.y + behindBox!.height);

	// Dragging a node does not change the kind of path: the forward wire stays a curve.
	const shape = page.locator('.svelte-flow__node[data-id="shape"]');
	const box = (await shape.boundingBox())!;
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
	await page.mouse.down();
	await page.mouse.move(box.x + box.width / 2 + 40, box.y + box.height / 2 + 30, { steps: 5 });
	await page.mouse.up();
	await expect.poll(() => pathOf(page, 'forward')).not.toBe(forward);
	expect(await pathOf(page, 'forward')).not.toMatch(/L/);
});
