import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';

// FEAT-ys734v: the search box keeps the focus and names the highlighted row
// with aria-activedescendant, so the browser scrolls nothing by itself. The
// picker has to keep that row in sight, below the heading pinned over it.

async function openPicker(page: Page, baseURL: string): Promise<void> {
	const workflow = await createWorkflow(baseURL, manualWorkflowDocument('E2E Picker Keyboard'));
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').first()).toBeVisible();
	await page.keyboard.press('Tab');
	await expect(page.getByRole('combobox', { name: 'Search nodes' })).toBeFocused();
}

/** The highlighted row: which one it is, and whether all of it shows between the pinned heading and the fold. */
function highlight(page: Page) {
	return page.evaluate(() => {
		const list = document.getElementById('node-picker-list')!;
		const options = [...list.querySelectorAll('[role="option"]')];
		const id = document.getElementById('node-picker-search')!.getAttribute('aria-activedescendant')!;
		const row = document.getElementById(id);
		if (!row) return { index: -1, selected: false, inView: false };
		const view = list.getBoundingClientRect();
		const box = row.getBoundingClientRect();
		const heading = row.parentElement!.querySelector('h3')!.getBoundingClientRect();
		return {
			index: options.indexOf(row),
			selected: row.getAttribute('aria-selected') === 'true' && list.querySelectorAll('[aria-selected="true"]').length === 1,
			inView: box.top >= heading.bottom - 1 && box.bottom <= view.bottom + 1
		};
	});
}

const options = (page: Page) => page.locator('#node-picker-list [role="option"]');
const scrollTop = (page: Page) => page.locator('#node-picker-list').evaluate((list) => list.scrollTop);

/** Waits until the list, drawn in steps, holds every row. */
async function allDrawn(page: Page): Promise<number> {
	let last = -1;
	await expect
		.poll(async () => {
			const count = await options(page).count();
			const same = count === last;
			last = count;
			return same;
		}, { intervals: [200] })
		.toBe(true);
	return last;
}

test('the arrow keys, End and Home keep the highlighted node in sight', async ({ page, server }) => {
	await openPicker(page, server.baseURL);
	const count = await allDrawn(page);
	expect(count).toBeGreaterThan(40);

	for (let index = 1; index <= 40; index += 1) {
		await page.keyboard.press('ArrowDown');
		await expect.poll(() => highlight(page), { message: `ArrowDown to row ${index}` }).toEqual({ index, selected: true, inView: true });
	}
	expect(await scrollTop(page)).toBeGreaterThan(0);
	for (let index = 39; index >= 5; index -= 1) {
		await page.keyboard.press('ArrowUp');
		await expect.poll(() => highlight(page), { message: `ArrowUp to row ${index}` }).toEqual({ index, selected: true, inView: true });
	}
	await page.keyboard.press('End');
	await expect.poll(() => highlight(page)).toEqual({ index: count - 1, selected: true, inView: true });
	await page.keyboard.press('Home');
	await expect.poll(() => highlight(page)).toEqual({ index: 0, selected: true, inView: true });
	expect(await scrollTop(page)).toBe(0);

	// A new search highlights its first result, wherever the list was scrolled to.
	await page.keyboard.press('End');
	await expect.poll(() => scrollTop(page)).toBeGreaterThan(0);
	await page.keyboard.type('e');
	await expect.poll(() => highlight(page)).toEqual({ index: 0, selected: true, inView: true });
	// The canvas under the panel did not scroll with the list.
	expect(await page.evaluate(() => [...document.querySelectorAll('*')].filter((element) => element.id !== 'node-picker-list' && element.scrollLeft !== 0).length)).toBe(0);
});

