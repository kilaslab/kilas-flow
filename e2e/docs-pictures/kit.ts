import { mkdir, writeFile } from 'node:fs/promises';
import { createServer, type Server } from 'node:http';
import { once } from 'node:events';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { expect, test as base, type Locator, type Page } from '@playwright/test';

import { startServer, type E2EServer, type E2EServerOptions } from '../helpers/server';

export { expect };

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'docs', 'src', 'assets', 'guides');

/** The address the guides use, so the pictures show what a reader sees. */
export const PORT = 8080;
export const APP = `http://localhost:${PORT}`;

// ---------- Sample data ----------

type Json = Record<string, unknown>;

export const node = (id: string, name: string, type: string, x: number, y: number, parameters: Json = {}, extra: Json = {}) => ({
	id,
	name,
	type: `kilasflow.${type}`,
	typeVersion: 1,
	position: { x, y },
	parameters,
	...extra
});
export const wire = (source: string, target: string, port = 'main', into = 'main', kind = 'main') => ({
	id: `${source}-${port}-${target}`,
	kind,
	source: { nodeId: source, port },
	target: { nodeId: target, port: into }
});
export const expr = (value: string) => ({ mode: 'expression', value });
export const flow = (name: string, nodes: unknown[], connections: unknown[] = [], settings: Json = {}) => ({ schemaVersion: 1, name, nodes, connections, settings });
/** The values of a Set node. */
export const fields = (...rows: [name: string, type: string, value: unknown][]) => ({
	assignments: { assignments: rows.map(([name, type, value], index) => ({ id: `f${index}`, name, type, value })) }
});

export const ORDERS = [
	{ order: 'KK2041', customer: 'Warung Sari', item: 'Toraja 1 kg', total: 420000 },
	{ order: 'KK2042', customer: 'Kopi Senja', item: 'Flores 250 g', total: 95000 },
	{ order: 'KK2043', customer: 'Batik Lestari', item: 'House blend 2 kg', total: 610000 }
];

/** A chat model and a small shop API in one: what the model answers is the test's. */
export interface Shop {
	port: number;
	url: string;
	answer: (body: Json) => Json;
	/** The shop's website, at /site. */
	page: string;
}
/** Asks for a tool first, then says `text`. */
export const callThenSay =
	(tool: string, input: Json, text: string) =>
	(body: Json): Json => {
		const messages = (body.messages ?? []) as { role?: string }[];
		return messages.at(-1)?.role === 'tool'
			? { role: 'assistant', content: text }
			: { role: 'assistant', content: '', tool_calls: [{ index: 0, id: 'call_1', type: 'function', function: { name: tool, arguments: JSON.stringify(input) } }] };
	};

async function startShop(): Promise<{ shop: Shop; close: () => Promise<void> }> {
	const shop: Shop = { port: 0, url: '', page: '', answer: () => ({ role: 'assistant', content: 'Yes, we deliver to Ubud every day.' }) };
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const path = new URL(request.url ?? '/', 'http://shop').pathname;
			const json = (value: unknown) => {
				response.writeHead(200, { 'content-type': 'application/json' });
				response.end(JSON.stringify(value));
			};
			if (path === '/site') {
				response.writeHead(200, { 'content-type': 'text/html' });
				response.end(shop.page);
				return;
			}
			if (!path.endsWith('/chat/completions')) {
				json(path.endsWith('/new-mail') ? [] : path.endsWith('/orders') ? ORDERS : path.endsWith('/stock') ? { product: 'Toraja', size: '250 g', bags: 18 } : { ok: true });
				return;
			}
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}') as Json;
			const message = shop.answer(body);
			const finish = message.tool_calls ? 'tool_calls' : 'stop';
			const usage = { prompt_tokens: 212, completion_tokens: 41, total_tokens: 253 };
			if (body.stream !== true) {
				json({ choices: [{ message, finish_reason: finish }], usage });
				return;
			}
			response.writeHead(200, { 'content-type': 'text/event-stream' });
			const frame = (payload: unknown) => response.write(`data: ${JSON.stringify(payload)}\n\n`);
			frame({ choices: [{ index: 0, delta: message }] });
			frame({ choices: [{ index: 0, delta: {}, finish_reason: finish }], usage });
			response.end('data: [DONE]\n\n');
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	shop.port = (server.address() as { port: number }).port;
	shop.url = `http://127.0.0.1:${shop.port}`;
	return {
		shop,
		close: async () => {
			server.closeAllConnections();
			server.close();
			await once(server, 'close').catch(() => undefined);
		}
	};
}

