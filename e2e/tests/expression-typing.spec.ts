import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-mxmjt7 / UXE-24: typing "{{" in a fixed field, or "=" in an empty one,
// turns it into an expression the same way in a plain field and in a Set row,
// with the caret left inside the braces; the row's type reads in full.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

async function open(page: Page, baseURL: string) {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'Expression typing',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: '' } },
			{
				id: 'set',
				name: 'Shape',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 480, y: 0 },
				parameters: { assignments: { assignments: [{ id: 'a', name: 'greeting', type: 'string', value: '' }] } }
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'http', port: 'main' }, target: { nodeId: 'set', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
}

test('typing {{ into a fixed URL opens an expression with the caret between the braces', async ({ page, server }) => {
	await open(page, server.baseURL);
	await node(page, 'http').click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	await expect(panel).toBeVisible();
	const mode = panel.getByRole('switch', { name: 'URL: expression mode' });
	await expect(mode).toHaveAttribute('aria-checked', 'false');

	await panel.getByRole('textbox', { name: 'URL', exact: true }).pressSequentially('https://api.test/items/{{');

	await expect(mode).toHaveAttribute('aria-checked', 'true');
	const expression = panel.getByRole('combobox', { name: 'URL', exact: true });
	await expect(expression).toHaveValue('https://api.test/items/{{  }}');
	await expect(expression).toBeFocused();

	// The caret was left inside the braces, so what comes next lands there.
	await page.keyboard.type('$json.id');
	await expect(expression).toHaveValue('https://api.test/items/{{ $json.id }}');

	// Back to Fixed keeps the text as data, and typing on stays fixed: that is
	// how a literal {{ is kept.
	await mode.click();
	await expect(mode).toHaveAttribute('aria-checked', 'false');
	const fixed = panel.getByRole('textbox', { name: 'URL', exact: true });
	await expect(fixed).toHaveValue('https://api.test/items/{{ $json.id }}');
	await fixed.press('End');
	await fixed.pressSequentially('/x');
	await expect(fixed).toHaveValue('https://api.test/items/{{ $json.id }}/x');
	await expect(mode).toHaveAttribute('aria-checked', 'false');
});

test('= in an empty Set value opens an empty expression, and the row names its type in full', async ({ page, server }) => {
	await open(page, server.baseURL);
	await node(page, 'set').click();
	const panel = page.getByRole('region', { name: 'Shape properties' });
	await expect(panel).toBeVisible();

	// The type select shows whole words, not a clipped "stri".
	const type = panel.getByRole('combobox', { name: 'Fields to Set field type' });
	await expect(type).toHaveText('String');
	await expect(type).toHaveAttribute('data-value', 'string');
	// The label is not cut short inside the trigger either.
	expect(await type.locator('[data-slot="select-value"]').evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	const box = await type.boundingBox();
	expect(box?.width ?? 0).toBeGreaterThanOrEqual(80);

	const mode = panel.getByRole('switch', { name: 'Fields to Set greeting: expression mode' });
	await expect(mode).toHaveAttribute('aria-checked', 'false');
	const value = panel.getByRole('textbox', { name: 'Fields to Set field value' });
	await value.pressSequentially('=');

	await expect(mode).toHaveAttribute('aria-checked', 'true');
	await expect(value).toHaveValue('{{  }}');
	await page.keyboard.type('$json.name');
	await expect(value).toHaveValue('{{ $json.name }}');

	// An = typed after text is just text.
	await mode.click();
	await value.fill('a');
	await value.press('End');
	await value.pressSequentially('=b');
	await expect(value).toHaveValue('a=b');
	await expect(mode).toHaveAttribute('aria-checked', 'false');
});
