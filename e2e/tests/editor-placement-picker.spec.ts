import { execFile } from 'node:child_process';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';

// How a node is added, placed, connected and deleted from the keyboard
// (FEAT-w7n7x6), and how the picker finds one (FEAT-4bjfny).
//
// Standalone rather than a case of attachment-slot-picker.spec.ts, the closest
// spec: that one seeds an Agent and proves the "+" under an attachment slot,
// and these flows need a plain chain, an empty canvas and the keyboard.

const CHAIN_DOCUMENT = {
	schemaVersion: 1,
	name: 'Placement Chain',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: 160, y: 0 } },
		{ id: 'http', name: 'HTTP Request', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 320, y: 0 } }
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'wait', port: 'main' }, target: { nodeId: 'http', port: 'main' } }
	],
	settings: {}
};

const CANVAS = '[data-testid="workflow-canvas"]';

function tile(page: Page, name: string): Locator {
	// A node's accessible name is its name, then ": " and its issue when it has
	// one: the HTTP Request seeded here has no URL, and says so.
	return page.locator(`${CANVAS} .svelte-flow__node:is([aria-label="${name}"], [aria-label^="${name}: "])`);
}

function wire(page: Page, from: string, to: string): Locator {
	return page.locator(`${CANVAS} .svelte-flow__edge[aria-label="${from} main to ${to} main"]`);
}

async function openChain(page: Page, baseURL: string): Promise<void> {
	const workflow = await createWorkflow(baseURL, CHAIN_DOCUMENT);
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(tile(page, 'HTTP Request')).toBeVisible();
}

/** Adds a node through the open picker with the keyboard only. */
async function pick(page: Page, query: string): Promise<void> {
	const search = page.locator('#node-picker-search');
	await expect(search).toBeFocused();
	await page.keyboard.type(query);
	await page.keyboard.press('Enter');
	await expect(page.getByRole('dialog')).toBeHidden();
}

test('Tab with a node selected adds the next step connected, selected, and in view beside the inspector', async ({ page, server }) => {
	await openChain(page, server.baseURL);

	await tile(page, 'HTTP Request').click();
	await page.keyboard.press('Tab');
	await pick(page, 'Limit');

	// Connected to the node that was selected, and placed after it.
	const limit = tile(page, 'Limit');
	await expect(limit).toBeVisible();
	await expect(wire(page, 'HTTP Request', 'Limit')).toHaveCount(1);
	// Polled: the canvas pans to reveal the new node, and two boxes read either
	// side of a frame of that pan are not in the same place (the gap came out
	// 11 px negative on a CI runner).
	await expect
		.poll(async () => {
			const source = (await tile(page, 'HTTP Request').boundingBox())!;
			const added = (await limit.boundingBox())!;
			return added.x - (source.x + source.width);
		}, { message: 'the new step sits to the right of its source' })
		.toBeGreaterThan(0);

	// The new node is the selection, and the inspector is its inspector.
	await expect(limit).toHaveClass(/selected/);
	await expect(tile(page, 'HTTP Request')).not.toHaveClass(/selected/);
	await expect(page.locator('aside').getByText('kilasflow.limit')).toBeVisible();

	// And it is on the canvas beside the panel, not under it.
	await expect
		.poll(async () => {
			const canvas = (await page.locator(CANVAS).boundingBox())!;
			const box = (await limit.boundingBox())!;
			return box.x >= canvas.x && box.x + box.width <= canvas.x + canvas.width && box.y >= canvas.y && box.y + box.height <= canvas.y + canvas.height;
		})
		.toBe(true);
});

