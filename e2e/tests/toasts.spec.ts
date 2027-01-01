import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-3ykb4v AC2: save, import, delete and create confirmations all speak
// through the one root toast system. A failure is not a confirmation, so it
// stays beside the control that caused it (covered by each page's own spec).

const toast = (page: Page, text: string) => page.locator('[data-sonner-toast]').filter({ hasText: text });

const TWO_NODES = {
	schemaVersion: 1,
	name: 'Toast check',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'noop', name: 'Shape', type: 'kilasflow.noOp', typeVersion: 1, position: { x: 240, y: 0 } }
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'noop', port: 'main' } }],
	settings: {}
};

test('saving a workflow confirms in a toast, and only once per save', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, TWO_NODES);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const shape = page.locator('.svelte-flow__node').filter({ hasText: 'Shape' }).first();
	await shape.click();
	await page.keyboard.press('Delete');
	await expect(shape).toHaveCount(0);

	const save = page.getByRole('button', { name: 'Save', exact: true });
	await save.click();
	await expect(save).toBeDisabled();
	await expect(toast(page, 'Workflow saved')).toHaveCount(1);
	await expect(toast(page, 'Workflow saved')).toBeVisible();
});

test('deleting a workflow names it in a toast', async ({ page, server }) => {
	const name = `Toast delete ${Date.now()}`;
	await createWorkflow(server.baseURL, { ...TWO_NODES, name });
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: `Actions for ${name}` }).click();
	await page.getByRole('menuitem', { name: 'Delete' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(toast(page, `Deleted “${name}”`)).toBeVisible();
	await expect(page.getByText(name, { exact: true })).toHaveCount(0);
});

test('creating and deleting a data table each confirm in a toast', async ({ page, server }) => {
	const name = `Toast table ${Date.now()}`;
	await page.goto(`${server.baseURL}/datastores`);
	await page.getByRole('button', { name: 'New data table' }).first().click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Name').fill(name);
	await dialog.getByRole('button', { name: 'Create data table' }).click();
	await expect(dialog).toBeHidden();
	await expect(toast(page, `Saved “${name}”`)).toBeVisible();

	// The new table opened; the list is where it is deleted.
	await page.goto(`${server.baseURL}/datastores`);
	await page.getByRole('button', { name: `Actions for ${name}` }).click();
	await page.getByRole('menuitem', { name: 'Delete data table' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Delete data table' }).click();
	await expect(toast(page, `Deleted “${name}”`)).toBeVisible();
});

test('a name that fails validation does not toast', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/datastores`);
	await page.getByRole('button', { name: 'New data table' }).first().click();
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('button', { name: 'Create data table' }).click();
	await expect(dialog).toBeVisible();
	await expect(page.locator('[data-sonner-toast]')).toHaveCount(0);
});
