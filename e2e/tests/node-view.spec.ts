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

test('a double click opens the node view where the side panel comes in over the node', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const target = node(page, 'shape');
	await expect(target).toBeVisible();

	// Pan until the node sits where the panel will be.
	const at = async () => (await target.boundingBox())!;
	const area = (await canvas(page).boundingBox())!;
	const start = await at();
	const from = { x: area.x + area.width / 2, y: area.y + area.height - 160 };
	await page.mouse.move(from.x, from.y);
	await page.mouse.down();
	await page.mouse.move(from.x + (area.x + area.width - 90 - start.x), from.y, { steps: 8 });
	await page.mouse.up();
	const moved = await at();
	expect(moved.x).toBeGreaterThan(area.x + area.width - 200);

	await page.mouse.dblclick(moved.x + moved.width / 2, moved.y + 20, { delay: 60 });
	await expect(page.getByTestId('node-view')).toBeVisible();
	await expect(page.getByTestId('node-view').getByRole('heading', { name: 'Shape' })).toBeVisible();
});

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

test('a field dragged into a box that takes names goes in as its name', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Dragged names',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			code('prepare', 'Prepare', 240, "return [{ json: { id: 2, customer: { name: 'Sari' }, 'Place, date': 'Solo' } }, { json: { id: 1, customer: { name: 'Budi' }, 'Place, date': 'Kudus' } }]"),
			{ id: 'sort', name: 'Sort', type: 'kilasflow.sort', typeVersion: 1, position: { x: 480, y: 0 }, parameters: { type: 'simple', sortFieldsUI: 'id' } }
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'sort', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('toolbar-run').click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="sort"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await node(page, 'sort').dblclick();

	const view = page.getByTestId('node-view');
	const input = view.locator('[data-node-view-column="in"]');
	const box = view.getByRole('textbox', { name: 'Fields to sort by' });
	await expect(box).toHaveValue('id');
	await input.locator('[data-schema-field="customer.name"]').dragTo(box);
	await expect(box).toHaveValue('id, customer.name');
	await input.locator(`[data-schema-field='["Place, date"]']`).dragTo(box);
	await expect(box).toHaveValue('id, customer.name, Place, date');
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

// FEAT-eqzpzq: hovering an item in one table marks the same item on the other
// side of the node, from the lineage the engine stamps on every item.
const LINEAGE_DOCUMENT = {
	schemaVersion: 1,
	name: 'Paired items',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		// The trigger's one item is empty, which the pane shows as a line rather
		// than a table, so a seed gives Prepare an item with something in it.
		code('seed', 'Seed', 120, 'return [{ json: { list: [1, 2, 3] } }]'),
		code('prepare', 'Prepare', 240, 'return items[0].json.list.map((n) => ({ json: { n } }))'),
		code('shape', 'Shape', 480, 'return items.map((item) => ({ json: { doubled: item.json.n * 2 } }))'),
		// Dropping an item leaves the engine unable to say which output came
		// from which input, so it marks them lost.
		code('trim', 'Trim', 720, 'return items.slice(0, 2).map((item) => ({ json: { kept: item.json.doubled } }))'),
		code('tag', 'Tag', 960, "return items.map((item) => ({ json: { tagged: 'k' + item.json.kept } }))")
	],
	connections: [
		{ id: 'c0', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'seed', port: 'main' } },
		{ id: 'c1', kind: 'main', source: { nodeId: 'seed', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'shape', port: 'main' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'shape', port: 'main' }, target: { nodeId: 'trim', port: 'main' } },
		{ id: 'c4', kind: 'main', source: { nodeId: 'trim', port: 'main' }, target: { nodeId: 'tag', port: 'main' } }
	],
	settings: {}
};

