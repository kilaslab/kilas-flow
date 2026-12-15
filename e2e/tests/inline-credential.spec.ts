import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A node that needs a credential nobody has made yet gets one made in place:
// the form opens over the canvas with the type already chosen, and the saved
// credential is attached to the node without a trip to the Credentials page.
test('a missing credential is made from the node and attached on save', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Inline Credential',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: 'https://example.com' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	const editorURL = `${server.baseURL}/app/workflows/${workflow.id}`;
	await page.goto(editorURL);
	await page.locator('.svelte-flow__node').filter({ hasText: 'Call API' }).first().click();

	const panel = page.getByRole('region', { name: 'Call API properties' });
	await panel.getByTestId('credential-auth-type').selectOption({ label: 'HTTP Header Auth' });
	const picker = panel.getByLabel('HTTP Header Auth', { exact: true });

	// Choosing the "new" entry opens the form and leaves the node as it was
	// until something is saved.
	await picker.selectOption({ label: 'New HTTP Header Auth credential…' });
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByLabel('Type')).toBeDisabled();
	await expect(dialog.getByLabel('Type')).toHaveValue('httpHeaderAuth');
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	await expect(picker).toHaveValue('');

	await panel.getByTestId('credential-create-here').click();
	await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('HTTP Header Auth credential');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E inline header');
	await dialog.getByRole('textbox', { name: 'Header name', exact: true }).fill('X-Api-Key');
	await dialog.locator('#credential-field-value').fill('s3cret');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	await expect(page).toHaveURL(editorURL);
	await expect(picker.locator('option:checked')).toHaveText('E2E inline header');
});
