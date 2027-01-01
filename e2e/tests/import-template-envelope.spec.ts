import { test, expect } from '../fixtures';

// An n8n template download imports as it is saved (FEAT-s99vdp AC7).
//
// n8n's template site wraps the workflow in the template's own record,
// `{ id, name, workflow: { nodes, connections } }`, and the API response puts
// one more `{ workflow: … }` around that. Pasted into "Import n8n", the
// importer read nodes at the top and refused it as a workflow with no nodes.
// The dialog now takes the workflow out of the envelope, and the template's
// title becomes the workflow's name.

const template = {
	workflow: {
		id: 2462,
		name: 'Greet every caller',
		workflow: {
			nodes: [
				{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
				{ id: 'greet', name: 'Greet', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [260, 0], parameters: {} }
			],
			connections: { Start: { main: [[{ node: 'Greet', type: 'main', index: 0 }]] } }
		}
	}
};

test('a template download pasted into Import n8n imports its workflow under the template title', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toContainText('Import from n8n');
	await page.locator('#import-paste').fill(JSON.stringify(template));
	await page.getByRole('button', { name: 'Import workflow' }).evaluate((button) => button.click());

	await expect(dialog).not.toContainText('contains no nodes');
	await page.getByRole('button', { name: 'Open in the editor' }).click();
	const canvas = page.locator('[data-testid="workflow-canvas"]');
	await expect(canvas).toBeVisible();
	await expect(canvas.locator('.svelte-flow__node')).toHaveCount(2);
	await expect(canvas.getByText('Greet', { exact: true }).first()).toBeVisible();
	await expect(page.getByTestId('workflow-title').first()).toHaveText('Greet every caller');
});

test('a name typed in the dialog wins over the template title', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	await page.locator('#import-paste').fill(JSON.stringify(template.workflow));
	await page.locator('#import-name').fill('My greeter');
	await page.getByRole('button', { name: 'Import workflow' }).evaluate((button) => button.click());
	await page.getByRole('button', { name: 'Open in the editor' }).click();
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(2);
	await expect(page.getByTestId('workflow-title').first()).toHaveText('My greeter');
});

test('an export whose pinned data is too large for a request imports without it', async ({ page, server }) => {
	const pinned = { ...template.workflow.workflow, name: 'Much pinned', pinData: { Greet: [{ json: { text: 'x'.repeat(1_200_000) } }] } };
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	await page.locator('#import-file').setInputFiles({ name: 'much.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(pinned)) });
	await page.getByRole('button', { name: 'Import workflow' }).evaluate((button) => button.click());

	const dialog = page.getByRole('dialog');
	await expect(dialog.getByText(/larger than an import takes/)).toHaveCount(1);
	await page.getByRole('button', { name: 'Open in the editor' }).click();
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(2);
});
