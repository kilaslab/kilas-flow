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

	// Execution is not among the fields everybody meets: it is an option.
	await expect(view.getByText('Execution', { exact: true })).toHaveCount(0);
	await view.getByLabel('Add Options', { exact: true }).click();
	await page.getByRole('option', { name: 'Execution', exact: true }).click();
	await expect(view.getByLabel('Execution', { exact: true })).toContainText('Automatic');

	// Quiet until the pointer is over the field. The click left it where the
	// option was, and the new field may have opened right under it.
	await page.mouse.move(0, 0);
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

	// What Fast costs is said before it is chosen, and after.
	await view.getByLabel('Execution', { exact: true }).click();
	await page.getByRole('option', { name: 'Fast: a crash loses the requests in flight' }).click();
	await expect(view.getByLabel('Execution', { exact: true })).toContainText('a crash loses the requests in flight');
});
