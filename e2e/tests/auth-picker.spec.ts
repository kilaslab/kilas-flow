import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
import { expectSelectValue, pickOption } from '../helpers/styled-select';

// A step that can sign in several ways asks which way first, then offers the
// saved credentials of that one way.
test('HTTP Request asks for the way to sign in, then shows that one credential picker', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Auth Picker',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: 'https://example.com' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('.svelte-flow__node').filter({ hasText: 'Call API' }).first().click();

	const panel = page.getByRole('region', { name: 'Call API properties' });
	const way = panel.getByTestId('credential-auth-type');
	await expectSelectValue(way, '');
	await expect(panel.getByLabel('HTTP Header Auth', { exact: true })).toHaveCount(0);

	await pickOption(page, way, 'HTTP Header Auth');
	await expectSelectValue(way, 'httpHeaderAuth');
	await expect(panel.getByLabel('HTTP Header Auth', { exact: true })).toBeVisible();
	await expect(panel.getByLabel('HTTP Basic Auth', { exact: true })).toHaveCount(0);
});
