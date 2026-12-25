import type { Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// Every step can be reached and read: by Tab on a workflow far larger than the
// window, on a phone where a step's toolbar is wider than the room beside it,
// and at a node with more outputs than an ordinary tile has room for.

const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({
	id,
	name,
	type: `kilasflow.${type}`,
	typeVersion: 1,
	position: { x, y },
	parameters
});
const wire = (source: string, port: string, target: string, input = 'main') => ({ id: `${source}-${port}-${target}`, kind: 'main', source: { nodeId: source, port }, target: { nodeId: target, port: input } });
const flow = (name: string, nodes: unknown[], connections: unknown[]) => ({ schemaVersion: 1, name, nodes, connections, settings: {} });
const canvas = (page: Page) => page.getByTestId('workflow-canvas');
const tile = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

async function open(page: Page, baseURL: string, document: Record<string, unknown>): Promise<string> {
	const { id } = await createWorkflow(baseURL, document as never);
	await page.goto(`${baseURL}/app/workflows/${id}`);
	await expect(canvas(page).locator('.svelte-flow__node').first()).toBeVisible();
	return id;
}

const LARGE = 150;
/** Rows of fifteen, saved in an order that has nothing to do with the flow. */
function large() {
	const nodes = Array.from({ length: LARGE }, (_, i) => (i === 0 ? node('n0', 'Manual Trigger', 'manual', 0, 0) : node(`n${i}`, `Step ${i}`, 'noOp', (i % 15) * 200, Math.floor(i / 15) * 200)));
	const mixed = nodes.map((_, i) => nodes[(i * 67) % LARGE]);
	return flow('Large', mixed, Array.from({ length: LARGE - 1 }, (_, i) => wire(`n${i}`, 'main', `n${i + 1}`)));
}

/** What has the focus: a node, a connection or something else; and whether a node that has it is all in view, off the minimap. */
const focused = (page: Page) =>
	page.evaluate(() => {
		const element = document.activeElement as HTMLElement | null;
		const area = document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect();
		const map = document.querySelector('.svelte-flow__minimap')?.getBoundingClientRect();
		const box = element?.getBoundingClientRect();
		const isNode = element?.matches('.svelte-flow__node') ?? false;
		return {
			kind: isNode ? 'node' : element?.matches('.svelte-flow__edge') ? 'edge' : element?.closest('.svelte-flow__node') ? 'button' : 'other',
			id: element?.dataset?.id ?? '',
			inView: Boolean(box && box.left >= area.left && box.right <= area.right && box.top >= area.top && box.bottom <= area.bottom && !(map && box.right > map.left && box.bottom > map.top))
		};
	});

test('Tab goes through every step of a large workflow in the order of the flow, and out of the canvas again', async ({ page, server }) => {
	await open(page, server.baseURL, large());
	await expect(canvas(page).locator('.svelte-flow__node')).toHaveCount(LARGE);
	// At normal size only some of them are drawn.
	await page.keyboard.press('0');
	await expect.poll(() => canvas(page).locator('.svelte-flow__node').count()).toBeLessThan(LARGE);

	// From the control before the canvas, whatever was in view.
	await page.getByRole('switch', { name: 'Workflow active' }).focus();
	const nodes: string[] = [];
	const edges = new Set<string>();
	await page.keyboard.press('Tab');
	await expect(tile(page, 'n0')).toBeFocused();
	for (let stops = 0; stops < 3 * LARGE; stops += 1) {
		// A step that is drawn for it takes the focus a moment later.
		await page.waitForFunction(() => document.activeElement !== document.body);
		const now = await focused(page);
		if (now.kind === 'node') nodes.push(now.id);
		// The view follows, and is there once its pan has ended.
		if (now.kind === 'node') await expect.poll(async () => (await focused(page)).inView, `${now.id} in sight`).toBe(true);
		if (now.kind === 'edge') edges.add(now.id);
		if (now.kind === 'other') break;
		await page.keyboard.press('Tab');
	}
	expect(nodes).toEqual(Array.from({ length: LARGE }, (_, i) => `n${i}`));
	expect(edges.size).toBe(LARGE - 1);
	// It left the canvas for what comes after it, with no picker opened.
	expect((await focused(page)).kind).toBe('other');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);

	// And back in, from the end.
	await page.keyboard.press('Shift+Tab');
	await expect(tile(page, `n${LARGE - 1}`).getByRole('button', { name: /^Add a step after/ })).toBeFocused();
	await page.keyboard.press('Shift+Tab');
	await expect(tile(page, `n${LARGE - 1}`)).toBeFocused();
	// Home and End are the short way.
	await page.keyboard.press('Home');
	await expect(tile(page, 'n0')).toBeFocused();
	await expect.poll(async () => (await focused(page)).inView).toBe(true);
	await page.keyboard.press('Shift+Tab');
	await expect(page.getByRole('switch', { name: 'Workflow active' })).toBeFocused();
	await page.keyboard.press('End');
	await expect(tile(page, `n${LARGE - 1}`)).toBeFocused();
	await expect.poll(async () => (await focused(page)).inView).toBe(true);
});

