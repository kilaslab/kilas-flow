// Screenshots of the site and of design trials, for looking at them without a local browser.
import { createServer } from 'node:http';
import { gzipSync } from 'node:zlib';
import { readFile, mkdir, writeFile } from 'node:fs/promises';
import { extname, join, normalize } from 'node:path';
import { createRequire } from 'node:module';
const require = createRequire(join(process.cwd(), 'e2e/package.json'));
const { chromium } = require('@playwright/test');
const roots = [['/kilas-flow/', 'docs/dist'], ['/lab/', 'lab/proto']];
const mime = { '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript', '.mjs': 'text/javascript', '.json': 'application/json', '.svg': 'image/svg+xml', '.png': 'image/png', '.jpg': 'image/jpeg', '.webp': 'image/webp', '.avif': 'image/avif', '.woff2': 'font/woff2', '.mp4': 'video/mp4', '.webm': 'video/webm', '.txt': 'text/plain', '.xml': 'application/xml', '.wasm': 'application/wasm' };
const serve = (roots) => createServer(async (req, res) => {
	const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
	for (const [prefix, dir] of roots) {
		if (!path.startsWith(prefix)) continue;
		let file = join(dir, normalize(path.slice(prefix.length)));
		for (const f of [file, join(file, 'index.html')]) {
			try {
				const body = await readFile(f);
				const type = mime[extname(f)] ?? 'application/octet-stream';
				const range = /bytes=(\d+)-(\d*)/.exec(req.headers.range ?? '');
				if (range) {
					const a = +range[1], b = range[2] ? +range[2] : body.length - 1;
					res.writeHead(206, { 'content-type': type, 'accept-ranges': 'bytes', 'content-range': `bytes ${a}-${b}/${body.length}`, 'content-length': b - a + 1 });
					return res.end(body.subarray(a, b + 1));
				}
				if (/text|script|json|svg|xml/.test(type)) { res.writeHead(200, { 'content-type': type, 'content-encoding': 'gzip', 'cache-control': 'max-age=600' }); return res.end(gzipSync(body)); }
				res.writeHead(200, { 'content-type': type, 'accept-ranges': 'bytes', 'cache-control': 'max-age=600' });
				return res.end(body);
			} catch {}
		}
	}
	res.writeHead(404); res.end('not found');
});
const server = serve(roots).listen(4600);
const old = serve([['/kilas-flow/', 'old/docs/dist']]).listen(4601);
if (process.env.SERVE_ONLY) await new Promise(() => {});
const out = process.env.OUT ?? 'lab/out';
await mkdir(out, { recursive: true });
const shots = JSON.parse(await readFile('lab/shots.json', 'utf8'));
const browser = await chromium.launch();
const log = [];
const run = async (s) => {
	const context = await browser.newContext({ viewport: { width: s.w ?? 1440, height: s.h ?? 900 }, deviceScaleFactor: s.dpr ?? 1, colorScheme: s.theme ?? 'light', reducedMotion: s.motion ? 'no-preference' : 'reduce', isMobile: !!s.mobile, hasTouch: !!s.mobile });
	const page = await context.newPage();
	page.on('console', (m) => { if (['error', 'warning'].includes(m.type())) log.push(`${s.name}: ${m.type()} ${m.text()}`); });
	page.on('pageerror', (e) => log.push(`${s.name}: PAGEERROR ${e.message}`));
	page.on('response', (r) => { if (r.status() >= 400) log.push(`${s.name}: ${r.status()} ${r.url()}`); });
	try {
		await page.goto(`http://127.0.0.1:${s.port ?? 4600}${s.url}`, { waitUntil: 'load' });
		if (s.url.startsWith('/lab/')) await page.evaluate((t) => (document.documentElement.dataset.theme = t), s.theme ?? 'light');
		await page.evaluate(async () => { await document.fonts.ready; for (const i of document.images) { i.loading = 'eager'; } });
		await page.waitForTimeout(s.wait ?? 500);
		for (const a of s.do ?? []) {
			if (a.click) await page.locator(a.click).first().click();
			if (a.press) await page.keyboard.press(a.press);
			if (a.type) await page.keyboard.type(a.type);
			if (a.scroll !== undefined) await page.evaluate((y) => window.scrollTo(0, typeof y === 'number' ? y : document.querySelector(y).getBoundingClientRect().top + scrollY - 80), a.scroll);
			if (a.eval) log.push(`${s.name}: eval ${JSON.stringify(await page.evaluate(a.eval))}`);
			await page.waitForTimeout(a.wait ?? 300);
		}
		const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
		if (over > 0) log.push(`${s.name}: sideways overflow ${over}px`);
		if (s.full) { await page.evaluate(async () => { for (let y = 0; y < document.body.scrollHeight; y += 700) { scrollTo(0, y); await new Promise((r) => setTimeout(r, 120)); } scrollTo(0, 0); await new Promise((r) => setTimeout(r, 300)); }); }
		await page.screenshot({ path: join(out, `${s.name}.jpg`), type: 'jpeg', quality: 88, fullPage: s.full ?? false });
	} catch (e) { log.push(`${s.name}: FAILED ${e.message.split('\n')[0]}`); }
	await context.close();
};
const queue = [...shots];
await Promise.all(Array.from({ length: 4 }, async () => { while (queue.length) await run(queue.shift()); }));
await browser.close(); server.close(); old.close();
await writeFile(join(out, 'log.txt'), log.join('\n') + '\n');
console.log(log.join('\n'));
