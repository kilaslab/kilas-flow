import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-eqzpzq AC5: a double click (or Enter) on a node opens the node view,
// with what came in on the left, the parameters in the middle and what went
// out on the right, fed by the last run from this editor.

const code = (id: string, name: string, x: number, jsCode: string) => ({ id, name, type: 'kilasflow.jsCode', typeVersion: 1, position: { x, y: 0 }, parameters: { mode: 'runOnceForAllItems', jsCode } });

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Node view',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		code('prepare', 'Prepare', 240, "return [1, 2, 3].map((n) => ({ json: { n, label: 'row ' + n } }))"),
		code('shape', 'Shape', 480, 'return items.map((item) => ({ json: { doubled: item.json.n * 2 } }))')
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'shape', port: 'main' } }
	],
	settings: {}
};

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

test('a double click opens the node view with Input, Parameters and Output from the last run', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'shape')).toBeVisible();

	// Before a run there is nothing to show yet, and the view says so.
	await node(page, 'shape').dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();
	await expect(view.getByRole('heading', { name: 'Shape' })).toBeVisible();
	await expect(view.locator('[data-node-view-column="in"]')).toContainText('No input data yet');
	await expect(view.locator('[data-node-view-column="out"]')).toContainText('No output data yet');
	await page.keyboard.press('Escape');
	await expect(view).toHaveCount(0);

	await page.getByTestId('toolbar-run').click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="shape"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	// Enter on the selected node opens the same view, now with the run's data.
	await node(page, 'shape').click();
	await page.keyboard.press('Enter');
	await expect(view).toBeVisible();
	const input = view.locator('[data-node-view-column="in"]');
	const output = view.locator('[data-node-view-column="out"]');
	await expect(input.getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(input.locator('[data-schema-field="label"]')).toContainText('row 1');
	await expect(output.getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(output.getByRole('columnheader', { name: 'doubled' })).toBeVisible();
	await expect(output.getByRole('cell', { name: '6', exact: true })).toBeVisible();
	// The parameters are the same panel the side rail shows.
	await expect(view.locator('[data-node-view-column="parameters"]')).toBeVisible();

	// Search narrows the items and says how many are left.
	await output.getByRole('textbox', { name: 'Search Output' }).fill('4');
	await expect(output.getByTestId('run-pane-count')).toHaveText('1 of 3 items');

	// Execute step from the view runs the node again.
	await view.getByRole('button', { name: 'Execute step Shape' }).click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="shape"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	await view.getByRole('button', { name: 'Close node view' }).click();
	await expect(view).toHaveCount(0);
	// Closed, the side rail is back for the selected node.
	await expect(page.getByRole('region', { name: 'Last run of Shape' })).toBeVisible();
});

test('an empty pane runs the step from where it says nothing has come yet', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'shape')).toBeVisible();

	await node(page, 'shape').dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();
	// Both empty panes offer the run, and either one starts it.
	await expect(view.getByTestId('node-view-run-step-empty')).toBeEnabled();
	await view.getByTestId('node-view-run-step-input').click();

	// The run up to this step fills both sides in place, and the buttons go
	// with the emptiness they answered.
	await expect(view.locator('[data-node-view-column="in"]').getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(view.locator('[data-node-view-column="out"]').getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(view.getByTestId('node-view-run-step-empty')).toHaveCount(0);
	await expect(view.getByTestId('node-view-run-step-input')).toHaveCount(0);
});

test('a trigger has no input pane, so only its output offers the run', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'manual')).toBeVisible();

	await node(page, 'manual').dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();
	await expect(view.locator('[data-node-view-column="in"]')).toHaveCount(0);
	await expect(view.getByTestId('node-view-run-step-input')).toHaveCount(0);
	await expect(view.getByTestId('node-view-run-step-empty')).toBeVisible();
});
