import type { Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// Two people on one workflow, and a line that drops: what is on the canvas is
// what is saved, and a run that goes on is not called failed.

const step = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const document = () => ({
	schemaVersion: 1,
	name: 'Save and line',
	nodes: [step('manual', 'Manual Trigger', 'manual', 0), step('http', 'Call API', 'httpRequest', 240, { method: 'GET', url: 'https://example.com/first' }), step('slow', 'Slow', 'jsCode', 240, { mode: 'runOnceForAllItems', jsCode: 'await new Promise((resolve) => setTimeout(resolve, 2500)); return items' })],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'slow', port: 'main' } }],
	settings: {}
});
const url = (page: Page) => page.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });

async function open(page: Page, baseURL: string) {
	const workflow = document();
	workflow.nodes[1].position.y = 200;
	const { id } = await createWorkflow(baseURL, workflow);
	await page.goto(`${baseURL}/app/workflows/${id}`);
	await page.getByTestId('workflow-canvas').locator('.svelte-flow__node[data-id="http"]').click();
	return { id, workflow, storedURL: async () => (await apiJson(baseURL, 'GET', `/workflows/${id}`)).latestVersion.document.nodes[1].parameters.url };
}

test('"Save mine anyway" saves what is on the canvas now, not what was refused', async ({ page, server }) => {
	const { id, workflow, storedURL } = await open(page, server.baseURL);
	await url(page).fill('https://example.com/mine');
	await apiJson(server.baseURL, 'PUT', `/workflows/${id}`, { ...workflow, name: 'Changed elsewhere' });
	await page.getByTestId('toolbar-save').click();
	const mine = page.getByRole('button', { name: 'Save mine anyway' });
	await expect(mine).toBeVisible();
	await url(page).fill('https://example.com/mine-later');
	await mine.click();
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	expect(await storedURL()).toBe('https://example.com/mine-later');
	await expect(url(page)).toHaveValue('https://example.com/mine-later');
	await expect(page.getByRole('button', { name: 'Reload theirs' })).toHaveCount(0);
});

test('looks at a run that get no answer do not end it', async ({ page, server }) => {
	const { nodes, ...rest } = document();
	const { id } = await createWorkflow(server.baseURL, { ...rest, nodes: nodes.filter((node) => node.id !== 'http') });
	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	let refused = 0;
	await page.route(/\/api\/v1\/executions\/exec_[^/?]+(\?|$)/, async (route) => {
		refused += 1;
		if (refused === 1) return route.abort('internetdisconnected');
		if (refused === 2) return route.fulfill({ status: 502, contentType: 'text/html', body: 'Bad gateway' });
		return route.continue();
	});
	await page.getByTestId('toolbar-run').click();
	const notes = page.getByTestId('canvas-notes');
	await expect(notes).toContainText('No answer from the server');
	await expect(notes).toContainText('Run succeeded', { timeout: 15_000 });
	expect(refused).toBeGreaterThan(2);
	await expect(page.getByTestId('workflow-canvas').locator('.svelte-flow__node[data-id="slow"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
});