test('Tab pressed faster than the canvas draws loses no step', async ({ page, server }) => {
	await open(page, server.baseURL, large());
	await page.keyboard.press('0');
	await expect.poll(() => canvas(page).locator('.svelte-flow__node').count()).toBeLessThan(LARGE);
	await page.keyboard.press('Home');
	await expect(tile(page, 'n0')).toBeFocused();
	// Thirty key presses in one go: fifteen steps and the connections between them.
	await page.evaluate(() => {
		for (let i = 0; i < 30; i += 1) (document.activeElement ?? document.body).dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
	});
	await expect(tile(page, 'n15')).toBeFocused();
});

test('Home pressed while the canvas zooms ends on the first step, in sight', async ({ page, server }) => {
	await open(page, server.baseURL, large());
	await page.evaluate(() => {
		for (const key of ['0', 'Home']) (document.activeElement ?? document.body).dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
	});
	await expect.poll(() => canvas(page).locator('.svelte-flow__node').count()).toBeLessThan(LARGE);
	// Longer than the zoom would have taken.
	await page.waitForTimeout(600);
	await expect(tile(page, 'n0')).toBeFocused();
	expect((await focused(page)).inView).toBe(true);
});

test('a pan that the wheel cuts short does not bring the focus back later', async ({ page, server }) => {
	const ids = Array.from({ length: 20 }, (_, i) => `s${i}`);
	await open(page, server.baseURL, flow('Row', ids.map((id, i) => node(id, i ? `Step ${i}` : 'Manual Trigger', i ? 'noOp' : 'manual', i * 200, 0)), ids.slice(1).map((id, i) => wire(ids[i]!, 'main', id))));
	await page.keyboard.press('0');
	await page.keyboard.press('Home');
	await expect(tile(page, 's0')).toBeFocused();
	const area = (await canvas(page).boundingBox())!;
	await page.mouse.move(area.x + area.width / 2, area.y + area.height * 0.7);
	// Far enough that some of these steps are out of sight and the view pans to them.
	for (let i = 0; i < 16; i += 1) {
		await page.keyboard.press('Tab');
		await page.mouse.wheel(0, 3);
	}
	await page.waitForFunction(() => document.activeElement !== document.body);
	const came = await page.evaluate(async () => {
		// The longest a walk may still wait for its pan, and then the focus is let go.
		await new Promise((done) => setTimeout(done, 700));
		(document.activeElement as HTMLElement).blur();
		for (let i = 0; i < 40; i += 1) await new Promise(requestAnimationFrame);
		return document.activeElement === document.body;
	});
	expect(came, 'the focus stays where the person left it').toBe(true);
});