test('nodes added with nothing selected land in free spots, not on top of each other', async ({ page, server }) => {
	await openChain(page, server.baseURL);

	// Nothing is selected on a freshly opened workflow; focus the canvas so the
	// keymap is the editor's.
	await page.locator(CANVAS).focus();
	await page.keyboard.press('Tab');
	await pick(page, 'No Operation');
	await page.keyboard.press('Escape');
	await page.locator(`${CANVAS} .svelte-flow__pane`).click({ position: { x: 8, y: 8 } });
	await page.locator(CANVAS).focus();
	await page.keyboard.press('Tab');
	await pick(page, 'No Operation');

	const first = tile(page, 'No Operation');
	const second = tile(page, 'No Operation1');
	await expect(first).toBeVisible();
	await expect(second).toBeVisible();
	// Neither is wired to anything: there was no selection to continue.
	await expect(page.locator(`${CANVAS} .svelte-flow__edge`)).toHaveCount(2);

	// All in one look: the view may still be on its way to the step just added.
	const boxes = await Promise.all(
		['Manual Trigger', 'Wait', 'HTTP Request', 'No Operation', 'No Operation1'].map(async (name) => ({ name, id: await tile(page, name).evaluate((element) => (element as HTMLElement).dataset.id!) }))
	).then((tiles) =>
		page.evaluate(
			(wanted) =>
				wanted.map(({ name, id }) => {
					const { x, y, width, height } = document.querySelector(`.svelte-flow__node[data-id="${id}"]`)!.getBoundingClientRect();
					return { name, box: { x, y, width, height } };
				}),
			tiles
		)
	);
	for (const [index, left] of boxes.entries()) {
		for (const right of boxes.slice(index + 1)) {
			const apart =
				left.box.x + left.box.width <= right.box.x ||
				right.box.x + right.box.width <= left.box.x ||
				left.box.y + left.box.height <= right.box.y ||
				right.box.y + right.box.height <= left.box.y;
			expect(apart, `${left.name} and ${right.name} do not overlap`).toBe(true);
		}
	}
});

test('deleting the middle of a chain joins its neighbours, and one undo brings the node and its wires back', async ({ page, server }) => {
	await openChain(page, server.baseURL);

	await tile(page, 'Wait').click();
	await page.keyboard.press('Delete');

	await expect(tile(page, 'Wait')).toHaveCount(0);
	await expect(wire(page, 'Manual Trigger', 'HTTP Request')).toHaveCount(1);
	await expect(page.getByText('Reconnected Manual Trigger to HTTP Request.')).toBeVisible();

	// One step back: the node, both of its wires, and no bridge left behind.
	await page.locator(CANVAS).focus();
	await page.keyboard.press('ControlOrMeta+z');
	await expect(tile(page, 'Wait')).toBeVisible();
	await expect(wire(page, 'Manual Trigger', 'Wait')).toHaveCount(1);
	await expect(wire(page, 'Wait', 'HTTP Request')).toHaveCount(1);
	await expect(wire(page, 'Manual Trigger', 'HTTP Request')).toHaveCount(0);
});

test('the trigger list is one group led by Manual Trigger, and Escape hands focus back', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Empty For Triggers', nodes: [], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	const first = page.getByRole('button', { name: 'Add first workflow step' });
	await first.click();

	const picker = page.getByRole('dialog');
	await expect(picker.locator('#node-picker-search')).toBeFocused();
	await expect(picker.locator('h3')).toHaveText(['Triggers']);
	const options = picker.getByRole('option');
	await expect(options.first()).toContainText('Manual Trigger');
	await expect(options.first()).toHaveAttribute('aria-selected', 'true');
	await expect(options.filter({ hasText: 'Error Trigger' })).toHaveCount(1);

	await page.keyboard.press('Escape');
	await expect(picker).toBeHidden();
	await expect(first).toBeFocused();
});

test('the picker finds a node by the name n8n gives it, and offers HTTP Request when nothing matches', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('Picker Aliases'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await tile(page, 'Manual Trigger').click();
	await page.keyboard.press('Tab');

	const picker = page.getByRole('dialog');
	const search = picker.locator('#node-picker-search');
	const options = picker.getByRole('option');
	await expect(search).toBeFocused();

	for (const [query, node] of [
		['edit fields', 'Set'],
		['delay', 'Wait'],
		['dedupe', 'Remove Duplicates'],
		['javascript', 'Code (JavaScript)'],
		['email', 'Gmail'],
		['csv', 'Convert to File']
	]) {
		await search.fill(query);
		await expect(options.filter({ hasText: node }).first(), `"${query}" finds ${node}`).toBeVisible();
	}

	// The row says which name it was found under.
	await search.fill('edit fields');
	await expect(options.first()).toContainText('Set');
	await expect(options.first()).toContainText('Matches “edit fields”');

	// "date" used to list MySQL and PostgreSQL, through "updates" in their descriptions.
	await search.fill('date');
	await expect(options.first()).toContainText('Date & Time');
	await expect(options.filter({ hasText: 'MySQL' })).toHaveCount(0);

	// The arrows move the highlight and the search box keeps the caret.
	await search.fill('code');
	await expect(options.first()).toHaveAttribute('aria-selected', 'true');
	await page.keyboard.press('ArrowDown');
	await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
	await expect(search).toBeFocused();

	// Nothing matches: one row, HTTP Request, and Enter adds it wired to the trigger.
	await search.fill('no such service');
	await expect(picker.getByText('No node matches “no such service”.')).toBeVisible();
	await expect(options).toHaveCount(1);
	await expect(options.first()).toContainText('Use HTTP Request');
	await page.keyboard.press('Enter');
	await expect(picker).toBeHidden();
	await expect(tile(page, 'HTTP Request')).toHaveClass(/selected/);
	await expect(wire(page, 'Manual Trigger', 'HTTP Request')).toHaveCount(1);
});

