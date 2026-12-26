import type { Locator, Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds } from '../helpers/seed';

// What the pointer can do on the canvas: a wire dropped on a node connects to
// it, an end of a wire moves to another node, and a right click opens the
// editor's own menu wherever it lands.

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

const node = (id: string, name: string, x: number, y: number, type = 'noOp') => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y }, parameters: {} });
const DOCUMENT = {
	schemaVersion: 1,
	name: 'Hands on',
	nodes: [node('start', 'Manual Trigger', 0, 0, 'manual'), node('first', 'First', 280, 0), node('second', 'Second', 560, 0), node('third', 'Third', 560, 220)],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'start', port: 'main' }, target: { nodeId: 'first', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'first', port: 'main' }, target: { nodeId: 'second', port: 'main' } }
	],
	settings: {}
};
const canvas = (page: Page) => page.getByTestId('workflow-canvas');
const node$ = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
const edges = (page: Page) => canvas(page).locator('.svelte-flow__edge');

async function centre(locator: Locator): Promise<{ x: number; y: number }> {
	const box = (await locator.boundingBox())!;
	return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}
async function drag(page: Page, from: { x: number; y: number }, to: { x: number; y: number }): Promise<void> {
	await page.mouse.move(from.x, from.y);
	await page.mouse.down();
	await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, { steps: 5 });
	await page.mouse.move(to.x, to.y, { steps: 5 });
	await page.mouse.up();
}
async function saved(page: Page, baseURL: string, id: string): Promise<string[]> {
	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	const { latestVersion } = await apiJson(baseURL, 'GET', `/workflows/${id}`);
	return latestVersion.document.connections.map((wire: any) => `${wire.source.nodeId}>${wire.target.nodeId}`);
}

test('a wire dropped on a node connects to it, and its end moves to another node', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(edges(page)).toHaveCount(2);

	// On the tile, nowhere near its port.
	await drag(page, await centre(node$(page, 'second').locator('.svelte-flow__handle-right')), await centre(node$(page, 'third').locator('.kf-node-tile')));
	await expect(edges(page)).toHaveCount(3);
	await expect(page.getByRole('dialog')).toHaveCount(0);
	expect(await saved(page, server.baseURL, workflow.id)).toEqual(['start>first', 'first>second', 'second>third']);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(edges(page)).toHaveCount(2);

	// The far end of first > second, taken by its grip and let go on Third.
	const wire = canvas(page).locator('.svelte-flow__edge[data-id="c2"]');
	const from = await centre(node$(page, 'first').locator('.svelte-flow__handle-right'));
	const to = await centre(node$(page, 'second').locator('.svelte-flow__handle-left'));
	await page.mouse.move((from.x + to.x) / 2 - 30, from.y);
	const grip = page.locator('[data-edge-grip="target"]');
	await expect(grip).toBeVisible();
	await drag(page, await centre(grip), await centre(node$(page, 'third').locator('.kf-node-tile')));
	await expect(edges(page)).toHaveCount(2);
	expect(await saved(page, server.baseURL, workflow.id)).toEqual(['start>first', 'first>third']);

	// Let go over nothing, it stays; undo takes the move back.
	await page.mouse.move(to.x, to.y + 60);
	await page.keyboard.press('ControlOrMeta+z');
	expect(await saved(page, server.baseURL, workflow.id)).toEqual(['start>first', 'first>second']);
	await page.mouse.move((from.x + to.x) / 2 - 30, from.y);
	await expect(grip).toBeVisible();
	await drag(page, await centre(grip), { x: to.x - 40, y: to.y - 160 });
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await expect(wire).toHaveCount(1);
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
});

