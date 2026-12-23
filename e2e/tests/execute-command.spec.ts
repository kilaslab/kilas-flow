import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { packOrdersDocument } from '../helpers/commands';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { pickOption } from '../helpers/styled-select';

// Execute Command on the built binary, in the browser: its fields, a run, and
// what it says where it does not run. Who has it and what a command reaches are in
// internal/api, internal/hostcommand and cmd/kilasflow.

const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);

test('a command runs on the server and its files go on to the next node', async ({ page }) => {
	const server = await startServer({ commands: true });
	try {
		const workflow = await createWorkflow(server.baseURL, packOrdersDocument('Pack orders'));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await node(page, 'pack').click();
		const panel = page.getByRole('region', { name: 'Pack the orders properties' });
		await expect(panel.getByRole('textbox', { name: 'Command', exact: true })).toHaveValue(/sort > orders\.csv/);
		await expect(panel.getByRole('textbox', { name: 'Program', exact: true })).toHaveCount(0);

		const id = await runWorkflow(server.baseURL, workflow.id);
		const record = await waitForExecution(server.baseURL, id);
		expect(record.status, JSON.stringify(record)).toBe('succeeded');
		await page.goto(`${server.baseURL}/executions/${id}`);
		await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Pack the orders' }).first().click();
		const inspector = page.getByRole('complementary', { name: 'Node data' });
		// The shell printed the text it was given; it did not run it.
		await expect(inspector).toContainText('$(touch pwned)');

		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await node(page, 'pack').click();
		await pickOption(page, panel.getByRole('combobox', { name: 'Run', exact: true }), 'Program and arguments');
		await expect(panel.getByRole('textbox', { name: 'Program', exact: true })).toBeVisible();
		await expect(panel.getByRole('textbox', { name: 'Command', exact: true })).toHaveCount(0);
	} finally {
		await server.close();
	}
});

test('a server that asks nobody to sign in says why no command runs', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, packOrdersDocument('Pack orders'));
	const record = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(record.status).toBe('failed');
	expect(JSON.stringify(record)).toContain('KILASFLOW_AUTH_ENABLED');
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'pack').click();
	await expect(page.getByRole('region', { name: 'Pack the orders properties' })).toContainText('This node does not run on this server');
});
