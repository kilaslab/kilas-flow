import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';

// Replacing an import's unsupported placeholder (FEAT-s99vdp AC6).
//
// The placeholder's panel listed its capsule (original type, version and the
// whole original node) as fields to edit, and the only way out was to delete
// the node, add another and wire it again by hand. The panel now says what
// the node was, shows the capsule as read-only text and offers Replace,
// which keeps the node's place, name and wires in one undoable edit.

const MYSTERY = 'n8n-nodes-base.noSuchNode';
const CANVAS = '[data-testid="workflow-canvas"]';

function n8nWorkflow(): Record<string, unknown> {
	return {
		name: 'Replace placeholder',
		nodes: [
			{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
			{ id: 'mystery', name: 'Mystery', type: MYSTERY, typeVersion: 3, position: [260, 0], parameters: { endpoint: 'https://example.test/hook' } },
			{ id: 'end', name: 'End', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [520, 0], parameters: {} }
		],
		connections: {
			Start: { main: [[{ node: 'Mystery', type: 'main', index: 0 }]] },
			Mystery: { main: [[{ node: 'End', type: 'main', index: 0 }]] }
		}
	};
}

function canvasNode(page: Page, name: string): Locator {
	return page.locator(`${CANVAS} .svelte-flow__node`).filter({ hasText: name }).first();
}

test('Replace puts a real node in the placeholder’s place, keeps its name and wires, and Undo brings it back', async ({ page, server }) => {
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ format: 'n8n', workflow: n8nWorkflow() })
	});
	expect(response.status).toBe(201);
	const imported = await response.json();

	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	await expect(page.locator(CANVAS)).toBeVisible();

	const mystery = canvasNode(page, 'Mystery');
	await expect(mystery).toContainText('Unsupported');
	await expect(page.locator(`${CANVAS} .svelte-flow__edge`)).toHaveCount(2);

	await mystery.click();
	const summary = page.locator('[data-unsupported-summary]');
	await expect(summary).toBeVisible();
	await expect(summary.locator('[data-unsupported-origin]')).toContainText(MYSTERY);
	// The capsule is text to read, not fields to change.
	await expect(summary.locator('[data-unsupported-original] summary')).toBeVisible();
	await summary.locator('[data-unsupported-original] summary').click();
	await expect(summary.locator('[data-unsupported-original] pre')).toContainText('https://example.test/hook');
	await expect(summary.locator('input, textarea')).toHaveCount(0);

	await summary.getByTestId('replace-node').click();
	const search = page.locator('#node-picker-search');
	await expect(search).toBeFocused();
	await page.keyboard.type('No Operation');
	await page.keyboard.press('Enter');
	await expect(page.getByTestId('node-picker')).toBeHidden();

	// Same name, so expressions that read it still resolve; no longer a
	// placeholder; both wires kept; the new node is the one selected.
	const replaced = canvasNode(page, 'Mystery');
	await expect(replaced).not.toContainText('Unsupported');
	await expect(replaced).toHaveClass(/selected/);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(3);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge`)).toHaveCount(2);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge[aria-label^="Start "][aria-label*=" to Mystery "]`)).toHaveCount(1);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge[aria-label^="Mystery "][aria-label*=" to End "]`)).toHaveCount(1);
	await expect(page.getByRole('status').filter({ hasText: 'It kept the name Mystery' })).toBeVisible();
	await expect(page.locator('[data-unsupported-summary]')).toHaveCount(0);

	// One edit, so one Undo brings the placeholder and its wires back.
	await page.getByTestId('undo-toolbar').click();
	await expect(canvasNode(page, 'Mystery')).toContainText('Unsupported');
	await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(3);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge`)).toHaveCount(2);
});

// The importer's replacement table (internal/interop/n8n/replacements.go)
// names what to use instead of a node it keeps as a placeholder. The
// placeholder stores that suggestion with its reason, so the panel says the
// same as the import report, and Replace opens the picker on the suggested
// node.
test('the panel says why the placeholder cannot run and what replaces it, and Replace offers that node first', async ({ page, server }) => {
	const workflow = {
		name: 'Replace with the suggestion',
		nodes: [
			{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
			{ id: 'reddit', name: 'Read posts', type: 'n8n-nodes-base.reddit', typeVersion: 1, position: [260, 0], parameters: { resource: 'post', operation: 'getAll' } },
			{ id: 'end', name: 'End', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [520, 0], parameters: {} }
		],
		connections: {
			Start: { main: [[{ node: 'Read posts', type: 'main', index: 0 }]] },
			'Read posts': { main: [[{ node: 'End', type: 'main', index: 0 }]] }
		}
	};
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ format: 'n8n', workflow })
	});
	expect(response.status).toBe(201);
	const imported = await response.json();

	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	await expect(page.locator(CANVAS)).toBeVisible();

	await canvasNode(page, 'Read posts').click();
	const summary = page.locator('[data-unsupported-summary]');
	await expect(summary.getByRole('heading', { name: 'Not available in KilasFlow' })).toBeVisible();
	await expect(summary.locator('[data-unsupported-origin]')).toHaveText('This was the n8n node n8n-nodes-base.reddit, version 1.');
	await expect(summary.locator('[data-unsupported-reason]')).toContainText('KilasFlow has no equivalent of the n8n node "n8n-nodes-base.reddit".');
	const suggestion = summary.locator('[data-unsupported-replacement]');
	await expect(suggestion.getByRole('heading', { name: 'Suggested replacement' })).toBeVisible();
	await expect(suggestion).toContainText("Reddit's API with the HTTP Request node (kilasflow.httpRequest)");
	await expect(summary.locator('input, textarea, select')).toHaveCount(0);

	const replace = summary.getByTestId('replace-node');
	await expect(replace).toHaveAccessibleDescription(/opens with HTTP Request first/);
	await replace.click();

	const picker = page.getByTestId('node-picker');
	await expect(picker.getByRole('heading', { name: 'Replace node' })).toBeVisible();
	const suggested = picker.getByRole('group', { name: 'Suggested' });
	await expect(suggested.getByRole('option')).toHaveCount(1);
	await expect(suggested.getByRole('option')).toContainText('HTTP Request');
	const search = page.locator('#node-picker-search');
	await expect(search).toBeFocused();
	await expect(search).toHaveAttribute('aria-activedescendant', /^node-option-kilasflow\.httpRequest@/);
	// A search is a request for something else: the suggestion steps aside.
	await page.keyboard.type('No Operation');
	await expect(picker.getByRole('group', { name: 'Suggested' })).toHaveCount(0);
	await search.fill('');
	await expect(search).toHaveAttribute('aria-activedescendant', /^node-option-kilasflow\.httpRequest@/);
	await page.keyboard.press('Enter');
	await expect(picker).toBeHidden();

	const replaced = canvasNode(page, 'Read posts');
	await expect(replaced).not.toContainText('Unsupported');
	await expect(page.getByRole('status').filter({ hasText: 'Replaced with HTTP Request' })).toBeVisible();
	await expect(page.locator(`${CANVAS} .svelte-flow__edge`)).toHaveCount(2);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge[aria-label^="Start "][aria-label*=" to Read posts "]`)).toHaveCount(1);
	await expect(page.locator(`${CANVAS} .svelte-flow__edge[aria-label^="Read posts "][aria-label*=" to End "]`)).toHaveCount(1);
	await expect(page.locator('[data-unsupported-summary]')).toHaveCount(0);
});