test('a right click opens the editor’s menu on the canvas, a wire and a selection', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(edges(page)).toHaveCount(2);
	const nodes = canvas(page).locator('.svelte-flow__node');

	// The canvas: the step lands where the menu was asked for.
	const box = (await canvas(page).boundingBox())!;
	const spot = { x: 300, y: box.height - 140 };
	await canvas(page).click({ button: 'right', position: spot });
	const menu = page.getByRole('menu');
	await expect(menu).toHaveAccessibleName('Canvas actions');
	await expect(menu.getByRole('menuitem').first()).toBeFocused();
	await page.keyboard.press('Escape');
	await expect(menu).toHaveCount(0);
	await canvas(page).click({ button: 'right', position: spot });
	await menu.getByRole('menuitem', { name: 'Add a sticky note' }).click();
	await expect(nodes).toHaveCount(5);
	const note = (await page.getByTestId('sticky-note').boundingBox())!;
	expect(Math.abs(note.x - (box.x + spot.x))).toBeLessThan(60);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(nodes).toHaveCount(4);

	// A wire.
	const from = await centre(node$(page, 'start').locator('.svelte-flow__handle-right'));
	const to = await centre(node$(page, 'first').locator('.svelte-flow__handle-left'));
	await page.mouse.click((from.x + to.x) / 2 - 40, (from.y + to.y) / 2, { button: 'right' });
	await expect(menu).toHaveAccessibleName('Connection actions');
	await menu.getByRole('menuitem', { name: 'Delete this connection' }).click();
	await expect(edges(page)).toHaveCount(1);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(edges(page)).toHaveCount(2);

	// Everything: one menu for all of it, and no panel that speaks for one node.
	await canvas(page).click({ button: 'right', position: spot });
	await menu.getByRole('menuitem', { name: /Select all/ }).click();
	await expect(canvas(page).locator('.svelte-flow__node.selected')).toHaveCount(4);
	await expect(page.getByTestId('node-inspector')).toHaveCount(0);
	const middle = await centre(node$(page, 'first').locator('.kf-node-tile'));
	await page.mouse.click(middle.x, middle.y, { button: 'right' });
	await menu.getByRole('menuitem', { name: /Duplicate/ }).click();
	await expect(nodes).toHaveCount(8);
});

test('what is pasted lands in view', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, nodes: DOCUMENT.nodes.slice(0, 3) });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(edges(page)).toHaveCount(2);
	await canvas(page).click({ position: { x: 300, y: 60 } });
	await page.keyboard.press('ControlOrMeta+a');
	await page.keyboard.press('ControlOrMeta+c');
	await expect(page.getByTestId('canvas-notes')).toContainText('Copied 3 nodes.');
	await page.keyboard.press('ControlOrMeta+v');
	const pasted = canvas(page).locator('.svelte-flow__node.selected');
	await expect(pasted).toHaveCount(3);
	const view = (await canvas(page).boundingBox())!;
	for (const box of await pasted.locator('.kf-node-tile').evaluateAll((tiles) => tiles.map((tile) => tile.getBoundingClientRect().toJSON()))) {
		expect(box.left).toBeGreaterThanOrEqual(view.x);
		expect(box.right).toBeLessThanOrEqual(view.x + view.width);
	}
});

test('a wire dropped beside a tile’s own output connects to it all the same', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(edges(page)).toHaveCount(2);
	const own = await centre(node$(page, 'third').locator('.svelte-flow__handle-right'));
	await drag(page, await centre(node$(page, 'second').locator('.svelte-flow__handle-right')), { x: own.x - 12, y: own.y });
	await expect(edges(page)).toHaveCount(3);
	expect(await saved(page, server.baseURL, workflow.id)).toEqual(['start>first', 'first>second', 'second>third']);
});

