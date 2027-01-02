import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A new step opens its panel beside the canvas. In Safari the canvas lost its
// height to that, and every step on it was gone. Run in WebKit too, see
// playwright.config.ts.
test('the steps stay on the canvas while one after the other is added', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Beside the panel',
		nodes: [{ id: 'start', name: 'Start', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} }],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const steps = page.getByTestId('workflow-canvas').locator('.svelte-flow__node');
	await expect(steps).toHaveCount(1);
	for (const [index, query] of ['Code', 'No Operation', 'Merge'].entries()) {
		await page.getByTestId('toolbar-add-step').click();
		await expect(page.getByRole('combobox', { name: 'Search nodes' })).toBeFocused();
		await page.keyboard.type(query);
		await page.getByTestId('node-picker').getByRole('option', { name: new RegExp(`^${query}`) }).first().click();
		await expect(page.getByTestId('node-picker')).toHaveCount(0);
		await expect(steps).toHaveCount(index + 2);
	}
	await expect(steps.filter({ hasText: 'Start' })).toBeInViewport();
});
