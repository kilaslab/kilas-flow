import type { Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// Undo, redo and Tidy up of 300 steps used to stop the page for a quarter of a
// second: every step that had moved was drawn anew, in view or not, and
// measured again. The test counts tiles instead of milliseconds, so a slow
// machine can't fail it.

const STEPS = 300;
const chain = () => {
	const id = (index: number) => `n${index}`;
	return {
		schemaVersion: 1,
		name: 'Three hundred steps',
		nodes: Array.from({ length: STEPS }, (_, index) => ({
			id: id(index),
			name: index === 0 ? 'Manual Trigger' : `Step ${index}`,
			type: index === 0 ? 'kilasflow.manual' : 'kilasflow.noOp',
			typeVersion: 1,
			position: { x: (index % 20) * 200, y: Math.floor(index / 20) * 180 },
			parameters: {}
		})),
		connections: Array.from({ length: STEPS - 1 }, (_, index) => ({ id: `c${index}`, kind: 'main', source: { nodeId: id(index), port: 'main' }, target: { nodeId: id(index + 1), port: 'main' } })),
		settings: {}
	};
};

const tiles = (page: Page) => page.getByTestId('workflow-canvas').locator('.svelte-flow__node');
const place = (page: Page, id: string) => tiles(page).and(page.locator(`[data-id="${id}"]`)).evaluate((tile) => (tile as HTMLElement).style.transform);

/** How many tiles are put on the page from here on, whether they stay or not. */
async function countNewTiles(page: Page): Promise<() => Promise<number>> {
	await page.evaluate(() => {
		const layer = document.querySelector('.svelte-flow__nodes')!;
		const seen = { count: 0 };
		(window as unknown as { newTiles: typeof seen }).newTiles = seen;
		new MutationObserver((changes) => {
			for (const change of changes) for (const node of change.addedNodes) if (node instanceof HTMLElement && node.matches('.svelte-flow__node')) seen.count += 1;
		}).observe(layer, { childList: true });
	});
	return () =>
		page.evaluate(() => {
			const { newTiles } = window as unknown as { newTiles: { count: number } };
			const { count } = newTiles;
			newTiles.count = 0;
			return count;
		});
}

test('300 moved steps are undone and redone without drawing the ones out of view, and Tidy up is one step back', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, chain());
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(tiles(page).first()).toBeVisible();
	const undo = page.getByTestId('undo-toolbar');
	const redo = page.getByTestId('redo-toolbar');
	const save = page.getByTestId('toolbar-save');

	// Close enough that most of the workflow is out of view.
	await expect(async () => {
		await page.getByTestId('zoom-in').click();
		expect(await tiles(page).count()).toBeLessThan(STEPS / 2);
	}).toPass();
	const id = await page.evaluate(() => {
		const area = document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect();
		const away = (tile: Element) => {
			const box = tile.getBoundingClientRect();
			return Math.hypot(box.x + box.width / 2 - area.x - area.width / 2, box.y + box.height / 2 - area.y - area.height / 2);
		};
		return [...document.querySelectorAll<HTMLElement>('.svelte-flow__node')].sort((left, right) => away(left) - away(right))[0].dataset.id!;
	});
	const tile = tiles(page).and(page.locator(`[data-id="${id}"]`));

	// Every step at once, a little to the right.
	await tile.click();
	await page.keyboard.press('ControlOrMeta+a');
	await expect(page.locator('.svelte-flow__node:not(.selected)')).toHaveCount(0);
	const before = await place(page, id);
	const box = (await tile.locator('.kf-node-tile').boundingBox())!;
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
	await page.mouse.down();
	await page.mouse.move(box.x + box.width / 2 + 24, box.y + box.height / 2 + 6, { steps: 4 });
	await page.mouse.up();
	await expect(save).toBeEnabled();
	const after = await place(page, id);
	expect(after).not.toBe(before);

	const drawn = await countNewTiles(page);
	await page.keyboard.press('ControlOrMeta+z');
	await expect.poll(() => place(page, id)).toBe(before);
	await expect(save).toBeDisabled();
	await expect(undo).toBeDisabled();
	// A row or a column at the edge may come into view; the workflow doesn't.
	expect(await drawn()).toBeLessThan(STEPS / 4);
	await page.keyboard.press('ControlOrMeta+Shift+z');
	await expect.poll(() => place(page, id)).toBe(after);
	await expect(save).toBeEnabled();
	await expect(redo).toBeDisabled();
	expect(await drawn()).toBeLessThan(STEPS / 4);
	await expect(page.locator('.svelte-flow__node:not(.selected)')).toHaveCount(0);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(save).toBeDisabled();

	// Tidy up shows the whole workflow; undo gives back the place it was pressed
	// at, and redo shows the whole of it again. A step that was drawn is still drawn.
	const view = () => page.locator('.svelte-flow__viewport').evaluate((element) => (element as HTMLElement).style.transform);
	const seen = await view();
	await page.getByTestId('tidy-up').click();
	await expect(undo).toBeEnabled();
	await expect.poll(view).not.toBe(seen);
	const fitted = await view();
	await page.keyboard.press('ControlOrMeta+z');
	await expect.poll(view).toBe(seen);
	expect(await place(page, id)).toBe(before);
	await expect(page.locator('.svelte-flow__edge').first()).toBeAttached();
	// Each with the one picture of its type, drawn at its size.
	const icons = await page.locator('.kf-node-tile').evaluateAll((all) => all.map((tile) => [...tile.querySelectorAll('svg')].map((icon) => (icon.childElementCount > 0 ? Math.round(icon.clientWidth) : 0)).join()));
	expect(new Set(icons)).toEqual(new Set(['32']));
	await page.keyboard.press('ControlOrMeta+Shift+z');
	await expect.poll(view).toBe(fitted);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(save).toBeDisabled();

	// Undo pressed right after Tidy up takes the tidying back, however soon.
	await page.getByTestId('tidy-up').click();
	await page.keyboard.press('ControlOrMeta+z');
	await expect(redo).toBeEnabled();
	await expect(undo).toBeDisabled();
	await expect(save).toBeDisabled();
	await page.keyboard.press('ControlOrMeta+Shift+z');
	await expect(save).toBeEnabled();
	await expect(undo).toBeEnabled();
	await expect(redo).toBeDisabled();

	// Zooming in right after Fit view is the last word on the view: the fit it
	// cut short stayed pending and came back with the next edit.
	await page.keyboard.press('1');
	await page.getByTestId('zoom-in').click();
	let last = '';
	await expect
		.poll(async () => {
			const now = await view();
			const still = now === last && now !== fitted;
			last = now;
			return still;
		})
		.toBe(true);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(save).toBeDisabled();
	await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
	expect(await view()).toBe(last);
});

