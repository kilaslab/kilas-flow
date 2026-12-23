import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A workflow is turned on and off with one switch, in its list row and in the
// editor's header, and each place says which state it is in.

function webhookWorkflow(name: string, path: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'hook', name: 'Webhook', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { path, httpMethod: 'POST' } },
			{ id: 'set', name: 'Reply', type: 'kilasflow.set', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { assignments: { ok: 'yes' } } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'hook', port: 'main' }, target: { nodeId: 'set', port: 'main' } }],
		settings: {}
	};
}

test('the active switch turns a workflow on in the list and off in the editor', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, webhookWorkflow('E2E Active Switch', `active-switch-${Date.now()}`));

	await page.goto(`${server.baseURL}/app/workflows`);
	const rowSwitch = page.getByRole('switch', { name: 'Active: E2E Active Switch' });
	await expect(rowSwitch).toHaveAttribute('aria-checked', 'false');
	await rowSwitch.click();
	await expect(rowSwitch).toHaveAttribute('aria-checked', 'true');
	await expect(rowSwitch).toBeEnabled();

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const editorSwitch = page.getByRole('switch', { name: 'Workflow active' });
	await expect(editorSwitch).toHaveAttribute('aria-checked', 'true');
	await expect(page.locator('[data-workflow-editor] header')).toContainText('Active');
	await editorSwitch.click();
	await expect(editorSwitch).toHaveAttribute('aria-checked', 'false');
	await expect(page.locator('[data-workflow-editor] header')).toContainText('Inactive');
});

test('two switches pressed one after the other both take', async ({ page, server }) => {
	const stamp = Date.now();
	for (const name of ['E2E First of two', 'E2E Second of two']) await createWorkflow(server.baseURL, webhookWorkflow(name, `${name.replace(/\W+/g, '-').toLowerCase()}-${stamp}`));
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.route('**/activate', async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 800));
		await route.continue();
	});
	const first = page.getByRole('switch', { name: 'Active: E2E First of two' });
	const second = page.getByRole('switch', { name: 'Active: E2E Second of two' });
	await first.click();
	await second.click();
	await expect(first).toHaveAttribute('aria-checked', 'true');
	await expect(second).toHaveAttribute('aria-checked', 'true');
});