// ---------- The app under the camera ----------

/** One server with the shop as the only private address it may call. */
export class App {
	constructor(
		readonly server: E2EServer,
		readonly page: Page
	) {}
	async api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
		const response = await this.page.request.fetch(`${APP}/api/v1${path}`, { method, data: body as Json, headers: { 'content-type': 'application/json' } });
		if (!response.ok()) throw new Error(`${method} ${path}: ${response.status()} ${await response.text()}`);
		const text = await response.text();
		return (text ? JSON.parse(text) : undefined) as T;
	}
	create(document: Json): Promise<{ id: string }> {
		return this.api('POST', '/workflows', document);
	}
	credential(name: string, type: string, values: Json): Promise<{ id: string }> {
		return this.api('POST', '/credentials', { name, type, fields: values });
	}
	async table(name: string, columns: Json[], rows: Json[] = []): Promise<{ id: string }> {
		const table = await this.api<{ id: string }>('POST', '/datastores', { name, columns });
		for (const values of rows) await this.api('POST', `/datastores/${table.id}/rows`, { values });
		return table;
	}
	/** Saves a workflow and opens it in the editor. */
	async open(document: Json): Promise<string> {
		const { id } = await this.create(document);
		await this.edit(id);
		return id;
	}
	async edit(id: string): Promise<void> {
		await this.page.goto(`${APP}/app/workflows/${id}`);
		await expect(canvas(this.page)).toBeVisible();
		await expect(this.page.locator('[aria-busy="true"]')).toHaveCount(0);
	}
	async run(id: string, until: string[] = ['succeeded', 'failed'], input?: unknown): Promise<string> {
		const run = await this.api<{ id: string }>('POST', `/workflows/${id}/run`, input === undefined ? {} : { input });
		await expect.poll(async () => (await this.api('GET', `/executions/${run.id}`)).status, { timeout: 30_000 }).toEqual(expect.stringMatching(until.join('|')));
		return run.id;
	}
}

export const canvas = (page: Page) => page.getByTestId('workflow-canvas');
export const tile = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
export const panel = (page: Page) => page.getByTestId('node-inspector');
/** A field of the open node, by its key. */
export const field = (page: Page, key: string) => panel(page).locator(`[data-field="${key}"]`).first();
/** Shows the whole workflow, `out` steps smaller than it could be. */
export const fit = async (page: Page, out = 0) => {
	await canvas(page).focus();
	await page.keyboard.press('1');
	for (let step = 0; step < out; step += 1) await page.keyboard.press('-');
	await page.waitForTimeout(500);
};

/** Waits until nothing on the page moves. */
const still = async (page: Page, settle = 200): Promise<void> => {
	await page.waitForTimeout(settle);
	await page.evaluate(() => {
		const ending = document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity);
		return Promise.all(ending.map((one) => one.finished.catch(() => undefined))).then(() => undefined);
	});
};
/**
 * A panel or a dialog down to its last setting, so without the empty space and
 * the node's description below it. `until` ends it earlier, after that element.
 * `most` ends it between two lines, when it is longer than that many pixels.
 */
export async function snug(target: Locator, { until, most }: { until?: Locator; most?: number } = {}): Promise<Box> {
	await still(target.page());
	const box = await boxOf(target);
	if (until) {
		const end = await boxOf(until);
		return { ...box, height: Math.min(box.height, end.y + end.height + 12 - box.y) };
	}
	const height = await target.first().evaluate((root, most) => {
		const top = root.getBoundingClientRect().top;
		const about = root.querySelector('[data-testid="panel-about"]');
		const end = about ? about.getBoundingClientRect().top - top - 2 : Infinity;
		const lines = [...root.querySelectorAll('*')]
			.filter((one) => (!one.children.length && one.textContent?.trim()) || one.matches('input, textarea, button, svg'))
			.map((one) => one.getBoundingClientRect())
			.filter((one) => one.width && one.height)
			.map((one) => ({ top: one.top - top, bottom: one.bottom - top }));
		const whole = Math.min(end, Math.max(...lines.map((one) => one.bottom)) + 14);
		if (!most || whole <= most) return whole;
		const gaps = lines.map((one) => one.bottom + 6).filter((at) => at <= most && !lines.some((one) => one.top < at + 4 && one.bottom > at - 4));
		return gaps.length ? Math.max(...gaps) : most;
	}, most);
	return { ...box, height: Math.min(box.height, height) };
}

