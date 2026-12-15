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
