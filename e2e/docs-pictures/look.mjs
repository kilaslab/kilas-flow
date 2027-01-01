// Lab only: the built docs as a reader sees them.
import { mkdirSync, readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';
const pages = readFileSync(new URL('./docs-pictures/pages.txt', import.meta.url), 'utf-8').trim().split(/\n/);
mkdirSync('/tmp/pages', { recursive: true });
const browser = await chromium.launch();
{
	const context = await browser.newContext({ viewport: { width: 1366, height: 860 }, colorScheme: 'light' });
	for (const path of pages.slice(0, 11)) {
		const page = await context.newPage();
		await page.goto(`https://kilaslab.github.io/kilas-flow/${path}`);
		await page.waitForTimeout(500);
		await page.screenshot({ path: `/tmp/pages/before-${path.replace(/\W+/g, '-')}.jpg`, type: 'jpeg', quality: 70, fullPage: true });
		await page.close();
	}
	await context.close();
}
for (const [kind, width, height, scale, themes] of [['laptop', 1366, 860, 1, ['light', 'dark']], ['phone', 390, 844, 2, ['light', 'dark']]])
	for (const theme of themes) {
		const context = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: scale, colorScheme: theme, isMobile: kind === 'phone' });
		await context.addInitScript((value) => localStorage.setItem('starlight-theme', value), theme);
		for (const path of pages) {
			const page = await context.newPage();
			let bytes = 0;
			const got = [];
			page.on('response', async (r) => { if (/\.(webp|png|avif)/.test(r.url())) { const n = Number(r.headers()['content-length'] ?? 0) || (await r.body().catch(() => '')).length; bytes += n; got.push(r.url().split('/').pop()); } });
			await page.goto(`http://localhost:4321/kilas-flow/${path}`);
			if (!(await page.locator("h1").first().isVisible())) throw new Error(path); const first = bytes;
			await page.evaluate(async () => { for (let y = 0; y < document.body.scrollHeight; y += 500) { scrollTo(0, y); await new Promise((r) => setTimeout(r, 60)); } scrollTo(0, 0); });
			await page.waitForTimeout(400);
			const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
			const shots = await page.$$eval('img.shot', (all) => all.map((i) => [getComputedStyle(i).display, Math.round(i.getBoundingClientRect().width), i.naturalWidth, i.alt.length]));
			console.log(kind, theme, path, 'first', first, 'all', bytes, 'overflow', wide, 'wrong theme loaded', got.filter((n) => n.includes(theme === 'light' ? '-dark' : '-light')).length, JSON.stringify(shots));
			await page.screenshot({ path: `/tmp/pages/${path.replace(/\W+/g, '-')}-${kind}-${theme}.jpg`, type: 'jpeg', quality: 70, fullPage: true, clip: { x: 0, y: 0, width, height: Math.min(7800, await page.evaluate(() => document.body.scrollHeight)) } });
			await page.close();
		}
		await context.close();
	}
await browser.close();