// What a run cannot make the same twice, so a picture changes only when the
// editor does: the random part of a webhook's address, and the shop's port.
const SHOP = 'https://api.kopikilas.example';
const ROUTE = '9f2c1ae0b41d6c8e5a7f30b2d4e19c86';

export const test = base.extend<{ shop: Shop; serverOptions: E2EServerOptions; app: App }>({
	serverOptions: [{}, { option: true }],
	shop: async ({}, use) => {
		const { shop, close } = await startShop();
		await use(shop);
		await close();
	},
	app: async ({ page, shop, serverOptions }, use, testInfo) => {
		const server = await startServer({ stubEndpoint: `127.0.0.1:${shop.port}`, allowedOrigin: APP, pickPort: async () => PORT, ...serverOptions });
		const theme = testInfo.project.name;
		await page.addInitScript((value) => {
			localStorage.setItem('kilasflow.theme', value);
			localStorage.setItem('kilasflow.embed-theme', value);
		}, theme);
		await page.route(/\/api\/v1\/(workflows|endpoints|executions)/, async (route) => {
			const request = route.request();
			if ((request.headers().accept ?? '').includes('event-stream')) return route.fallback();
			const response = await route.fetch({ postData: request.postData()?.replaceAll(SHOP, shop.url) });
			const body = (await response.text()).replace(/\/webhook\/[0-9a-f]{32}/g, `/webhook/${ROUTE}`).replaceAll(shop.url, SHOP);
			await route.fulfill({ response, body });
		});
		const app = new App(server, page);
		if (serverOptions.signIn === 'auto' && !testInfo.tags.includes('@new-server')) {
			await app.api('POST', '/setup/owner', { email: 'you@example.com', password: 'correct horse battery' });
		}
		await use(app);
		await server.close();
	}
});

// ---------- The camera ----------

type Box = { x: number; y: number; width: number; height: number };
/** What to point at. With more than one, each gets a number, in order. */
export type Mark = Locator | { at: Locator | Locator[]; pad?: number; badge?: 'corner' | 'label' | 'above' | 'under'; number?: number | false };
export interface Shot {
	/** What the picture shows: the area around these, or a box. All of the window without it. */
	of?: Locator | Locator[] | Box;
	/** Room around `of`. */
	pad?: number | { top?: number; right?: number; bottom?: number; left?: number };
	marks?: Mark[];
	/** Wait this long first, for a transition no locator can tell. */
	settle?: number;
}

// Where the words of a field's name end, so its number covers none of them.
const nameEnd = (target: Locator) =>
	target.first().evaluate((one) => {
		const name = one.matches('[data-field]') ? one.querySelector('label, [id^="property-label-"]') : null;
		if (!name) return null;
		const words = document.createRange();
		words.selectNodeContents(name);
		const { right, top, height } = words.getBoundingClientRect();
		return { x: right, y: top + height / 2 };
	});
const isBox = (value: unknown): value is Box => typeof (value as Box)?.width === 'number';
const unite = (boxes: Box[]): Box => {
	const x = Math.min(...boxes.map((box) => box.x));
	const y = Math.min(...boxes.map((box) => box.y));
	return { x, y, width: Math.max(...boxes.map((box) => box.x + box.width)) - x, height: Math.max(...boxes.map((box) => box.y + box.height)) - y };
};
async function boxOf(target: Locator | Locator[]): Promise<Box> {
	const all = Array.isArray(target) ? target : [target];
	return unite(
		await Promise.all(
			all.map(async (one) => {
				const box = await one.first().boundingBox();
				if (!box) throw new Error(`nothing on screen for ${one}`);
				return box;
			})
		)
	);
}

