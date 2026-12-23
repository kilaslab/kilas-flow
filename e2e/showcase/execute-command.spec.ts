import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { packOrdersDocument } from '../helpers/commands';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// Execute Command, in both themes: its fields, a finished run, and what the node
// says on a server where it does not run.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

for (const [first, theme] of [
	[80, 'light'],
	[83, 'dark']
] as [number, KfTheme][]) {
	test(`${first} the Execute Command node, ${theme}`, async ({ page, server: withoutSignIn }) => {
		const open = async (baseURL: string, id: string) => {
			await page.goto(`${baseURL}/app/workflows/${id}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="pack"]').click();
			await expect(page.getByRole('region', { name: 'Pack the orders properties' })).toBeVisible();
		};
		const server = await startServer({ commands: true });
		try {
			await forceTheme(page, theme);
			const workflow = await createWorkflow(server.baseURL, packOrdersDocument('Pack the orders'));
			await open(server.baseURL, workflow.id);
			await shoot(page, `${first}-execute-command-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Pack the orders' }).first().click();
			await expect(page.getByRole('complementary', { name: 'Node data' })).toContainText('3 orders.csv');
			await shoot(page, `${first + 1}-execute-command-run-${theme}`);

			await open(withoutSignIn.baseURL, (await createWorkflow(withoutSignIn.baseURL, packOrdersDocument('Pack the orders'))).id);
			await shoot(page, `${first + 2}-execute-command-refused-${theme}`);
		} finally {
			await server.close();
		}
	});
}
