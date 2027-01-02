import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { orderTotalsDocument, pythonIsOff } from '../helpers/python';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';

// The Code (Python) node on the built binary, in the browser, switched on and off. Who
// has it and what its code reaches are in internal/api, internal/jsworker and
// cmd/kilasflow.

const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);

async function searchPicker(page: Page, query: string) {
	await page.getByRole('button', { name: 'Add step' }).click();
	const picker = page.getByTestId('node-picker');
	await picker.locator('#node-picker-search').fill(query);
	return picker;
}

test('Python written in the editor runs, and says it is an experiment', async ({ page }) => {
	const server = await startServer({ python: true });
	try {
		const off = await pythonIsOff(server.baseURL);
		if (process.env.CI) expect(off).toBeUndefined();
		test.skip(off !== undefined, `this machine does not confine Python: ${off}`);

		const workflow = await createWorkflow(server.baseURL, orderTotalsDocument('Order totals'));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await node(page, 'python').click();
		const panel = page.getByRole('region', { name: 'Total by customer properties' });
		await expect(panel.getByTestId('trial-badge')).toBeVisible();
		await expect(panel.locator('.cm-content')).toContainText('defaultdict');

		const id = await runWorkflow(server.baseURL, workflow.id);
		const record = await waitForExecution(server.baseURL, id);
		expect(record.status, JSON.stringify(record)).toBe('succeeded');
		await page.goto(`${server.baseURL}/executions/${id}`);
		await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Total by customer' }).first().click();
		const inspector = page.getByRole('complementary', { name: 'Node data' });
		await expect(inspector).toContainText('34500');
		await inspector.getByRole('tab', { name: 'Console' }).click();
		await expect(inspector).toContainText('2 customers');

		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		const picker = await searchPicker(page, 'python');
		const row = picker.getByRole('option').filter({ hasText: 'Code (Python)' });
		await expect(row.getByTestId('trial-badge')).toBeVisible();
		await expect(picker.getByTestId('node-picker-trial-off')).toHaveCount(0);
	} finally {
		await server.close();
	}
});

test('a server with Python off says how to switch it on', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, orderTotalsDocument('Order totals'));
	const record = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(record.status).toBe('failed');
	expect(JSON.stringify(record)).toContain('code.python_enabled');

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'python').click();
	await expect(page.getByRole('region', { name: 'Total by customer properties' })).toContainText('code.python_enabled');
	const picker = await searchPicker(page, 'python');
	await expect(picker.getByTestId('node-picker-trial-off')).toContainText('code.python_enabled');
	await expect(picker.getByRole('option').filter({ hasText: 'Code (Python)' })).toHaveCount(0);
});
