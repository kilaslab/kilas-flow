import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-mxmjt7 / UXE-14: a required field left empty is marked while editing,
// on the node and under the field, instead of only when a run is refused.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const httpNode = (page: Page) => canvas(page).locator('.svelte-flow__node[data-id="http"]');

/** The parameters the node picker stores for a new HTTP Request: every default. */
async function pickerDefaults(baseURL: string): Promise<Record<string, unknown>> {
	const types = (await (await fetch(`${baseURL}/api/v1/node-types`)).json()) as { type: string; parameters?: { key: string; default?: unknown }[] }[];
	const http = types.find((entry) => entry.type === 'kilasflow.httpRequest')!;
	const values: Record<string, unknown> = {};
	for (const property of http.parameters ?? []) if (Object.hasOwn(property, 'default')) values[property.key] = property.default;
	return values;
}

test('an empty required field marks its node and itself until it is filled in', async ({ page, server }) => {
	const parameters = await pickerDefaults(server.baseURL);
	expect(parameters.url).toBeUndefined();
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Required fields',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	// The node says what is missing before anything is saved or run, and the
	// list of server issues above the canvas stays empty.
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(1);
	await expect(httpNode(page)).toHaveAttribute('aria-label', 'Call API: URL is required');
	await expect(canvas(page).locator('.svelte-flow__node[data-id="manual"] [data-invalid="true"]')).toHaveCount(0);
	await expect(page.getByRole('list', { name: 'Workflow validation issues' })).toHaveCount(0);

	// The field says so under itself.
	await httpNode(page).click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	await expect(panel).toBeVisible();
	// The label also shows a required star, hidden from the accessible name.
	const url = panel.getByRole('textbox', { name: 'URL', exact: true });
	await expect(url).toHaveAttribute('aria-invalid', 'true');
	await expect(panel.getByTestId('property-required-empty')).toHaveCount(1);
	await expect(panel.getByTestId('property-required-empty')).toHaveText('Required. The node can’t run until this is filled in.');

	// Typing a URL clears both.
	await url.fill('https://example.com/items');
	await expect(panel.getByTestId('property-required-empty')).toHaveCount(0);
	await expect(url).not.toHaveAttribute('aria-invalid', 'true');
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(0);
	await expect(httpNode(page)).toHaveAttribute('aria-label', 'Call API');

	// Spaces alone are still empty.
	await url.fill('   ');
	await expect(panel.getByTestId('property-required-empty')).toHaveCount(1);
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(1);

	// A disabled node never runs, so it asks for nothing.
	await httpNode(page).click();
	await page.getByRole('button', { name: 'Disable Call API' }).click();
	await expect(httpNode(page).locator('[data-disabled="true"]')).toHaveCount(1);
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(0);
});

test('a run refused for an empty required field lists it once, by its label, and drops it once filled', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Required fields: refused',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: '  ' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(1);

	// The compiler refuses the blank URL once (its own check and the HTTP
	// node's validator used to say it twice), and the editor lists it by the
	// field's label rather than the server's `node "http" …` sentence.
	await page.getByTestId('toolbar-run').click();
	const list = page.getByRole('list', { name: 'Workflow validation issues' });
	await expect(list.getByRole('listitem')).toHaveCount(1);
	await expect(list.getByRole('listitem')).toHaveText('Call API: URL is required (node)');
	await expect(httpNode(page)).toHaveAttribute('aria-label', 'Call API: URL is required');

	// Filling the field clears the list and the badge at once, before any save or run.
	await httpNode(page).click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	await panel.getByRole('textbox', { name: 'URL', exact: true }).fill('https://example.com/items');
	await expect(list).toHaveCount(0);
	await expect(httpNode(page).locator('[data-invalid="true"]')).toHaveCount(0);
});
