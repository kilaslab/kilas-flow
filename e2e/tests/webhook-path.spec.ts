import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A Webhook placed from the picker starts with a random path of its own, so it
// lands without the empty-path warning and gets its public URL on the first
// save, with nothing typed.

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const CANVAS = '[data-testid="workflow-canvas"]';

// Starts-with: an invalid node's label carries its message after the name.
const tile = (page: Page, name: string) => page.locator(`${CANVAS} .svelte-flow__node[aria-label^="${name}"]`);

test('a Webhook from the picker has a path of its own and an address on the first save', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Minted Path', nodes: [], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	await page.getByRole('button', { name: 'Add first workflow step' }).click();
	await expect(page.locator('#node-picker-search')).toBeFocused();
	await page.keyboard.type('Webhook');
	await expect(page.getByRole('dialog').getByRole('option').first()).toContainText('Webhook');
	await page.keyboard.press('Enter');
	await expect(page.getByRole('dialog')).toBeHidden();

	const hook = tile(page, 'Webhook');
	await hook.click();
	const panel = page.getByRole('region', { name: 'Webhook properties' });
	await expect(panel).toBeVisible();
	// The label also shows a required star, hidden from the accessible name.
	await expect(panel.getByRole('textbox', { name: 'Path', exact: true })).toHaveValue(UUID);
	const address = panel.getByTestId('webhook-address');
	await expect(address).toContainText('Save the workflow to get this node');

	// Nothing typed: the first save binds the node and shows its URL. With no
	// path the panel would still be asking for one here.
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect(address.getByTestId('webhook-url')).toContainText('http');
	// The save left no warning on the node: its label is the bare name.
	await expect(hook).toHaveAttribute('aria-label', 'Webhook');
	await expect(hook.locator('[data-invalid]')).toHaveCount(0);
});
