import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// Every node says what each of its parameters is for. The editor had stopped
// showing any of it.

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Parameter help',
	nodes: [
		{ id: 'request', name: 'Request', type: 'kilasflow.apiEndpoint', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { method: 'GET', version: 'v1', path: '/things', authentication: 'none', responseMode: 'lastNode' } }
	],
	connections: [],
	settings: {}
};

test('a parameter says what it is for, and Fast says what it gives up', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').first().dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();

	// Quiet until the pointer is over the field.
	const help = view.locator('[data-field-help="execution"]');
	await expect(help).toHaveCSS('opacity', '0');
	await view.getByText('Execution', { exact: true }).hover();
	await expect(help).toHaveCSS('opacity', '1');
	const text = view.getByText('Fast runs the workflow in memory');
	await expect(text).toHaveCount(0);
	await help.click();
	await expect(text).toBeVisible();
	await expect(help).toHaveAttribute('aria-expanded', 'true');
	await help.press('Enter');
	await expect(text).toHaveCount(0);

	// The keyboard finds it too.
	await page.mouse.move(0, 0);
	await help.focus();
	await page.keyboard.press('Shift+Tab');
	await page.keyboard.press('Tab');
	await expect(help).toBeFocused();
	await expect(help).toHaveCSS('opacity', '1');

	// What Fast costs is said without asking, once it is chosen.
	const cost = view.locator('[data-notice="executionNotice"]');
	await expect(cost).toHaveCount(0);
	await view.getByLabel('Execution', { exact: true }).click();
	await page.getByRole('option', { name: /^Fast/ }).click();
	await expect(cost).toContainText('If this server crashes');
});
