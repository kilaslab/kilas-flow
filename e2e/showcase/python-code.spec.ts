import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { orderTotalsDocument } from '../helpers/python';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// The Code (Python) node, in both themes: its code, a finished run with what it
// printed, and what the editor says where Python is off.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

for (const [first, theme] of [
	[100, 'light'],
	[105, 'dark']
] as [number, KfTheme][]) {
	test(`${first} the Code (Python) node, ${theme}`, async ({ page, server: withoutPython }) => {
		const open = async (baseURL: string, id: string) => {
			await page.goto(`${baseURL}/app/workflows/${id}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="python"]').click();
			await expect(page.getByRole('region', { name: 'Total by customer properties' })).toBeVisible();
		};
		const search = async () => {
			await page.getByRole('button', { name: 'Add step' }).click();
			await page.locator('#node-picker-search').fill('python');
		};
		await forceTheme(page, theme);
		const off = await createWorkflow(withoutPython.baseURL, orderTotalsDocument('Order totals'));
		await open(withoutPython.baseURL, off.id);
		await shoot(page, `${first}-python-off-${theme}`);
		await search();
		await shoot(page, `${first + 1}-python-off-picker-${theme}`);

		const server = await startServer({ python: true });
		try {
			const workflow = await createWorkflow(server.baseURL, orderTotalsDocument('Order totals'));
			await open(server.baseURL, workflow.id);
			await shoot(page, `${first + 2}-python-${theme}`);
			await search();
			await shoot(page, `${first + 3}-python-picker-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Total by customer' }).first().click();
			await expect(page.getByRole('complementary', { name: 'Node data' })).toContainText('34500');
			await shoot(page, `${first + 4}-python-run-${theme}`);
		} finally {
			await server.close();
		}
	});
}
