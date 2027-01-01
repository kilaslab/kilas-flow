import { appendFile, mkdir } from 'node:fs/promises';
import { join } from 'node:path';

import type { Locator, Page } from '@playwright/test';
import { test } from '../docs-pictures/kit';

export const OUT = process.env.LAB_OUT ?? 'lab-out';
export async function note(text: string) {
	await mkdir(OUT, { recursive: true });
	await appendFile(join(OUT, 'notes.txt'), `${test.info().project.name} | ${text}\n`);
}
/** Words of `root` that lie over other words of it, or outside its box. */
export const clashes = (root: Locator) =>
	root.first().evaluate((top) => {
		const frame = top.getBoundingClientRect();
		const words: { text: string; box: DOMRect; of: Element }[] = [];
		const walk = document.createTreeWalker(top, NodeFilter.SHOW_TEXT);
		for (let at = walk.nextNode(); at; at = walk.nextNode()) {
			const of = at.parentElement!;
			if (!at.textContent?.trim() || of.closest('.sr-only, .cm-editor, [aria-hidden="true"]') || !of.checkVisibility({ opacityProperty: true, visibilityProperty: true })) continue;
			const range = document.createRange();
			range.selectNodeContents(at);
			for (const box of range.getClientRects()) if (box.width > 1) words.push({ text: at.textContent.trim().slice(0, 40), box, of });
		}
		const found: string[] = [];
		for (const [index, one] of words.entries()) {
			if (one.box.left < frame.left - 1 || one.box.right > frame.right + 1) found.push(`"${one.text}" outside by ${Math.round(Math.max(frame.left - one.box.left, one.box.right - frame.right))}`);
			for (const two of words.slice(index + 1)) {
				if (one.of === two.of) continue;
				const wide = Math.min(one.box.right, two.box.right) - Math.max(one.box.left, two.box.left);
				const high = Math.min(one.box.bottom, two.box.bottom) - Math.max(one.box.top, two.box.top);
				if (wide > 2 && high > 3) found.push(`"${one.text}" over "${two.text}" ${Math.round(wide)}x${Math.round(high)}`);
			}
		}
		return found;
	});
export async function picture(page: Page, name: string, of?: Locator) {
	await mkdir(OUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready.then(() => undefined));
	await page.waitForTimeout(450);
	for (const line of await clashes(of ?? page.locator('body'))) await note(`CLASH ${name}: ${line}`);
	const path = join(OUT, `${name}-${test.info().project.name}.png`);
	if (of) await of.first().screenshot({ path, animations: 'disabled' });
	else await page.screenshot({ path, animations: 'disabled' });
}
/** What in `root` is cut: a text wider or higher than the box that hides the rest. */
export const cut = (root: Locator) =>
	root.first().evaluate((top) =>
		[...top.querySelectorAll<HTMLElement>('*')]
			.filter((one) => one.clientWidth > 0 && !one.closest('.cm-editor') && !one.matches('.sr-only, .sr-only *'))
			.filter((one) => {
				const style = getComputedStyle(one);
				const hides = /hidden|clip/.test(style.overflowX + style.overflowY);
				return hides && (one.scrollWidth > one.clientWidth + 1 || one.scrollHeight > one.clientHeight + 1);
			})
			.map((one) => `${one.tagName.toLowerCase()} "${(one.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 90)}" ${one.scrollWidth}x${one.scrollHeight} in ${one.clientWidth}x${one.clientHeight}`)
	);

/** A form in words: each field, its control, what it holds and what it says. */
export const outline = (root: Locator) =>
	root.first().evaluate((top) =>
		[...top.querySelectorAll<HTMLElement>('[data-field], [data-credential-field]')]
			.filter((one) => !one.parentElement!.closest('[data-field]'))
			.map((one) => {
				const held = [...one.querySelectorAll<HTMLInputElement>('input, textarea')].map((box) => (box.type === 'checkbox' ? String(box.checked) : box.value || (box.placeholder ? `<${box.placeholder}>` : '""')));
				return `${one.dataset.field ?? one.dataset.credentialField} :: ${one.innerText.replace(/\s*\n\s*/g, ' / ')}${held.length ? ` :: holds ${held.join(' , ').replace(/\n/g, '\\n').slice(0, 160)}` : ''}`;
			})
	);