test('the wires of a Switch stay on their own rules, and one undo takes the edit back', async ({ page, server }) => {
	const rule = (name: string) => ({ outputKey: name, conditions: { combinator: 'and', conditions: [{ leftValue: name, operator: { type: 'string', operation: 'equals' }, rightValue: name }] } });
	const out = (id: string, port: string, to: string) => ({ id, kind: 'main', source: { nodeId: 'route', port }, target: { nodeId: to, port: 'main' } });
	const workflow = await createWorkflow(server.baseURL, {
		...DOCUMENT,
		name: 'Three grades',
		nodes: [
			node('start', 'Manual Trigger', 0, 0, 'manual'),
			{ ...node('route', 'By grade', 240, 0, 'switch'), parameters: { rules: { values: [rule('gold'), rule('silver'), rule('bronze')] }, fallbackOutput: 'extra' } },
			node('a', 'Gold', 560, -240), node('b', 'Silver', 560, -80), node('c', 'Bronze', 560, 80), node('d', 'The rest', 560, 240)
		],
		connections: [{ ...DOCUMENT.connections[0], target: { nodeId: 'route', port: 'main' } }, out('w0', '0', 'a'), out('w1', '1', 'b'), out('w2', '2', 'c'), out('w3', '3', 'd')]
	});
	const routes = async () => {
		const { latestVersion } = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
		return latestVersion.document.connections.filter((wire: any) => wire.source.nodeId === 'route').map((wire: any) => `${wire.source.port}>${wire.target.nodeId}`);
	};
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(edges(page)).toHaveCount(5);
	await node$(page, 'route').locator('.kf-node-tile').click();
	const panel = page.getByRole('region', { name: 'By grade properties' });

	await panel.getByRole('button', { name: 'Remove Rule 1', exact: true }).click();
	await expect(edges(page)).toHaveCount(4);
	await expect(page.getByTestId('canvas-notes')).toContainText('Gold');
	await saved(page, server.baseURL, workflow.id);
	expect(await routes()).toEqual(['0>b', '1>c', '2>d']);

	await panel.getByRole('button', { name: 'Add Rule', exact: true }).click();
	await saved(page, server.baseURL, workflow.id);
	expect(await routes()).toEqual(['0>b', '1>c', '3>d']);

	await page.getByTestId('undo-toolbar').click();
	await expect(panel.getByRole('button', { name: /^Remove Rule \d$/ })).toHaveCount(2);
	await page.getByTestId('undo-toolbar').click();
	await expect(edges(page)).toHaveCount(5);
	await saved(page, server.baseURL, workflow.id);
	expect(await routes()).toEqual(['0>a', '1>b', '2>c', '3>d']);
});

test('Ctrl+S while a note is written saves the note, and what is typed counts as a change', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, nodes: [...DOCUMENT.nodes, { ...node('note', 'Note', 0, 200, 'stickyNote'), parameters: { content: 'Old', width: 240, height: 120 } }] });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node$(page, 'note').getByTestId('sticky-note').dblclick();
	const field = page.getByTestId('sticky-note-field');
	await expect(field).toBeFocused();
	await page.keyboard.type(' and new');
	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
	await expect(field).toHaveValue('Old and new');
	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	await expect(field).toHaveCount(0);
	await expect(node$(page, 'note')).toBeFocused();
	const { latestVersion } = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
	expect(latestVersion.document.nodes.find((entry: any) => entry.id === 'note').parameters.content).toBe('Old and new');
});

test('a double click on Execute starts one run and leaves it running, and a stop that fails says so', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, name: 'Slow', nodes: DOCUMENT.nodes.slice(0, 3).map((entry) => (entry.id === 'first' ? { ...node('first', 'First', 280, 0, 'wait'), parameters: { resume: 'timeInterval', amount: 120, unit: 'seconds' } } : entry)) });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const button = page.getByTestId('canvas-execute');
	await button.dblclick();
	await expect(button).toHaveText('Stop run');
	await expect.poll(async () => (await listExecutionIds(server.baseURL, workflow.id)).length).toBe(1);
	const [id] = await listExecutionIds(server.baseURL, workflow.id);
	await page.waitForTimeout(700);
	expect((await apiJson(server.baseURL, 'GET', `/executions/${id}`)).status).not.toMatch(/cancel/);
	await button.click();
	await expect(button).toHaveText('Execute workflow');
	// A press that was on its way to Stop starts nothing.
	await button.click();
	await page.waitForTimeout(600);
	expect(await listExecutionIds(server.baseURL, workflow.id)).toHaveLength(1);

	// Stopped before the server has named the run, and the cancel fails.
	await page.route('**/api/v1/workflows/*/run*', async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 900));
		await route.continue();
	});
	await page.route('**/api/v1/executions/*/cancel', (route) => route.fulfill({ status: 500, contentType: 'application/problem+json', body: JSON.stringify({ status: 500, title: 'Internal Server Error', detail: 'no luck' }) }));
	await button.click();
	await expect(button).toHaveText('Stop run');
	await button.click();
	await expect(button).toHaveText('Stopping…');
	await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'no luck' })).toBeVisible();
	await expect(button).toHaveText('Stop run');
	await page.unrouteAll({ behavior: 'ignoreErrors' });
	await button.click();
	await expect(button).toHaveText('Execute workflow');
});

