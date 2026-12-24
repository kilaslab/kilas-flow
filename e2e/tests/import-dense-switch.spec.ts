import { expect, test } from '../fixtures';

// n8n draws a Switch with many outputs taller from its corner down, so its
// author leaves room below it and none above. Ours grows both ways, and reached
// into the name of the step above.
test('a Switch with eight outputs from a dense n8n workflow touches nothing around it', async ({ page, server }) => {
	const OUTPUTS = 8;
	const noOp = (id: string, name: string, x: number, y: number) => ({ id, name, type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [x, y], parameters: {} });
	const to = (node: string) => [{ node, type: 'main', index: 0 }];
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({
			format: 'n8n',
			workflow: {
				name: 'Orders by status',
				nodes: [
					{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [-440, 0], parameters: {} },
					noOp('above', 'Write the order down', 0, -160),
					noOp('before', 'Read the status', -220, 96),
					{
						id: 'switch',
						name: 'By status',
						type: 'n8n-nodes-base.switch',
						typeVersion: 3.2,
						position: [0, 0],
						parameters: {
							rules: {
								values: Array.from({ length: OUTPUTS }, (_, index) => ({
									outputKey: `status ${index + 1}`,
									renameOutput: true,
									conditions: { options: { version: 2 }, combinator: 'and', conditions: [{ id: `c${index}`, leftValue: '={{ $json.status }}', rightValue: String(index), operator: { type: 'string', operation: 'equals' } }] }
								}))
							},
							options: {}
						}
					},
					noOp('below', 'Tell the shop', 0, 304),
					noOp('after', 'Done', 300, 96)
				],
				connections: {
					Start: { main: [[...to('Write the order down'), ...to('Read the status'), ...to('Tell the shop')]] },
					'Read the status': { main: [to('By status')] },
					'By status': { main: Array.from({ length: OUTPUTS }, () => to('Done')) }
				}
			}
		})
	});
	expect(response.status).toBe(201);
	const imported = await response.json();
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	const node = (id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
	await expect(node('switch')).toBeVisible();
	if (process.env.KILASFLOW_SHOTS) {
		await page.waitForTimeout(500);
		await page.screenshot({ path: `${process.env.KILASFLOW_SHOTS}/dense-switch.png` });
	}
	const box = async (id: string, part: string) => (await node(id).locator(part).boundingBox())!;
	const tile = await box('switch', '.kf-node-tile');
	const above = await box('above', '[data-node-name]');
	expect(above.y + above.height, 'the name of the step above ends before the Switch').toBeLessThanOrEqual(tile.y);
	const name = await box('switch', '[data-node-name]');
	expect(name.y + name.height, 'the name of the Switch ends before the step below').toBeLessThanOrEqual((await box('below', '.kf-node-tile')).y);
	// The wire into its middle is straight, as its author drew it.
	const before = await box('before', '.kf-node-tile');
	expect(Math.abs(before.y + before.height / 2 - tile.y - tile.height / 2)).toBeLessThan(2);
});