test('undo of a Tidy up brings the steps back a few at a time, and all of them', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, chain());
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const wires = page.locator('.svelte-flow__edge');
	await expect(tiles(page)).toHaveCount(STEPS);
	await page.getByTestId('tidy-up').click();
	// Laid out in one line, most of it is out of view.
	await expect.poll(() => tiles(page).count()).toBeLessThan(STEPS / 2);

	// The most tiles that came in one frame. 200 of them stopped the page for a fifth of a second.
	await page.evaluate(() => {
		const seen = { most: 0, frame: 0 };
		(window as unknown as { seen: typeof seen }).seen = seen;
		const next = () => {
			seen.frame = 0;
			requestAnimationFrame(next);
		};
		requestAnimationFrame(next);
		new MutationObserver((changes) => {
			for (const change of changes) for (const node of change.addedNodes) if (node instanceof HTMLElement && node.matches('.svelte-flow__node')) seen.frame += 1;
			seen.most = Math.max(seen.most, seen.frame);
		}).observe(document.querySelector('.svelte-flow__nodes')!, { childList: true, subtree: true });
	});
	const most = () => page.evaluate(() => (window as unknown as { seen: { most: number } }).seen.most);
	await page.keyboard.press('ControlOrMeta+z');
	await expect(tiles(page)).toHaveCount(STEPS);
	await expect(wires).toHaveCount(STEPS - 1);
	expect(await most()).toBeGreaterThan(0);
	expect(await most()).toBeLessThanOrEqual(STEPS / 4);
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();

	// A key pressed meanwhile finds them all: Select all takes every step.
	await page.keyboard.press('ControlOrMeta+Shift+z');
	await expect.poll(() => tiles(page).count()).toBeLessThan(STEPS / 2);
	await page.evaluate(() => {
		const press = (key: string) => (document.activeElement ?? document.body).dispatchEvent(new KeyboardEvent('keydown', { key, ctrlKey: true, metaKey: navigator.platform.startsWith('Mac'), bubbles: true, cancelable: true }));
		press('z');
		press('a');
	});
	await expect(tiles(page).and(page.locator('.selected'))).toHaveCount(STEPS);

	// Undone while a redo is still drawing, by something that presses no key and
	// no pointer, such as a screen reader: no step stays out.
	const pressed = (...ids: string[]) => page.evaluate((all) => all.forEach((id) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)!.click()), ids);
	await page.evaluate(async () => {
		const press = (id: string) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)!.click();
		for (let round = 0; round < 3; round += 1) {
			press('redo-toolbar');
			await new Promise((done) => requestAnimationFrame(done));
			press('undo-toolbar');
			await new Promise((done) => requestAnimationFrame(done));
		}
	});
	await expect(tiles(page)).toHaveCount(STEPS);
	await expect(wires).toHaveCount(STEPS - 1);
	// Two Tidy ups, the second before the first has drawn, are one to undo.
	await page.keyboard.press('1');
	await pressed('tidy-up', 'tidy-up');
	await expect.poll(() => tiles(page).count()).toBeLessThan(STEPS / 2);
	await pressed('undo-toolbar');
	await expect(tiles(page)).toHaveCount(STEPS);
});
