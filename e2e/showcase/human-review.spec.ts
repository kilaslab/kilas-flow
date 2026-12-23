import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { reviewedAgentDocument, startReviewedAgentStub } from '../helpers/reviewed-agent';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// An agent that asks a person first, in both themes: the graph, the node's
// settings, the run that waits, the page that answers it, and the run after.
// The model is a script; no provider is called.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

for (const [first, theme] of [
	[60, 'light'],
	[66, 'dark']
] as [number, KfTheme][]) {
	test(`${first} an agent that asks a person first, ${theme}`, async ({ page }) => {
		const stub = await startReviewedAgentStub();
		const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
		try {
			await forceTheme(page, theme);
			const workflow = await createWorkflow(server.baseURL, reviewedAgentDocument('Refund assistant', stub.port));
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(6);
			await shoot(page, `${first}-human-review-canvas-${theme}`);

			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="review"]').click();
			await expect(page.getByRole('region', { name: 'Ask the owner properties' })).toBeVisible();
			await shoot(page, `${first + 1}-human-review-node-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await expect(page.getByTestId('waiting-question')).toContainText('250000');
			await expect(page.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(2);
			await shoot(page, `${first + 2}-human-review-waiting-${theme}`);

			const [review] = await Promise.all([page.waitForEvent('popup'), page.getByTestId('waiting-question').getByRole('link', { name: 'Review' }).click()]);
			await review.getByRole('button', { name: 'Approve' }).waitFor();
			await shoot(review, `${first + 3}-human-review-page-${theme}`);
			await review.getByRole('button', { name: 'Approve' }).click();

			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await expect(page.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(3);
			await shoot(page, `${first + 4}-human-review-approved-${theme}`);
		} finally {
			await server.close();
			await stub.close();
		}
	});
}