test('Shift+Tab leaves a selected step, and comes back to it from its panel', async ({ page, server }) => {
	await open(page, server.baseURL, flow('Three', [node('a', 'Manual Trigger', 'manual', 0, 0), node('b', 'Second', 'noOp', 200, 0), node('c', 'Third', 'noOp', 400, 0)], [wire('a', 'main', 'b'), wire('b', 'main', 'c')]));
	await tile(page, 'b').focus();
	await page.keyboard.press('Space');
	await expect(tile(page, 'b')).toHaveClass(/selected/);
	await page.keyboard.press('Shift+Tab');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await expect(canvas(page).locator('.svelte-flow__edge[data-id="a-main-b"]')).toBeFocused();

	// The buttons of a selected connection come right after it.
	await page.keyboard.press('Space');
	const insert = page.getByRole('button', { name: 'Insert a step into this connection' });
	await expect(insert).toBeVisible();
	await page.keyboard.press('Tab');
	await expect(insert).toBeFocused();
});

for (const width of [360, 390]) {
	test(`on a phone ${width} px wide the toolbar of a step is whole`, async ({ page, server }) => {
		await page.setViewportSize({ width, height: 800 });
		const ids = ['start', 'shape', 'check', 'push'];
		await open(
			page,
			server.baseURL,
			flow(
				'Orders',
				[node('start', 'Manual Trigger', 'manual', 0, 0), node('shape', 'Shape order', 'set', 152, 0, { assignments: { v: 'x' } }), node('check', 'Check', 'noOp', 304, 0), node('push', 'Push to ledger', 'noOp', 456, 0)],
				[wire('start', 'main', 'shape'), wire('shape', 'main', 'check'), wire('check', 'main', 'push')]
			)
		);
		const area = (await canvas(page).boundingBox())!;
		// The + of the last step is not cut either.
		await expect
			.poll(async () => {
				const plus = (await tile(page, 'push').locator('[data-add-step]').boundingBox())!;
				return plus.x + plus.width;
			})
			.toBeLessThanOrEqual(area.x + area.width);
		for (const id of ids) {
			await tile(page, id).click();
			await page.getByRole('dialog').getByRole('button', { name: /close/i }).first().click();
			const toolbar = page.getByTestId('node-toolbar');
			await expect(toolbar).toHaveCount(1);
			await expect
				.poll(async () => {
					const box = (await toolbar.boundingBox())!;
					return box.x >= area.x && box.x + box.width <= area.x + area.width && box.y >= area.y;
				}, `toolbar of ${id}`)
				.toBe(true);
		}
	});
}

const TOPICS = ['New order', 'Refund request', 'Address change', 'Late delivery', 'Invoice copy', 'Bulk quote', 'Complaint', 'Everything else'];
function fan(count: number) {
	const rules = TOPICS.slice(0, count).map((outputKey, i) => ({ outputKey, conditions: [{ field: 'topic', operator: 'equals', value: `t${i}` }] }));
	const taken = TOPICS.slice(0, count).map((name, i) => ({ name, i })).filter(({ i }) => i % 3 !== 2);
	return flow(
		`Sort ${count}`,
		[node('start', 'Manual Trigger', 'manual', 0, 0), node('switch', 'Sort by topic', 'switch', 200, 0, { rules }), ...taken.map(({ name, i }) => node(`s${i}`, name, 'noOp', 460, (i - (count - 1) / 2) * 110))],
		[wire('start', 'main', 'switch'), ...taken.map(({ i }) => wire('switch', String(i), `s${i}`))]
	);
}