test('End works while the list is still being drawn, and going back up takes no row down again', async ({ page, server }) => {
	await openPicker(page, server.baseURL);
	const total = await allDrawn(page);
	await page.keyboard.press('Escape');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);

	// All in one task, as the panel opens: the first frames have drawn only
	// what fills it, and no later step can run in between.
	const result = await page.evaluate(async () => {
		const settle = () => new Promise<void>((done) => setTimeout(done, 0));
		const key = (target: Element, name: string) => target.dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }));
		key(document.activeElement ?? document.body, 'Tab');
		await settle();
		const list = document.getElementById('node-picker-list')!;
		const search = document.getElementById('node-picker-search')!;
		const drawnAtFirst = list.querySelectorAll('[role="option"]').length;
		let removed = 0;
		const observer = new MutationObserver((records) => {
			for (const record of records) for (const node of record.removedNodes) if (node instanceof Element && (node.matches('[role="option"]') || node.querySelector('[role="option"]'))) removed += 1;
		});
		observer.observe(list, { childList: true, subtree: true });
		key(search, 'End');
		await settle();
		const active = document.getElementById(search.getAttribute('aria-activedescendant')!);
		const atEnd = list.querySelectorAll('[role="option"]').length;
		const endInView = !!active && active.getBoundingClientRect().bottom <= list.getBoundingClientRect().bottom + 1;
		key(search, 'ArrowUp');
		await settle();
		key(search, 'Home');
		await settle();
		const afterHome = list.querySelectorAll('[role="option"]').length;
		observer.disconnect();
		return { drawnAtFirst, atEnd, endInView, afterHome, removed };
	});
	expect(result.drawnAtFirst, 'the list was still being drawn').toBeLessThan(total);
	expect(result).toMatchObject({ atEnd: total, endInView: true, afterHome: total, removed: 0 });
	await expect.poll(() => highlight(page)).toEqual({ index: 0, selected: true, inView: true });
});

test('pointing at a row highlights it without scrolling the list', async ({ page, server }) => {
	await openPicker(page, server.baseURL);
	await allDrawn(page);
	// A row the fold cuts through: bringing it into view would scroll.
	const cut = await page.evaluate(() => {
		const list = document.getElementById('node-picker-list')!;
		const fold = list.getBoundingClientRect().bottom;
		const rows = [...list.querySelectorAll('[role="option"]')];
		const index = rows.findIndex((row) => row.getBoundingClientRect().bottom > fold + 10);
		// Half of it above the fold, whatever the panel's height.
		list.scrollTop += rows[index].getBoundingClientRect().top + 20 - fold;
		const box = rows[index].getBoundingClientRect();
		return { index, x: box.left + 40, y: box.top + 8, scrollTop: list.scrollTop };
	});
	await page.mouse.move(cut.x, cut.y);
	await page.mouse.move(cut.x + 5, cut.y + 2);
	await expect.poll(async () => (await highlight(page)).index).toBe(cut.index);
	expect(await scrollTop(page)).toBe(cut.scrollTop);

	// From there the keys go on, and the list scrolling under the still
	// pointer does not hand the highlight back to it.
	await page.keyboard.press('ArrowDown');
	await expect.poll(() => highlight(page)).toEqual({ index: cut.index + 1, selected: true, inView: true });
	await page.waitForTimeout(200);
	expect((await highlight(page)).index).toBe(cut.index + 1);
});

test('the list opens with the steps most workflows need, and finds the step before the tool', async ({ page, server }) => {
	await openPicker(page, server.baseURL);
	const list = page.locator('#node-picker-list');
	await allDrawn(page);
	// A row's own first line is its name; its description follows.
	for (const [index, name] of ['HTTP Request', 'IF', 'Set'].entries()) await expect(options(page).nth(index)).toContainText(name);
	const headings = (await list.locator('h3').allTextContents()).map((heading) => heading.trim());
	expect(headings[0]).toBe('Core');
	expect(headings.at(-1)).toBe('AI parts');
	expect(headings.indexOf('AI')).toBeGreaterThan(headings.indexOf('Transform'));

	await page.keyboard.type('http');
	await expect(options(page).first()).toHaveAttribute('id', /^node-option-kilasflow\.httpRequest@/);
});
