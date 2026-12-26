import { createServer, type Server } from 'node:http';
import { once } from 'node:events';
import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

import { test as base, type Browser, type BrowserContext, type Locator, type Page } from '@playwright/test';

import { startServer, type E2EServer } from '../helpers/server';
import { OUT } from './lib';

/** One loopback server that is both the shop API and the OpenAI-compatible model. */
export interface Fake { port: number; origin: string; fail: boolean; delay: number; seen: string[]; close: () => Promise<void> }
export async function startFake(): Promise<Fake> {
	const fake: Fake = { port: 0, origin: '', fail: false, delay: 0, seen: [], close: async () => undefined };
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (c: Buffer) => chunks.push(c));
		request.on('end', async () => {
			const raw = Buffer.concat(chunks).toString('utf-8');
			fake.seen.push(`${request.method} ${request.url} auth=${request.headers.authorization ?? ''} ${raw.slice(0, 1500)}`);
			if (fake.delay) await new Promise((r) => setTimeout(r, fake.delay));
			const send = (status: number, body: unknown) => {
				response.writeHead(status, { 'content-type': 'application/json' });
				response.end(JSON.stringify(body));
			};
			if ((request.url ?? '').includes('/models')) return send(200, { object: 'list', data: [{ id: 'gpt-4o-mini', object: 'model' }] });
			if ((request.url ?? '').includes('/chat/completions')) {
				const body = JSON.parse(raw || '{}');
				const messages = body.messages ?? [];
				const last = messages[messages.length - 1] ?? {};
				const text = typeof last.content === 'string' ? last.content : JSON.stringify(last.content ?? '');
				const wantsTool = (body.tools ?? []).length > 0 && last.role === 'user' && /\d/.test(text);
				const message = wantsTool
					? { role: 'assistant', content: null, tool_calls: [{ id: 'call_1', type: 'function', function: { name: body.tools[0].function.name, arguments: '{"expression":"17 * 23"}' } }] }
					: { role: 'assistant', content: last.role === 'tool' ? '17 times 23 is **391**.' : `Hello! You wrote ${messages.filter((m: any) => m.role === 'user').length} message(s) so far.` };
				if (body.stream) {
					response.writeHead(200, { 'content-type': 'text/event-stream' });
					const delta = wantsTool ? { role: 'assistant', tool_calls: message.tool_calls!.map((c, index) => ({ index, ...c })) } : message;
					response.write(`data: ${JSON.stringify({ id: 'x', object: 'chat.completion.chunk', choices: [{ index: 0, delta, finish_reason: null }] })}\n\n`);
					response.write(`data: ${JSON.stringify({ id: 'x', object: 'chat.completion.chunk', choices: [{ index: 0, delta: {}, finish_reason: wantsTool ? 'tool_calls' : 'stop' }], usage: { prompt_tokens: 20, completion_tokens: 7, total_tokens: 27 } })}\n\n`);
					response.end('data: [DONE]\n\n');
					return;
				}
				return send(200, { id: 'x', object: 'chat.completion', choices: [{ index: 0, message, finish_reason: wantsTool ? 'tool_calls' : 'stop' }], usage: { prompt_tokens: 20, completion_tokens: 7, total_tokens: 27 } });
			}
			if (fake.fail) return send(500, { error: 'stock service is down', code: 'STOCK_DOWN' });
			return send(200, { id: 42, name: 'Rina', tier: 'gold', credit: 120 });
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	fake.port = (server.address() as any).port;
	fake.origin = `http://127.0.0.1:${fake.port}`;
	fake.close = async () => {
		server.closeAllConnections();
		server.close();
	};
	return fake;
}

export const test = base.extend<{ fake: Fake; server: E2EServer }>({
	fake: async ({}, use) => {
		const fake = await startFake();
		await use(fake);
		await fake.close();
	},
	server: async ({ fake }, use) => {
		const server = await startServer({ stubEndpoint: `127.0.0.1:${fake.port}` });
		await use(server);
		await server.close();
	}
});

/** Drives a page like a person: a picture, the accessible tree, the clicks and the answer time after every action. */
export class Person {
	n = 0;
	clicks = 0;
	keys = 0;
	started = Date.now();
	errors: string[] = [];
	constructor(public page: Page, public who: string) {
		mkdirSync(join(OUT, who), { recursive: true });
		page.on('console', (m) => (m.type() === 'error' || m.type() === 'warning') && this.errors.push(`${m.type()}: ${m.text().slice(0, 400)}`));
		page.on('pageerror', (e) => this.errors.push(`pageerror: ${String(e).slice(0, 400)}`));
		page.on('response', (r) => r.status() >= 400 && this.errors.push(`HTTP ${r.status()} ${r.request().method()} ${r.url().replace(/^https?:\/\/[^/]+/, '')}`));
	}
	log(line: string) {
		appendFileSync(join(OUT, this.who, 'log.txt'), `${line}\n`);
	}
	async click(l: Locator, options: any = {}) {
		this.clicks += 1;
		await l.click({ timeout: 4_000, ...options });
	}
	async key(k: string, times = 1) {
		for (let i = 0; i < times; i += 1) {
			this.keys += 1;
			await this.page.keyboard.press(k);
		}
	}
	async type(text: string) {
		this.keys += text.length;
		await this.page.keyboard.type(text, { delay: 15 });
	}
	async step(name: string, action?: () => Promise<unknown>, after = 500): Promise<boolean> {
		this.n += 1;
		const id = `${String(this.n).padStart(2, '0')}-${name}`;
		let failed = '';
		await this.page
			.evaluate(() => {
				const w = window as any;
				w.__m?.disconnect();
				w.__first = w.__last = 0;
				w.__t0 = performance.now();
				w.__shift = 0;
				w.__m = new MutationObserver(() => {
					w.__last = performance.now() - w.__t0;
					w.__first ||= w.__last;
				});
				w.__m.observe(document, { childList: true, subtree: true, attributes: true, characterData: true });
				if (!w.__po) {
					w.__po = new PerformanceObserver((l) => l.getEntries().forEach((e: any) => (w.__shift += e.value)));
					w.__po.observe({ type: 'layout-shift' });
				}
			})
			.catch(() => undefined);
		const before = this.errors.length;
		const t0 = Date.now();
		try {
			await action?.();
		} catch (error) {
			failed = String(error).replace(/\u001b\[\d+m/g, '').split('\n').slice(0, 6).join(' / ').slice(0, 500);
		}
		const took = Date.now() - t0;
		await this.page.waitForLoadState('networkidle', { timeout: 5_000 }).catch(() => undefined);
		await this.page.waitForTimeout(after);
		const m = await this.page.evaluate(() => ({ first: Math.round((window as any).__first ?? -1), last: Math.round((window as any).__last ?? -1), shift: +((window as any).__shift ?? 0).toFixed(3), focus: document.activeElement?.getAttribute('aria-label') || document.activeElement?.id || document.activeElement?.tagName })).catch(() => ({ first: -1, last: -1, shift: 0, focus: '?' }));
		await this.page.screenshot({ path: join(OUT, this.who, `${id}.jpg`), type: 'jpeg', quality: 72 }).catch(() => undefined);
		const tree = await this.page.locator('body').ariaSnapshot({ timeout: 4_000 }).catch((e) => String(e));
		writeFileSync(join(OUT, this.who, `${id}.yml`), tree);
		this.log(`${id} t=${((Date.now() - this.started) / 1000).toFixed(1)}s clicks=${this.clicks} keys=${this.keys} action=${took}ms first=${m.first} last=${m.last} shift=${m.shift} focus=${m.focus} url=${this.page.url().replace(/^https?:\/\/[^/]+/, '')}${failed ? `\n   FAILED ${failed}` : ''}${this.errors.length > before ? `\n   ERR ${this.errors.slice(before).join(' || ')}` : ''}`);
		return !failed;
	}
}

export async function phone(browser: Browser): Promise<BrowserContext> {
	return browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, deviceScaleFactor: 2, locale: 'en-US', timezoneId: 'Asia/Jakarta' });
}

export async function slow(page: Page): Promise<void> {
	const cdp = await page.context().newCDPSession(page);
	await cdp.send('Network.enable');
	await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 400, downloadThroughput: 125_000, uploadThroughput: 125_000 });
}
