import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-02cj1g / UXD-10: an expression field shows what it gives for an item
// of the node's last run, evaluated by the server as you type, steps through
// the items, shows the server's reason for a broken template, and completes
// the $json fields the node received.

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Expression preview',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'prepare',
			name: 'Prepare',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: { mode: 'runOnceForAllItems', jsCode: "return [1, 2, 3].map((n) => ({ json: { n, label: 'row ' + n } }))" }
		},
		{
			id: 'render',
			name: 'Render',
			type: 'kilasflow.markdown',
			typeVersion: 1,
			position: { x: 480, y: 0 },
			parameters: { mode: 'markdownToHtml', markdown: { mode: 'expression', value: '# {{ $json.label }}' }, destinationKey: 'data' }
		}
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'render', port: 'main' } }
	],
	settings: {}
};

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

test('an expression previews its result for each item of the last run', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'render')).toBeVisible();

	// Before a run there is nothing to evaluate against, and the field says so.
	await node(page, 'render').click();
	const panel = page.getByRole('region', { name: 'Render properties' });
	await expect(panel).toBeVisible();
	await expect(panel.getByTestId('expression-result-unavailable')).toBeVisible();

	await page.getByTestId('toolbar-run').click();
	await expect(node(page, 'render').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	await node(page, 'render').click();
	const result = panel.getByTestId('expression-result');
	await expect(result).toContainText('Result 1/3:');
	await expect(result.locator('output')).toHaveText('# row 1');

	// Stepping picks another item of the run.
	await result.getByRole('button', { name: 'Next item' }).click();
	await expect(result).toContainText('Result 2/3:');
	await expect(result.locator('output')).toHaveText('# row 2');
	await result.getByRole('button', { name: 'Previous item' }).click();
	await expect(result.locator('output')).toHaveText('# row 1');
	await result.getByRole('button', { name: 'Next item' }).click();
	await expect(result.locator('output')).toHaveText('# row 2');

	// Typing changes the result once the typing pauses.
	const markdown = panel.getByRole('combobox', { name: 'Markdown', exact: true });
	await markdown.fill('{{ $json.n * 10 }}');
	await expect(result.locator('output')).toHaveText('20');

	// A broken template shows the server's reason instead of a value.
	await markdown.fill('{{ $json.n + }}');
	await expect(result.locator('output')).toHaveText(/^\[Error: .+\]$/);
	await expect(result.locator('output')).toHaveClass(/text-destructive/);

	// Text around the braces is kept as it is.
	await markdown.fill('{{ $json.label }}!');
	await expect(result.locator('output')).toHaveText('row 2!');

	// The fields the node received are offered as completions.
	await markdown.fill('{{ $json.');
	await expect(panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option', { name: /\$json\.label/ })).toBeVisible();
});

// "No. HP" and "First name" are ordinary names of a spreadsheet's columns: what
// the suggestions write for them has to read them.
test('a suggestion reads the field it names, whatever its name is', async ({ page, server }) => {
	const row = { 'No. HP': '0812', 'First name': 'Ani', 'Say "hi" [1]': 'quoted', order: { 'Qty.': 3, id: 7 } };
	const nodes = DOCUMENT.nodes.map((entry) =>
		entry.id === 'prepare' ? { ...entry, parameters: { mode: 'runOnceForAllItems', jsCode: `return [{ json: ${JSON.stringify(row)} }]` } } : entry
	);
	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, name: 'Suggested names', nodes });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('toolbar-run').click();
	await expect(node(page, 'render').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await node(page, 'render').click();

	const panel = page.getByRole('region', { name: 'Render properties' });
	const markdown = panel.getByRole('combobox', { name: 'Markdown', exact: true });
	const suggestions = panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option');
	const result = panel.getByTestId('expression-result').locator('output');
	for (const [typed, picked, value] of [
		['$json.', '$json["No. HP"]', '0812'],
		['$json.no', '$json["No. HP"]', '0812'],
		['$json.first', '$json["First name"]', 'Ani'],
		['$json.say', '$json["Say \\"hi\\" [1]"]', 'quoted'],
		['$json.order.q', '$json.order["Qty."]', '3'],
		['$json.order.id', '$json.order.id', '7']
	]) {
		await markdown.fill('');
		await markdown.pressSequentially(`{{ ${typed}`);
		await suggestions.filter({ hasText: picked }).first().click();
		await expect(markdown).toHaveValue(`{{ ${picked} }}`);
		await expect(result).toHaveText(value);
	}
});
