import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow } from '../helpers/seed';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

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
	await pickOption(page, panel.getByTestId('credential-auth-type'), 'HTTP Header Auth');
	const picker = panel.getByRole('combobox', { name: 'HTTP Header Auth', exact: true });

	// Choosing the "new" entry opens the form and leaves the node as it was
	// until something is saved: the picker goes on showing "None".
	await pickOption(page, picker, 'New HTTP Header Auth credential…');
	const dialog = page.getByRole('dialog');
	// The form's Type is a styled select (FEAT-f3hx3a): a combobox button,
	// held on the type the node asked for, its value on data-value.
	const type = dialog.getByRole('combobox', { name: 'Type', exact: true });
	await expect(type).toBeDisabled();
	await expect(type).toHaveAttribute('data-value', 'httpHeaderAuth');
	await expect(type).toHaveText('HTTP Header Auth');
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	await expectSelectValue(picker, '');
	await expect(picker).toHaveText('None');

	await panel.getByTestId('credential-create-here').click();
	await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('HTTP Header Auth credential');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E inline header');
	await dialog.getByRole('textbox', { name: 'Header name', exact: true }).fill('X-Api-Key');
	await dialog.locator('#credential-field-value').fill('s3cret');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	await expect(page).toHaveURL(editorURL);
	await expect(picker).toHaveText('E2E inline header');
	// The link that opened the form is gone now there is one to pick, so
	// focus lands on the picker rather than on the page.
	await expect(picker).toBeFocused();

	// A second one made from the picker's own entry takes the first one's
	// place on the step, and both stay on offer.
	await pickOption(page, picker, 'New HTTP Header Auth credential…');
	await expect(picker).toHaveText('E2E inline header');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E second header');
	await dialog.getByRole('textbox', { name: 'Header name', exact: true }).fill('X-Other-Key');
	await dialog.locator('#credential-field-value').fill('an0ther');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();
	await expect(picker).toHaveText('E2E second header');
	expect(await listedOptions(page, picker)).toEqual(['None', 'E2E inline header', 'E2E second header', 'New HTTP Header Auth credential…']);
});


// An embedded editor keeps to the credentials its host lists: its picker
// offers no new one, and the hint still points at the Credentials page.
test('the embedded editor offers no new credential', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Inline Credential Embed',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: 'https://example.com' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	await page.goto(
		`${stub.url('/host')}?server=${encodeURIComponent(server.baseURL)}` +
			`&workflow=${encodeURIComponent(workflow.id)}` +
			`&token=${encodeURIComponent(session.token)}` +
			`&scopes=${encodeURIComponent(session.scopes.join(','))}`
	);
	const frame = page.frameLocator('#e2e-frame');
	await frame.locator('.svelte-flow__node').filter({ hasText: 'Call API' }).first().click({ timeout: 30_000 });

	const panel = frame.getByRole('region', { name: 'Call API properties' });
	await pickOption(frame, panel.getByTestId('credential-auth-type'), 'HTTP Header Auth');
	const picker = panel.getByRole('combobox', { name: 'HTTP Header Auth', exact: true });
	await expect(picker).toBeVisible();
	// The list is portalled to the frame's body, so the "new" entry is looked
	// for there with the list open.
	await picker.click();
	await expect(frame.locator('[data-slot="select-content"]').getByRole('option', { name: 'None', exact: true })).toBeVisible();
	await expect(frame.getByTestId('credential-new-option')).toHaveCount(0);
	await page.keyboard.press('Escape');
	await expect(frame.locator('[data-slot="select-content"]')).toBeHidden();
	await expect(panel.getByTestId('credential-create-here')).toHaveCount(0);
	await expect(panel).toContainText('Add a credential for HTTP Header Auth under Credentials');
});