test('the last step keeps its + in sight beside the panel it opens', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		...DOCUMENT,
		name: 'Last step',
		nodes: DOCUMENT.nodes.filter((item) => item.id !== 'third').concat(node('last', 'The last step', 840, 0)),
		connections: [...DOCUMENT.connections, { id: 'c3', kind: 'main', source: { nodeId: 'second', port: 'main' }, target: { nodeId: 'last', port: 'main' } }]
	});
	for (const width of [1280, 1040]) {
		await page.setViewportSize({ width, height: 800 });
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await node$(page, 'last').locator('.kf-node-tile').click();
		await expect(page.getByRole('region', { name: 'The last step properties' })).toBeVisible();
		// A click that something covers fails, so this is what a hand does.
		await node$(page, 'last').locator('[data-add-step="last"]').click({ timeout: 5_000 });
		await expect(page.getByTestId('node-picker')).toBeVisible();
		await page.keyboard.press('Escape');
	}
});

test('arrow keys move the steps in a selection box for good, and an emptied name keeps the old one', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const second = (await node$(page, 'second').boundingBox())!;
	const third = (await node$(page, 'third').boundingBox())!;
	await page.keyboard.down('Shift');
	await drag(page, { x: second.x - 20, y: second.y - 20 }, { x: third.x + third.width + 40, y: third.y + third.height + 10 });
	await page.keyboard.up('Shift');
	await expect(page.locator('.svelte-flow__selection-wrapper')).toBeFocused();
	for (let press = 0; press < 3; press += 1) await page.keyboard.press('ArrowDown');
	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	const stored = async () => (await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`)).latestVersion.document.nodes;
	const at = (nodes: any[], id: string) => nodes.find((step) => step.id === id).position;
	const moved = await stored();
	expect(at(moved, 'second').y).toBeGreaterThan(0);
	expect(at(moved, 'third').y - at(moved, 'second').y).toBe(220);
	expect(at(moved, 'first')).toEqual({ x: 280, y: 0 });

	await page.keyboard.press('Escape');
	await node$(page, 'first').click();
	await page.keyboard.press('F2');
	await page.locator('#node-rename-input').fill('  ');
	await page.keyboard.press('Enter');
	await expect(page.locator('#node-rename-input')).toHaveCount(0);
	await expect(node$(page, 'first')).toContainText('First');
	const title = page.getByRole('region', { name: 'First properties' }).getByLabel('Node name');
	await title.fill('');
	await title.press('Enter');
	await expect(title).toHaveValue('First');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
});

test('in a narrow window a step is moved without its panel covering the canvas', async ({ page, server }) => {
	await page.setViewportSize({ width: 900, height: 800 });
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const from = await centre(node$(page, 'third').locator('.kf-node-tile'));
	await drag(page, from, { x: from.x, y: from.y + 80 });
	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await saved(page, server.baseURL, workflow.id);
	const stored = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
	expect(stored.latestVersion.document.nodes.find((step: any) => step.id === 'third').position.y).toBeGreaterThan(220);

	// A click whose pointer slips a little is still a click.
	const tile = await centre(node$(page, 'third').locator('.kf-node-tile'));
	await page.mouse.move(tile.x, tile.y);
	await page.mouse.down();
	await page.mouse.move(tile.x + 2, tile.y + 2);
	await page.mouse.move(tile.x + 3, tile.y + 2);
	await page.mouse.up();
	await expect(page.getByRole('dialog', { name: 'Third properties' })).toBeVisible();
});
