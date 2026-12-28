// Pictures of a page filled with dummy text, printed as base64 lines. Test branch only.
import { createRequire } from 'node:module';
const { chromium } = createRequire(new URL('../e2e/package.json', import.meta.url))('@playwright/test');
const b = await chromium.launch();
for (const [name, width, colorScheme] of [['wide', 1280, 'light'], ['phone', 390, 'dark']]) {
	const p = await b.newPage({ viewport: { width, height: 900 }, colorScheme });
	const bad = []; p.on('pageerror', (e) => bad.push(e.message));
	await p.goto(new URL('./layout.html', import.meta.url).href);
	console.log('SIZE', name, await p.evaluate(() => [document.documentElement.scrollWidth, innerWidth, document.body.scrollHeight].join(' ')), bad.join('|'));
	const s = (await p.screenshot({ fullPage: true, type: 'jpeg', quality: 60 })).toString('base64');
	console.log('BEGIN ' + name); for (let i = 0; i < s.length; i += 900) console.log(s.slice(i, i + 900)); console.log('END');
}
await b.close();
