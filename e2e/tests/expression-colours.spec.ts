import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// An expression box shows its template in colours by laying a coloured copy
// over the browser's own text. These check what only a browser can: that the
// copy lies letter on letter wherever the box is scrolled, wrapped or dragged
// to, and that the box still types, composes, undoes and selects as a plain one.

const LONG = `{{ 'Send this reply to ' + ($('Customer asks for an agent').item.json.payload.contact?.name || 'the customer') + ', order ' + $json.order.id + '?' }}`;
const LINES = Array.from({ length: 30 }, (_, index) => `${index + 1}. {{ $json.items[${index}].name }} x {{ $json.items[${index}].quantity * 2 }} 😀`).join('\n');

const COPY = '[data-template-colours]';

// Real scrollbars, which headless Chromium hides: they take width from the text.
// And one kind of smoothing: a box that scrolls is drawn on a layer of its own,
// where Chromium smooths letters in grey and not in colour.
test.use({ launchOptions: process.env.LAB_OTHERS ? {} : { ignoreDefaultArgs: ['--hide-scrollbars'], args: ['--disable-lcd-text'] } });

async function open(page: Page, baseURL: string, parameters: Record<string, unknown>) {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'Expression colours',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'mail', name: 'Mail', type: 'kilasflow.emailSend', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { operation: 'send', emailFormat: 'text', ...parameters } },
			{
				id: 'set',
				name: 'Shape',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 480, y: 0 },
				parameters: { assignments: { assignments: [{ id: 'a', name: 'greeting', type: 'string', value: { mode: 'expression', value: LONG } }] } }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'mail', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await page.addStyleTag({ content: '*,*::before,*::after{transition:none!important;animation:none!important}' });
}

