import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';

// The import report as a list (FEAT-s99vdp).
//
// It was a five-column table inside a 30rem drawer, so the reason, the one
// column that explains anything, sat past the right edge behind a horizontal
// scroll, and a workflow with several nodes of one unsupported type said the
// same sentence once per node. Each cause now reads once, with the nodes it
// hit under it, and a node's name shows that node on the canvas.

const MYSTERY = 'n8n-nodes-base.noSuchNode';

function n8nWorkflow(): Record<string, unknown> {
	const mystery = (id: string, name: string, x: number) => ({ id, name, type: MYSTERY, typeVersion: 1, position: [x, 0], parameters: {} });
	return {
		name: 'Grouped report',
		nodes: [
			{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
			mystery('mystery-a', 'Mystery A', 260),
			mystery('mystery-b', 'Mystery B', 520),
			mystery('mystery-c', 'Mystery C', 4200)
		],
		connections: { Start: { main: [[{ node: 'Mystery A', type: 'main', index: 0 }]] } }
	};
}

/**
 * Nothing in it scrolls sideways. A truncated line clips on purpose and has
 * its full text a click away, so only scroll containers count.
 */
async function expectNoSidewaysScroll(sheet: Locator): Promise<void> {
	const overflowing = await sheet.evaluate((root) =>
		[root, ...root.querySelectorAll('*')]
			.filter((element) => element.scrollWidth > element.clientWidth + 1 && ['auto', 'scroll'].includes(getComputedStyle(element).overflowX))
			.map((element) => element.tagName.toLowerCase() + (element.className ? `.${String(element.className).split(' ')[0]}` : ''))
	);
	expect(overflowing).toEqual([]);
}

function canvasNode(page: Page, name: string): Locator {
	return page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').filter({ hasText: name }).first();
}

test('the import report reads a cause once, wraps inside its drawer, and shows a node from its name', async ({ page, server }) => {
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ format: 'n8n', workflow: n8nWorkflow() })
	});
	expect(response.status).toBe(201);
	const imported = await response.json();

	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"]')).toBeVisible();

	// Zoomed in on the middle, so the far node is off screen and showing it
	// has to move the view.
	for (let step = 0; step < 5; step++) await page.getByTestId('zoom-in').click();
	const far = canvasNode(page, 'Mystery C');
	await expect(far).not.toBeInViewport();

	await page.getByRole('button', { name: 'Import report · 3' }).click();
	const drawer = page.getByRole('dialog', { name: 'Import report' });
	await expect(drawer).toBeVisible();

	// Three nodes, one cause: one entry, which names all three.
	const entries = drawer.locator('[data-diagnostic]');
	await expect(entries).toHaveCount(1);
	await expect(entries.first().locator('[data-diagnostic-reason]')).toContainText(MYSTERY);
	await expect(entries.first().locator('[data-diagnostic-nodes]')).toContainText('3 nodes:');
	await expectNoSidewaysScroll(drawer);

	// The reason is read in full where it is, not past the drawer's edge.
	// Both edges are read in one step: the drawer slides in, so two reads a
	// round trip apart measure it at two places.
	const edges = await drawer.evaluate((panel) => ({
		reason: panel.querySelector('[data-diagnostic-reason]')!.getBoundingClientRect().right,
		panel: panel.getBoundingClientRect().right
	}));
	expect(edges.reason).toBeLessThanOrEqual(edges.panel);

	// Its name shows the far node: the drawer closes, the node is selected,
	// the view has moved to it, and focus is on it rather than back on the
	// header button.
	await drawer.getByRole('button', { name: 'Show Mystery C on the canvas' }).click();
	await expect(drawer).toBeHidden();
	await expect(far).toHaveClass(/selected/);
	await expect(far).toBeInViewport();
	await expect(far).toBeFocused();
});

test('a pasted node is shown from the paste report, and a deleted one is left as text', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('Paste report links'));
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(1);

	const { nodes } = n8nWorkflow() as { nodes: Record<string, unknown>[] };
	await page.locator('[data-testid="workflow-canvas"]').evaluate((element, pasted) => {
		const data = new DataTransfer();
		data.setData('text/plain', pasted);
		element.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
	}, JSON.stringify({ nodes: nodes.slice(1, 3), connections: {} }));

	const status = page.getByRole('status').filter({ hasText: 'Pasted 2 nodes' });
	await status.getByRole('button', { name: 'View paste report' }).click();
	const sheet = page.getByRole('dialog', { name: 'Paste report' });
	await expect(sheet.locator('[data-diagnostic]')).toHaveCount(1);
	await expect(sheet.locator('[data-diagnostic-nodes]')).toContainText('2 nodes:');
	await expectNoSidewaysScroll(sheet);

	await sheet.getByRole('button', { name: 'Show Mystery B on the canvas' }).click();
	await expect(sheet).toBeHidden();
	await expect(canvasNode(page, 'Mystery B')).toHaveClass(/selected/);
	await expect(canvasNode(page, 'Mystery A')).not.toHaveClass(/selected/);
	await expect(canvasNode(page, 'Mystery B')).toBeFocused();

	// Deleted since the paste: the report still names it, but has nothing to show.
	await canvasNode(page, 'Mystery A').click();
	await page.keyboard.press('Delete');
	await expect(canvasNode(page, 'Mystery A')).toHaveCount(0);
	await status.getByRole('button', { name: 'View paste report' }).click();
	await expect(sheet.locator('[data-diagnostic-nodes]')).toContainText('Mystery A');
	await expect(sheet.getByRole('button', { name: 'Show Mystery A on the canvas' })).toHaveCount(0);
	await expect(sheet.getByRole('button', { name: 'Show Mystery B on the canvas' })).toBeVisible();
});

test('the post-import dialog opens on its report without scrolling sideways', async ({ page, server }) => {
	const workflow = n8nWorkflow() as { nodes: Record<string, unknown>[]; connections: Record<string, unknown> };
	// A webhook puts a Copy URL button in the report, which is where focus
	// used to land and drag the dialog sideways.
	workflow.nodes.push({ id: 'hook', name: 'Incoming', type: 'n8n-nodes-base.webhook', typeVersion: 2, position: [0, 300], parameters: { path: 'grouped-report', httpMethod: 'POST' } });
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	await page.locator('#import-paste').fill(JSON.stringify(workflow));
	await page.locator('#import-name').fill('Grouped report (dialog)');
	await page.getByRole('button', { name: 'Import workflow' }).evaluate((button: HTMLElement) => button.click());

	const dialog = page.getByRole('dialog');
	await expect(dialog.locator('[data-diagnostic]')).toHaveCount(1);
	await expect(dialog.getByRole('button', { name: 'Copy webhook URL for Incoming' })).toBeVisible();
	await expectNoSidewaysScroll(dialog);
	expect(await dialog.evaluate((element) => element.scrollLeft)).toBe(0);
	// The import dialog has no canvas beside it, so names stay text.
	await expect(dialog.locator('[data-diagnostic-node]')).toHaveCount(0);
});