/** Takes one picture, in the theme of the running project. */
export async function shoot(page: Page, name: string, { of, pad = 16, marks = [], settle = 400 }: Shot = {}): Promise<void> {
	await page.evaluate(() => document.fonts.ready.then(() => undefined));
	await page.evaluate(() => {
		for (const one of document.querySelectorAll<HTMLElement>('[data-sonner-toaster],.svelte-flow__attribution')) one.style.display = 'none';
	});
	await still(page, settle);
	const view = page.viewportSize()!;
	const room = typeof pad === 'number' ? { top: pad, right: pad, bottom: pad, left: pad } : { top: 16, right: 16, bottom: 16, left: 16, ...pad };
	const around = of ? (isBox(of) ? of : await boxOf(of)) : { x: 0, y: 0, ...view };
	const left = of ? Math.max(0, Math.floor(around.x - room.left)) : 0;
	const top = of ? Math.max(0, Math.floor(around.y - room.top)) : 0;
	const clip = {
		x: left,
		y: top,
		width: Math.min(view.width, Math.ceil(around.x + around.width + (of ? room.right : 0))) - left,
		height: Math.min(view.height, Math.ceil(around.y + around.height + (of ? room.bottom : 0))) - top
	};
	const rings = await Promise.all(
		marks.map(async (mark, index) => {
			const given = 'at' in mark ? mark : { at: mark };
			const box = await boxOf(given.at);
			const number = given.number === undefined ? (marks.length > 1 ? index + 1 : false) : given.number;
			const name = Array.isArray(given.at) || given.badge ? null : await nameEnd(given.at);
			return { box, pad: given.pad ?? 4, badge: given.badge ?? (name ? 'label' : 'corner'), name, number };
		})
	);
	await page.evaluate(
		({ rings, clip, dark }) => {
			document.querySelector('[data-docs-marks]')?.remove();
			const layer = document.createElement('div');
			layer.dataset.docsMarks = '';
			layer.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none';
			const colour = dark ? '#4c8dff' : '#1b62e0';
			const halo = dark ? 'rgba(0,0,0,.55)' : 'rgba(255,255,255,.9)';
			for (const { box, pad, badge, name, number } of rings) {
				const x = Math.max(clip.x + 3, box.x - pad);
				const y = Math.max(clip.y + 3, box.y - pad);
				const right = Math.min(clip.x + clip.width - 3, box.x + box.width + pad);
				const bottom = Math.min(clip.y + clip.height - 3, box.y + box.height + pad);
				const ring = document.createElement('div');
				ring.style.cssText = `position:absolute;box-sizing:border-box;left:${x}px;top:${y}px;width:${right - x}px;height:${bottom - y}px;border:2.5px solid ${colour};border-radius:9px;box-shadow:0 0 0 2px ${halo},inset 0 0 0 1px ${halo}`;
				layer.append(ring);
				if (number === false) continue;
				const size = 22;
				const centre = (x + right) / 2 - size / 2;
				const spot = {
					corner: [right - size / 2, y - size / 2],
					label: name ? [name.x + 6, name.y - size / 2] : [x, y],
					above: [centre, y - size / 2],
					under: [centre, bottom + 3]
				}[badge]!;
				const dot = document.createElement('div');
				dot.textContent = String(number);
				const dotX = Math.min(Math.max(spot[0]!, clip.x + 3), clip.x + clip.width - size - 3);
				const dotY = Math.min(Math.max(spot[1]!, clip.y + 3), clip.y + clip.height - size - 3);
				dot.style.cssText = `position:absolute;left:${dotX}px;top:${dotY}px;width:${size}px;height:${size}px;border-radius:50%;background:${colour};color:#fff;font:700 13px/22px system-ui,sans-serif;text-align:center;box-shadow:0 0 0 2px ${halo}`;
				layer.append(dot);
			}
			document.documentElement.append(layer);
		},
		{ rings, clip, dark: test.info().project.name === 'dark' }
	);
	const png = await page.screenshot({ clip, animations: 'disabled' });
	await page.evaluate(() => document.querySelector('[data-docs-marks]')?.remove());
	await mkdir(OUTPUT, { recursive: true });
	await writeFile(join(OUTPUT, `${name}-${test.info().project.name}.webp`), await webp(page, png));
}

// The browser is the encoder, so the pictures need no other tool.
async function webp(page: Page, png: Buffer): Promise<Buffer> {
	const encoder = await page.context().newPage();
	try {
		const data = await encoder.evaluate(async (source) => {
			const image = await createImageBitmap(await (await fetch(source)).blob());
			const sheet = document.createElement('canvas');
			sheet.width = image.width;
			sheet.height = image.height;
			sheet.getContext('2d')!.drawImage(image, 0, 0);
			return sheet.toDataURL('image/webp', 0.86);
		}, `data:image/png;base64,${png.toString('base64')}`);
		return Buffer.from(data.slice(data.indexOf(',') + 1), 'base64');
	} finally {
		await encoder.close();
	}
}
