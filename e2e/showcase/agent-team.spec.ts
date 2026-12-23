import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { agentTeamDocument, startAgentTeamStub } from '../helpers/agent-team';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// An agent that gives work to another, in both themes. The models are
// scripts; no provider is called.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

for (const [first, theme] of [
	[72, 'light'],
	[76, 'dark']
] as [number, KfTheme][]) {
	test(`${first} an agent that gives work to another, ${theme}`, async ({ page }) => {
		const stub = await startAgentTeamStub();
		const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
		try {
			await forceTheme(page, theme);
			const document = agentTeamDocument('Shop team', stub.port) as { nodes: { id: string; parameters?: Record<string, unknown> }[] };
			const lead = document.nodes.find((node) => node.id === 'agent');
			lead!.parameters = { ...lead!.parameters, options: { toolConcurrency: 3, maxToolCalls: 20, maxTotalTokens: 100000, summarizeAboveTokens: 50000 } };
			const workflow = await createWorkflow(server.baseURL, document);
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(6);
			await shoot(page, `${first}-agent-team-canvas-${theme}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="researcher"]').click();
			await expect(page.getByRole('region', { name: 'Researcher properties' })).toBeVisible();
			await shoot(page, `${first + 1}-agent-tool-node-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await expect(page.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(6);
			await shoot(page, `${first + 2}-agent-team-run-${theme}`);

			// What the agent itself can be told to do, on the same workflow.
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="agent"]').click();
			await expect(page.getByRole('region', { name: 'Shop assistant properties' })).toBeVisible();
			await shoot(page, `${first + 3}-agent-node-${theme}`);
		} finally {
			await server.close();
			await stub.close();
		}
	});
}
