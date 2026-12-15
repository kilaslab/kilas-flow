import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-02cj1g / UXD-10: an expression that reads a node the workflow does not
// have is named as it is typed, under the field and on the Set row that holds
// it, and the flag follows the workflow's names as they change.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

async function open(page: Page, baseURL: string) {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'Unknown node references',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'http',
				name: 'Call API',
				type: 'kilasflow.httpRequest',
				typeVersion: 1,
				position: { x: 240, y: 0 },
				parameters: { method: 'GET', url: { mode: 'expression', value: "{{ $('Load customer').item.json.url }}" } }
			},
			{
				id: 'set',
				name: 'Shape',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 480, y: 0 },
				parameters: {
					assignments: {
						assignments: [
							{ id: 'a', name: 'status', type: 'string', value: { mode: 'expression', value: "{{ $('Call API').item.json.status }}" } },
							{ id: 'b', name: 'owner', type: 'string', value: { mode: 'expression', value: '{{ $node["Gone"].json.owner }}' } }
						]
					}
				}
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

test('a field naming a missing node says so, and stops once a node takes that name', async ({ page, server }) => {
	await open(page, server.baseURL);
	await node(page, 'http').click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	const url = panel.getByRole('combobox', { name: 'URL', exact: true });
	await expect(url).toHaveAccessibleDescription(/No node named "Load customer" in this workflow/);

	// Fixing the name by typing clears it as the text changes.
	await url.fill("{{ $('Manual Trigger').item.json.url }}");
	await expect(url).not.toHaveAccessibleDescription(/No node named/);
	await url.fill("{{ $('Load customer').item.json.url }}");
	await expect(url).toHaveAccessibleDescription(/No node named "Load customer"/);

	// Giving a node that name clears it too: the check reads the workflow's
	// names as they are now, not as they were when the panel opened.
	await node(page, 'manual').click();
	const trigger = page.getByRole('region', { name: 'Manual Trigger properties' });
	const name = trigger.getByRole('textbox', { name: 'Node name' });
	await name.fill('Load customer');
	await name.press('Enter');
	await node(page, 'http').click();
	await expect(panel.getByRole('combobox', { name: 'URL', exact: true })).not.toHaveAccessibleDescription(/No node named/);
});

test('a Set row naming a missing node is the row that is marked', async ({ page, server }) => {
	await open(page, server.baseURL);
	await node(page, 'set').click();
	const panel = page.getByRole('region', { name: 'Shape properties' });
	const values = panel.getByRole('textbox', { name: 'Fields to Set field value' });
	await expect(values).toHaveCount(2);

	await expect(values.nth(0)).not.toHaveAttribute('aria-invalid', 'true');
	await expect(values.nth(1)).toHaveAttribute('aria-invalid', 'true');
	await expect(values.nth(1)).toHaveAccessibleDescription(/No node named "Gone" in this workflow/);
	await expect(panel.locator('[data-assignment-problem]')).toHaveCount(1);

	await values.nth(1).fill('{{ $node["Call API"].json.owner }}');
	await expect(values.nth(1)).not.toHaveAttribute('aria-invalid', 'true');
	await expect(panel.locator('[data-assignment-problem]')).toHaveCount(0);
});
