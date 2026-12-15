import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-kpn0m3 AC1/AC2: an on/off property is a switch, and the Fixed |
// Expression control is a 24 px two-segment switch that fills the mode in
// force.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

async function stored(baseURL: string, id: string): Promise<any> {
	const body = await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json();
	return body.latestVersion.document;
}

async function openRequest(page: Page, baseURL: string): Promise<string> {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'Inspector controls',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: 'https://api.test/items' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'http').click();
	await expect(page.getByRole('region', { name: 'Call API properties' })).toBeVisible();
	return workflow.id;
}

test('an on/off property is a switch that shows what it reveals and is saved', async ({ page, server }) => {
	const id = await openRequest(page, server.baseURL);
	const panel = page.getByRole('region', { name: 'Call API properties' });
	const sendHeaders = panel.getByRole('switch', { name: 'Send headers', exact: true });
	await expect(sendHeaders).toHaveAttribute('aria-checked', 'false');
	await expect(panel.getByRole('group', { name: 'Headers' })).toHaveCount(0);
	await expect(panel.locator('input[type="checkbox"]')).toHaveCount(0);

	await sendHeaders.click();
	await expect(sendHeaders).toHaveAttribute('aria-checked', 'true');
	await expect(panel.getByRole('group', { name: 'Headers' })).toBeVisible();

	// The property's label names the switch, so a click on it flips it too.
	await panel.locator('label', { hasText: /^Send headers$/ }).click();
	await expect(sendHeaders).toHaveAttribute('aria-checked', 'false');
	await sendHeaders.press('Space');
	await expect(sendHeaders).toHaveAttribute('aria-checked', 'true');

	const save = page.getByRole('button', { name: 'Save', exact: true });
	await save.click();
	await expect(save).toBeDisabled();
	const saved = (await stored(server.baseURL, id)).nodes.find((candidate: any) => candidate.id === 'http');
	expect(saved.parameters.sendHeaders).toBe(true);
});

test('Fixed | Expression is one 24 px switch whose filled segment follows the mode', async ({ page, server }) => {
	await openRequest(page, server.baseURL);
	const panel = page.getByRole('region', { name: 'Call API properties' });
	const mode = panel.getByRole('switch', { name: 'URL: expression mode' });
	await expect(mode).toHaveText(/^Fixed\s*Expression$/);
	expect((await mode.boundingBox())?.height).toBe(24);

	const fill = (side: 'on' | 'off') => mode.locator(`[data-segment="${side}"]`).evaluate((element) => getComputedStyle(element).backgroundColor);
	const transparent = /rgba\(0, 0, 0, 0\)|transparent/;
	await expect(mode).toHaveAttribute('aria-checked', 'false');
	expect(await fill('off')).not.toMatch(transparent);
	expect(await fill('on')).toMatch(transparent);

	await mode.click();
	await expect(mode).toHaveAttribute('aria-checked', 'true');
	await expect(panel.getByRole('combobox', { name: 'URL', exact: true })).toHaveValue('https://api.test/items');
	await expect.poll(() => fill('on')).not.toMatch(transparent);
	await expect.poll(() => fill('off')).toMatch(transparent);
});