/** Every pair of names, + buttons and ports of the Switch that lie over each other, and what is cut or past the tile. */
const collisions = (page: Page, scope: string) =>
	page.locator(`${scope} .svelte-flow__node[data-id="switch"]`).evaluate((element) => {
		const parts = [...element.querySelectorAll('[data-output-label], [data-add-step], .svelte-flow__handle-right')].map((part) => ({ what: part.textContent?.trim() || part.className.toString().slice(0, 30), box: part.getBoundingClientRect() }));
		const own = element.querySelector('.kf-node-tile')!.getBoundingClientRect();
		const found: string[] = [];
		parts.forEach((a, i) => {
			if (a.box.top + a.box.height / 2 < own.top || a.box.top + a.box.height / 2 > own.bottom) found.push(`${a.what} past the tile`);
			for (const b of parts.slice(i + 1)) {
				const over = Math.min(a.box.right, b.box.right) - Math.max(a.box.left, b.box.left) > 0.5 && Math.min(a.box.bottom, b.box.bottom) - Math.max(a.box.top, b.box.top) > 0.5;
				if (over) found.push(`${a.what} over ${b.what}`);
			}
		});
		return { parts: parts.length, found };
	});

for (const count of [4, 8]) {
	test(`a Switch with ${count} outputs gives each a row, in the editor and in the replay`, async ({ page, server }) => {
		const id = await open(page, server.baseURL, fan(count));
		const free = TOPICS.slice(0, count).filter((_, i) => i % 3 === 2).length;
		await expect(tile(page, 'switch').locator('[data-add-step]')).toHaveCount(free);
		expect(await collisions(page, '[data-testid="workflow-canvas"]')).toEqual({ parts: 2 * count + free, found: [] });

		// Its middle stays in line with the step before it, at the place it was saved.
		const middle = async (node: string) => {
			const box = (await tile(page, node).locator('.kf-node-tile').boundingBox())!;
			return box.y + box.height / 2;
		};
		expect(Math.abs((await middle('start')) - (await middle('switch')))).toBeLessThan(1);

		// The + of a free output adds the step to that output.
		await tile(page, 'switch').locator('[data-add-step]').first().click();
		await page.keyboard.type('no operation');
		await page.keyboard.press('Enter');
		await expect(canvas(page).locator('.svelte-flow__edge')).toHaveCount(count - free + 2);
		await expect(tile(page, 'switch').locator('[data-add-step]')).toHaveCount(free - 1);

		// Tidy up knows how tall it is, and leaves the wire into it straight.
		await page.keyboard.press('Escape');
		await page.getByTestId('tidy-up').click();
		await expect
			.poll(() =>
				canvas(page)
					.locator('.kf-node-tile')
					.evaluateAll((tiles) => {
						const boxes = tiles.map((element) => element.getBoundingClientRect());
						return boxes.some((a, i) => boxes.slice(i + 1).some((b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom));
					})
			)
			.toBe(false);
		await expect.poll(async () => Math.abs((await middle('start')) - (await middle('switch')))).toBeLessThan(1.5);
		// And keeps the branches in the order of the outputs, so no wire crosses another.
		expect(await middle('s0')).toBeLessThan(await middle('s1'));
		expect(await middle('s1')).toBeLessThan(await middle('s3'));
		await page.keyboard.press('ControlOrMeta+s');
		await expect(page.getByTestId('toolbar-save')).toBeDisabled();
		// What is saved is a place on the canvas like any other's, in line with the trigger's.
		const saved = (await apiJson(server.baseURL, 'GET', `/workflows/${id}`)).latestVersion.document.nodes as { id: string; position: { y: number } }[];
		const y = (node: string) => saved.find((entry) => entry.id === node)!.position.y;
		expect(Math.abs(y('start') - y('switch'))).toBeLessThanOrEqual(1);

		const execution = await runWorkflow(server.baseURL, id);
		await waitForExecution(server.baseURL, execution);
		await page.goto(`${server.baseURL}/executions/${execution}`);
		await expect(page.getByTestId('execution-canvas').locator('.svelte-flow__node[data-id="switch"]')).toBeVisible();
		expect(await collisions(page, '[data-testid="execution-canvas"]')).toEqual({ parts: 2 * count, found: [] });
	});
}
