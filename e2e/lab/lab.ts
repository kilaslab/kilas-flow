import { appendFile, mkdir } from 'node:fs/promises';
import { join } from 'node:path';

import type { Locator, Page } from '@playwright/test';
import { test } from '../docs-pictures/kit';

export const OUT = process.env.LAB_OUT ?? 'lab-out';
export async function note(text: string) {
	await mkdir(OUT, { recursive: true });
	await appendFile(join(OUT, 'notes.txt'), `${test.info().project.name} | ${text}\n`);
}
export async function picture(page: Page, name: string, of?: Locator) {
	await mkdir(OUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready.then(() => undefined));
	await page.waitForTimeout(450);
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
