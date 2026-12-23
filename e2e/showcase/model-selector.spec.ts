import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { modelChoiceDocument, startModelChoiceStub } from '../helpers/model-choice';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// A selector that chooses the agent's model by the item, in both themes. The
// models are scripts; no provider is called.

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
	test(`${first} a selector that chooses the model, ${theme}`, async ({ page }) => {
		const stub = await startModelChoiceStub();
		const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
		try {
			await forceTheme(page, theme);
			const workflow = await createWorkflow(server.baseURL, modelChoiceDocument('Support', stub.port));
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(7);
			await shoot(page, `${first}-model-selector-canvas-${theme}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="selector"]').click();
			await expect(page.getByRole('region', { name: 'Model Selector properties' })).toBeVisible();
			await shoot(page, `${first + 1}-model-selector-node-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await expect(page.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(2);
			await shoot(page, `${first + 2}-model-selector-run-${theme}`);
		} finally {
			await server.close();
			await stub.close();
		}
	});
}
