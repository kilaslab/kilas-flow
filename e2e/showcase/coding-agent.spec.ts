import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { codingAgentDocument, connectedCodingAgentDocument, scriptedCodingAgent } from '../helpers/coding-agent';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { forceTheme, type KfTheme } from '../visual/fixtures';

// The Coding Agent node, in both themes: its fields, and a finished run. The
// agent is a stand-in that prints what Claude Code prints; no model is called.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

for (const [first, theme] of [
	[41, 'light'],
	[44, 'dark']
] as [number, KfTheme][]) {
	test(`${first} the Coding Agent node, ${theme}`, async ({ page }) => {
		const server = await startServer({ codingAgent: await scriptedCodingAgent() });
		try {
			await forceTheme(page, theme);
			const workflow = await createWorkflow(
				server.baseURL,
				await codingAgentDocument(server.baseURL, 'Fix failing cart', { permission: 'commands', commands: 'npm test', model: 'sonnet' })
			);
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="agent"]').click();
			await expect(page.getByRole('region', { name: 'Fix the cart properties' })).toBeVisible();
			await shoot(page, `${first}-coding-agent-${theme}`);

			const id = await runWorkflow(server.baseURL, workflow.id);
			await waitForExecution(server.baseURL, id);
			await page.goto(`${server.baseURL}/executions/${id}`);
			await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Fix the cart' }).first().click();
			const inspector = page.getByRole('complementary', { name: 'Node data' });
			await expect(inspector).toContainText('the 14 cart tests pass');
			await shoot(page, `${first + 1}-coding-agent-run-${theme}`);
			await inspector.getByRole('tab', { name: 'Console' }).click();
			await expect(inspector.getByRole('tabpanel', { name: 'Console' })).toContainText('npm test');
			await shoot(page, `${first + 2}-coding-agent-console-${theme}`);

			// With a memory, a tool and a skill, and signing in with a subscription.
			const connected = await createWorkflow(server.baseURL, await connectedCodingAgentDocument(server.baseURL, 'Coding agent with tools'));
			await page.goto(`${server.baseURL}/app/workflows/${connected.id}`);
			await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(5);
			await shoot(page, `${first + 6}-coding-agent-connected-${theme}`);
			await page.getByRole('button', { name: 'Add step' }).click();
			const picker = page.getByTestId('node-picker');
			await picker.locator('#node-picker-search').fill('code');
			await expect(picker.getByRole('option').filter({ hasText: 'Coding Agent' }).first()).toBeVisible();
			await shoot(page, `${first + 9}-coding-agent-picker-${theme}`);
			await page.keyboard.press('Escape');
			await expect(picker).toBeHidden();
			await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="style"]').click();
			await expect(page.getByRole('region', { name: 'House style properties' })).toBeVisible();
			await shoot(page, `${first + 7}-agent-skill-${theme}`);
			await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, connected.id));
			const again = await runWorkflow(server.baseURL, connected.id);
			await waitForExecution(server.baseURL, again);
			await page.goto(`${server.baseURL}/executions/${again}`);
			await expect(page.getByTestId('ai-logs-panel')).toContainText('Calculator');
			await shoot(page, `${first + 8}-coding-agent-tool-calls-${theme}`);
		} finally {
			await server.close();
		}
	});
}