async function panel(page: Page, id: string, name: string) {
	await page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`).click();
	const region = page.getByRole('region', { name: `${name} properties` });
	await expect(region).toBeVisible();
	return region;
}

const expression = (value: string) => ({ mode: 'expression', value });
const copyOf = (box: Locator) => box.locator(`xpath=following-sibling::*[@data-template-colours]`);

/** How many pixels differ between the box's own text and its copy, both drawn in one ink. */
async function strayPixels(page: Page, box: Locator): Promise<{ ink: number; stray: number }> {
	await page.evaluate(() => document.fonts.ready);
	const shoot = async (css: string) => {
		const style = await page.addStyleTag({ content: `*{caret-color:transparent!important;outline:none!important} ${css}` });
		// The sibling suggestions list would cover part of the box below it.
		const picture = await box.screenshot({ animations: 'disabled' });
		await style.evaluate((element) => (element as HTMLElement).remove());
		return picture.toString('base64');
	};
	const own = await shoot(`${COPY}{visibility:hidden!important} textarea,input{color:#000!important;background:#fff!important}`);
	const copy = await shoot(`textarea,input{color:transparent!important;background:#fff!important} ${COPY},${COPY} *{color:#000!important}`);
	const result = await page.evaluate(
		async ([first, second]) => {
			const read = async (data: string) => {
				const bitmap = await createImageBitmap(new Blob([Uint8Array.from(atob(data), (char) => char.charCodeAt(0))], { type: 'image/png' }));
				const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
				const context = canvas.getContext('2d')!;
				context.drawImage(bitmap, 0, 0);
				return context.getImageData(0, 0, bitmap.width, bitmap.height).data;
			};
			const [a, b] = [await read(first), await read(second)];
			let ink = 0;
			let stray = 0;
			for (let at = 0; at < a.length; at += 4) {
				if (a[at] < 128) ink++;
				if (Math.abs(a[at] - b[at]) > 64) stray++;
			}
			return { ink, stray };
		},
		[own, copy] as const
	);
	if (result.stray > 0) {
		const { writeFileSync } = await import('node:fs');
		writeFileSync(test.info().outputPath('stray-own.png'), Buffer.from(own, 'base64'));
		writeFileSync(test.info().outputPath('stray-copy.png'), Buffer.from(copy, 'base64'));
		await test.info().attach('own text', { body: Buffer.from(own, 'base64'), contentType: 'image/png' });
		await test.info().attach('coloured copy', { body: Buffer.from(copy, 'base64'), contentType: 'image/png' });
	}
	return result;
}

test('the coloured copy lies on the text, wrapped, scrolled and at the end of the text', async ({ page, server }) => {
	await open(page, server.baseURL, { subject: expression(LONG), text: expression(LINES) });
	const region = await panel(page, 'mail', 'Mail');

	const subject = region.getByRole('combobox', { name: 'Subject', exact: true });
	await expect(copyOf(subject)).toHaveText(LONG);
	const wrapped = await strayPixels(page, subject);
	expect(wrapped.ink).toBeGreaterThan(500);
	expect(wrapped.stray).toBe(0);
	// It grew with the wrapped lines: the whole expression shows.
	expect(await subject.evaluate((element) => element.scrollHeight - element.clientHeight)).toBeLessThanOrEqual(1);

	const text = region.getByRole('combobox', { name: 'Text', exact: true });
	expect(await text.evaluate((element) => element.scrollHeight > element.clientHeight + 100)).toBe(true);
	expect((await strayPixels(page, text)).stray).toBe(0);
	await text.evaluate((element) => (element.scrollTop = 137));
	expect((await strayPixels(page, text)).stray).toBe(0);
	await text.evaluate((element) => (element.scrollTop = element.scrollHeight));
	expect((await strayPixels(page, text)).stray).toBe(0);

	// A line opened at the end takes its place in both.
	await subject.press('ControlOrMeta+End');
	await subject.press('Enter');
	await subject.press('Enter');
	await expect(subject).toHaveValue(`${LONG}\n\n`);
	expect((await strayPixels(page, subject)).stray).toBe(0);
});

test('a box dragged by its corner keeps that height, lower than its rows or higher than its limit', async ({ page, server }) => {
	await open(page, server.baseURL, { text: expression(LINES) });
	const region = await panel(page, 'mail', 'Mail');
	const text = region.getByRole('combobox', { name: 'Text', exact: true });
	const box = (await text.boundingBox())!;
	const drag = async (from: { x: number; y: number }, by: number) => {
		await page.mouse.move(from.x, from.y);
		await page.mouse.down();
		await page.mouse.move(from.x, from.y + by, { steps: 4 });
		await page.mouse.up();
	};
	await text.scrollIntoViewIfNeeded();
	const corner = async () => {
		const now = (await text.boundingBox())!;
		return { x: now.x + now.width - 4, y: now.y + now.height - 4 };
	};
	await drag(await corner(), -box.height + 60);
	expect((await text.boundingBox())!.height).toBeLessThan(90);
	expect((await strayPixels(page, text)).stray).toBe(0);
	await drag(await corner(), 330);
	expect((await text.boundingBox())!.height).toBeGreaterThan(box.height);
	expect((await strayPixels(page, text)).stray).toBe(0);
	// And typing does not put it back.
	const dragged = (await text.boundingBox())!.height;
	await text.press('ControlOrMeta+End');
	await text.press('Enter');
	expect((await text.boundingBox())!.height).toBe(dragged);
});

test('a one-line expression keeps its colours on its letters while the caret moves through it', async ({ page, server }) => {
	await open(page, server.baseURL, {});
	const region = await panel(page, 'set', 'Shape');
	const value = region.getByRole('textbox', { name: 'Fields to set field value' });
	await expect(copyOf(value)).toHaveText(LONG);
	expect((await strayPixels(page, value)).stray).toBe(0);

	await value.focus();
	await value.press('End');
	expect(await value.evaluate((element) => element.scrollLeft)).toBeGreaterThan(50);
	expect((await strayPixels(page, value)).stray).toBe(0);
	for (let step = 0; step < 60; step++) await value.press('ArrowLeft');
	expect((await strayPixels(page, value)).stray).toBe(0);
	await value.press('Home');
	expect((await strayPixels(page, value)).stray).toBe(0);
	await value.press('End');
	await value.pressSequentially(' and more');
	expect((await strayPixels(page, value)).stray).toBe(0);
	// Leaving it scrolls it back to its start.
	await value.blur();
	expect((await strayPixels(page, value)).stray).toBe(0);
});

test('typing, undo, selecting and composing work as in a plain box', async ({ page, server, browserName }) => {
	await open(page, server.baseURL, { subject: expression('Hi {{ $json.name }}') });
	const region = await panel(page, 'mail', 'Mail');
	const subject = region.getByRole('combobox', { name: 'Subject', exact: true });

	await subject.focus();
	await subject.press('ControlOrMeta+End');
	await subject.pressSequentially(', bye');
	await expect(subject).toHaveValue('Hi {{ $json.name }}, bye');
	await expect(copyOf(subject)).toHaveText('Hi {{ $json.name }}, bye');
	await expect(copyOf(subject)).toHaveAttribute('aria-hidden', 'true');
	await subject.press('ControlOrMeta+z');
	await expect(subject).not.toHaveValue(/bye/);
	await expect(copyOf(subject)).toHaveText(await subject.inputValue());
	await subject.press('ControlOrMeta+Shift+z');
	await expect(subject).toHaveValue('Hi {{ $json.name }}, bye');

	// A double click selects a word through the copy.
	const box = (await subject.boundingBox())!;
	await subject.dblclick({ position: { x: 14, y: box.height > 30 ? 14 : box.height / 2 } });
	expect(await subject.evaluate((element: HTMLTextAreaElement) => element.value.slice(element.selectionStart, element.selectionEnd).trim())).toBe('Hi');
	// Tab leaves the box and never stops at its copy.
	await subject.press('Escape');
	await subject.press('Tab');
	expect(await page.evaluate((copy) => document.activeElement?.matches(copy), COPY)).toBe(false);

	if (browserName !== 'chromium') return;
	// An input method underlines what it composes, so the box shows its own
	// text until the word is settled.
	await subject.focus();
	await subject.press('ControlOrMeta+End');
	const session = await page.context().newCDPSession(page);
	await session.send('Input.imeSetComposition', { text: 'に', selectionStart: 1, selectionEnd: 1 });
	await expect(copyOf(subject)).toHaveCount(0);
	expect(await subject.evaluate((element) => getComputedStyle(element).color)).not.toBe('rgba(0, 0, 0, 0)');
	await session.send('Input.insertText', { text: '日本' });
	await expect(subject).toHaveValue('Hi {{ $json.name }}, bye日本');
	await expect(copyOf(subject)).toHaveText('Hi {{ $json.name }}, bye日本');
});

test('the parts of a template have their own colours, and forced colours keep the box itself', async ({ page, server }) => {
	await open(page, server.baseURL, { subject: expression("Hi {{ $json.name.trim() || 'you' }} {{ 1 }}"), text: 'Only text, no {braces}' });
	const region = await panel(page, 'mail', 'Mail');
	const subject = region.getByRole('combobox', { name: 'Subject', exact: true });
	const colours = await copyOf(subject).evaluate((element) => {
		const colourOf = (text: string) => getComputedStyle([...element.querySelectorAll('span')].find((span) => span.textContent === text)!).color;
		return ['Hi ', '{{', '$json', 'trim', "'you'", '1'].map(colourOf);
	});
	expect(new Set(colours).size).toBe(6);
	// A fixed field has no copy, and shows its own text.
	const text = region.getByRole('textbox', { name: 'Text', exact: true });
	await expect(copyOf(text)).toHaveCount(0);

	await page.emulateMedia({ forcedColors: 'active' });
	await expect(copyOf(subject)).toBeHidden();
	expect(await subject.evaluate((element) => getComputedStyle(element).color)).not.toBe('rgba(0, 0, 0, 0)');
});