test('hovering an item marks the same item on the other side of the node', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, LINEAGE_DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'tag')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="tag"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	const view = page.getByTestId('node-view');
	const rows = (side: 'in' | 'out') => view.locator(`[data-node-view-column="${side}"]`).getByTestId('run-table').locator('tbody tr');
	const paired = async (side: 'in' | 'out') =>
		rows(side).evaluateAll((list) => list.filter((row) => row.getAttribute('data-paired') === 'true').map((row) => Number(row.getAttribute('data-item-index'))));
	const open = async (id: string) => {
		await node(page, id).dblclick();
		await expect(view).toBeVisible();
		// The input pane opens on its schema; the marking lives in the table.
		await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'Table' }).click();
		await expect(rows('in').first()).toBeVisible();
		await expect(rows('out').first()).toBeVisible();
	};
	const close = async () => {
		await view.getByRole('button', { name: 'Close node view' }).click();
		await expect(view).toHaveCount(0);
	};

	// One to one: each input row marks the one output row made from it.
	await open('shape');
	await expect(rows('in')).toHaveCount(3);
	expect(await paired('out')).toEqual([]);
	await rows('in').nth(1).hover();
	await expect.poll(() => paired('out')).toEqual([1]);
	// The hovered side marks nothing of its own.
	await expect(rows('in').nth(1)).toHaveAttribute('data-hovered', 'true');
	expect(await paired('in')).toEqual([]);
	await rows('out').nth(2).hover();
	await expect.poll(() => paired('in')).toEqual([2]);
	await expect.poll(() => paired('out')).toEqual([]);
	// Leaving the rows clears the marking.
	await view.getByRole('heading', { name: 'Shape' }).hover();
	await expect.poll(() => paired('in')).toEqual([]);
	// So does a search that takes the hovered row away under a still pointer.
	await rows('out').nth(0).hover();
	await expect.poll(() => paired('in')).toEqual([0]);
	await view.locator('[data-node-view-column="out"]').getByRole('textbox', { name: 'Search Output' }).fill('6');
	// Item 0 no longer shows, so nothing marks it. The row left (item 2) may
	// now sit under the pointer, and Chromium can send it a hover after the
	// layout change, so it may be marked or not; both are right.
	await expect(rows('out')).toHaveCount(1);
	await expect.poll(async () => (await paired('in')).includes(0)).toBe(false);
	expect([[], [2]]).toContainEqual(await paired('in'));
	await close();

	// A fan-out: the one input item marks all three it became, and each of
	// them marks it back.
	await open('prepare');
	await rows('in').first().hover();
	await expect.poll(() => paired('out')).toEqual([0, 1, 2]);
	await rows('out').nth(1).hover();
	await expect.poll(() => paired('in')).toEqual([0]);
	await close();

	// Lost lineage marks nothing rather than guessing.
	await open('trim');
	await expect(rows('out')).toHaveCount(2);
	// The hovered row says so once the hover has landed, so the empty marking
	// on the other side is read after it, not before.
	await rows('in').first().hover();
	await expect(rows('in').first()).toHaveAttribute('data-hovered', 'true');
	expect(await paired('out')).toEqual([]);
	await rows('out').first().hover();
	await expect(rows('out').first()).toHaveAttribute('data-hovered', 'true');
	expect(await paired('in')).toEqual([]);
	await close();

	// After it, a one-to-one node pairs its items again.
	await open('tag');
	await rows('in').nth(1).hover();
	await expect.poll(() => paired('out')).toEqual([1]);
	await rows('out').first().hover();
	await expect.poll(() => paired('in')).toEqual([0]);

	// Escape closes the view under a still pointer; opening it again starts
	// with nothing marked.
	await page.keyboard.press('Escape');
	await expect(view).toHaveCount(0);
	await open('tag');
	expect(await paired('in')).toEqual([]);
	expect(await paired('out')).toEqual([]);
});

test('the node view fits a narrow window: nothing wider than its column, nothing pushed out on the left', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.setViewportSize({ width: 1040, height: 760 });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'shape').dblclick();
	const view = page.getByTestId('node-view');
	await view.getByTestId('node-view-run-step-input').click();
	await expect(view.locator('[data-node-view-column="out"]').getByTestId('run-pane-count')).toHaveText('3 items');
	for (const side of ['in', 'out']) {
		const column = view.locator(`[data-node-view-column="${side}"]`);
		// Pressing a button brings it into view, which is what moved the dialog.
		for (const mode of ['Table', 'JSON', 'Schema']) await column.getByRole('radio', { name: mode }).click();
		expect(await column.evaluate((one) => one.scrollWidth - one.clientWidth), side).toBeLessThanOrEqual(0);
	}
	expect(await view.evaluate((one) => [one.scrollLeft, one.scrollWidth - one.clientWidth])).toEqual([0, 0]);
});

test('a step added after one that ran opens with the fields that step put out', async ({ page, server }) => {
	const { connections, nodes, ...rest } = DOCUMENT;
	const workflow = await createWorkflow(server.baseURL, { ...rest, nodes: nodes.slice(0, 2), connections: connections.slice(0, 1) });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'prepare')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="prepare"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	// What starts the workflow received nothing, so its run shows no empty Input.
	await node(page, 'manual').click();
	const lastRun = page.getByTestId('node-last-run');
	await expect(lastRun.locator('[data-run-pane="out"]')).toBeVisible();
	await expect(lastRun.locator('[data-run-pane="in"]')).toHaveCount(0);

	await page.getByRole('button', { name: 'Add a step after Prepare' }).click();
	await page.keyboard.type('http request');
	await page.keyboard.press('Enter');
	const added = canvas(page).locator('.svelte-flow__node', { hasText: 'HTTP Request' });
	await expect(added).toBeVisible();
	await added.dblclick();
	const input = page.getByTestId('node-view').locator('[data-node-view-column="in"]');
	await expect(input.getByTestId('node-view-expected-input')).toHaveText('What Prepare put out. This step has not run yet.');
	await expect(input.getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(input.locator('[data-schema-field="label"]')).toContainText('row 1');

	// An expression is worked out against those items too, before the step ran.
	const url = page.getByTestId('node-view').getByRole('textbox', { name: 'URL' });
	await url.fill('https://example.com/{{ $json.label }}');
	await expect(page.getByTestId('node-view').getByTestId('expression-result').locator('output')).toHaveText('https://example.com/row 1');
});
