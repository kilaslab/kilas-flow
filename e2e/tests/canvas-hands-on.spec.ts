import type { Locator, Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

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
