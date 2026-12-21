import { expect, type FrameLocator, type Locator, type Page } from '@playwright/test';

// The styled select (FEAT-f3hx3a, web/src/lib/components/dashboard/option-select.svelte)
// is a button with the combobox role. Its label names it, its value is on the
// trigger's data-value, and its options are in a list portalled to the end of
// the body once it is opened, so an option is found on the page, not inside
// the trigger. A native select's selectOption, toHaveValue and
// locator('option') have these in their place.

/** Where a list is looked for: the page, or the frame an embed runs in. */
type Scope = Page | FrameLocator;

/**
 * The open list of a styled select. Found by its slot rather than by the
 * listbox role: the expression editor's suggestions are a listbox too.
 */
export function selectList(scope: Scope): Locator {
	return scope.locator('[data-slot="select-content"]');
}

/**
 * Opens `trigger` with the pointer and picks the option named `option`. The
 * list closes. A controlled select (one whose options are actions, such as
 * "New … credential") goes on showing its own value, so the trigger's text is
 * the caller's to check.
 */
export async function pickOption(scope: Scope, trigger: Locator, option: string): Promise<void> {
	await trigger.click();
	const list = selectList(scope);
	await expect(list).toBeVisible();
	await list.getByRole('option', { name: option, exact: true }).click();
	await expect(list).toBeHidden();
}

/** The options `trigger` offers, by their text, read from its open list; the list is closed again. */
export async function listedOptions(page: Page, trigger: Locator): Promise<string[]> {
	await trigger.click();
	const list = selectList(page);
	await expect(list).toBeVisible();
	const names = (await list.getByRole('option').allTextContents()).map((name) => name.trim());
	await page.keyboard.press('Escape');
	await expect(list).toBeHidden();
	return names;
}

/** The value a styled select holds: its trigger's data-value. */
export async function expectSelectValue(trigger: Locator, value: string): Promise<void> {
	await expect(trigger).toHaveAttribute('data-value', value);
}

/**
 * Whether the open list's `option` row is the element drawn where it sits:
 * the list is above every panel and dialog it opened over. The list's
 * entrance animation is waited out first (mid-zoom, a row's own corner can
 * lie outside the list's still-scaling box). The row must already be in the
 * list's view: see scrollListTo.
 */
export async function isDrawnOnTop(option: Locator): Promise<boolean> {
	return option.evaluate(async (element) => {
		const list = element.closest('[data-slot="select-content"]') ?? element;
		await Promise.all(list.getAnimations({ subtree: true }).map((animation) => animation.finished.catch(() => undefined)));
		await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
		const box = element.getBoundingClientRect();
		return element.ownerDocument.elementFromPoint(box.x + 8, box.y + box.height / 2)?.closest('[role="option"]') === element;
	});
}

/**
 * What is drawn where `option`'s row sits, as a short description, or an
 * empty string when it is the row itself. For a failure message.
 */
export async function drawnAt(option: Locator): Promise<string> {
	return option.evaluate((element) => {
		const box = element.getBoundingClientRect();
		const top = element.ownerDocument.elementFromPoint(box.x + 8, box.y + box.height / 2);
		if (top?.closest('[role="option"]') === element) return '';
		const content = element.closest('[data-slot="select-content"]') as HTMLElement | null;
		const viewport = element.closest('[data-select-viewport]') as HTMLElement | null;
		const cs = content ? getComputedStyle(content) : null;
		const vs = viewport ? getComputedStyle(viewport) : null;
		const debug = `content{cls="${content?.className}" maxH=${cs?.maxHeight} h=${content?.getBoundingClientRect().height} top=${content?.getBoundingClientRect().top} sh=${content?.scrollHeight} st=${content?.scrollTop} ovY=${cs?.overflowY} pos=${cs?.position} parent=${content?.parentElement?.tagName}.${content?.parentElement?.className}} viewport{h=${viewport?.getBoundingClientRect().height} sh=${viewport?.scrollHeight} st=${viewport?.scrollTop} ovY=${vs?.overflowY} style="${viewport?.getAttribute('style')}"} body.ov=${getComputedStyle(document.body).overflow}`;
		if (!top) return `${debug} nothing at (${Math.round(box.x + 8)}, ${Math.round(box.y + box.height / 2)}) in a ${innerWidth}x${innerHeight} window`;
		const slot = top.closest('[data-slot]')?.getAttribute('data-slot') ?? '';
		return `<${top.tagName.toLowerCase()} class="${top.className}" slot="${slot}" text="${(top.textContent ?? '').trim().slice(0, 40)}"> at y ${Math.round(box.y)} of ${innerHeight}`;
	});
}

/**
 * Scrolls an open list with the mouse wheel, as a reader would, until
 * `option`'s row lies wholly inside the list's scrolling viewport. A
 * programmatic scrollIntoView is not used: the list's scroll buttons take a
 * scroll they did not start as the reader's and can undo it, and the wheel is
 * what a person turns.
 */
export async function scrollListTo(page: Page, option: Locator): Promise<void> {
	const viewport = option.locator('xpath=ancestor::*[@data-select-viewport][1]');
	const box = await viewport.boundingBox();
	if (!box) throw new Error('the list has no viewport on screen');
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
	for (let step = 0; step < 200; step += 1) {
		const placed = await option.evaluate((element) => {
			const port = element.closest('[data-select-viewport]')!.getBoundingClientRect();
			const row = element.getBoundingClientRect();
			if (row.top >= port.top && row.bottom <= port.bottom) return 0;
			return row.top < port.top ? -1 : 1;
		});
		if (placed === 0) return;
		await page.mouse.wheel(0, placed * 120);
		await page.waitForTimeout(16);
	}
	throw new Error('the wheel did not bring the row into the list');
}