test('the API and the CLI serve the same aliases the picker searches', async ({ server }) => {
	type Served = { type: string; codex?: { aliases?: string[] } };
	const body = (await (await fetch(`${server.baseURL}/api/v1/node-types`)).json()) as Served[] | Record<string, Served[]>;
	const definitions = Array.isArray(body) ? body : (Object.values(body).find((value) => Array.isArray(value)) ?? []);
	const served = definitions.find((definition) => definition.type === 'kilasflow.set')?.codex?.aliases ?? [];
	expect(served).toContain('edit fields');

	const binary = join(resolve(dirname(fileURLToPath(import.meta.url)), '..', '..'), 'bin', 'kilasflow');
	const { stdout } = await promisify(execFile)(binary, ['node', 'describe', 'kilasflow.set', '-json'], { env: { ...process.env, KILASFLOW_URL: server.baseURL } });
	expect(stdout).toContain('"edit fields"');
	for (const alias of served) expect(stdout, `the CLI prints ${alias}`).toContain(JSON.stringify(alias));
});

test('picker rows are 40 px, the keyboard row carries the selection rule, and a group keeps its heading in view', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('Picker Rows'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await tile(page, 'Manual Trigger').click();
	await page.keyboard.press('Tab');

	const picker = page.getByRole('dialog');
	const options = picker.getByRole('option');
	await expect(options.first()).toHaveAttribute('aria-selected', 'true');

	// FEAT-ys734v: 40 px rows; the active row is marked by an inset rule, an
	// idle row has none.
	const height = await options.first().evaluate((element) => element.getBoundingClientRect().height);
	expect(height).toBeGreaterThanOrEqual(40);
	const shadow = (index: number) => options.nth(index).evaluate((element) => getComputedStyle(element).boxShadow);
	expect(await shadow(0)).toContain('inset');
	expect(await shadow(1)).not.toContain('inset');
	await page.keyboard.press('ArrowDown');
	await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
	expect(await shadow(1)).toContain('inset');

	// Scrolled into a long list, the group in view keeps its heading at the top.
	const list = picker.getByRole('listbox');
	await list.evaluate((element) => element.scrollBy(0, 400));
	const pinned = await list.evaluate((element) => {
		const top = element.getBoundingClientRect().top;
		// Flush with the top of the list, so no row shows above its heading
		// (the list's own padding used to leave a 4 px strip of rows there).
		return [...element.querySelectorAll('h3')].some((heading) => Math.abs(heading.getBoundingClientRect().top - top) < 1);
	});
	expect(pinned).toBe(true);
});

test('every port is one colour whatever the node, while the glyphs say what each node does', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Neutral Chrome',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'if', name: 'Check', type: 'kilasflow.if', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} },
			{ id: 'set', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: { x: 480, y: 0 }, parameters: {} }
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'if', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'if', port: 'true' }, target: { nodeId: 'set', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const nodes = page.locator('[data-testid="workflow-canvas"] .svelte-flow__node');
	await expect(nodes).toHaveCount(3);

	const ports = await nodes.locator('.kf-port').evaluateAll((elements) => [...new Set(elements.map((element) => getComputedStyle(element).borderTopColor))]);
	expect(ports).toHaveLength(1);
	// IF draws in the flow family and Set in the data family, so the glyphs differ
	// while the chrome does not.
	const glyph = (id: string) => page.locator(`.svelte-flow__node[data-id="${id}"] svg[style*="--node-accent"]`).first().evaluate((element) => getComputedStyle(element).color);
	expect(await glyph('if')).not.toBe(await glyph('set'));
});
