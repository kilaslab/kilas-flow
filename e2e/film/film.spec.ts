import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

import { test as base, expect, type Page } from '@playwright/test';

import { ordersApiDocument } from '../fixtures/api-endpoints';
import { addColumn, createDatastore, insertRow } from '../fixtures/datastore';
import { agentChatDocument, publishChat, startPageHost, startScriptedModel, widgetHostPage } from '../helpers/chat';
import { createWorkflow } from '../helpers/seed';
import { startServer, type E2EServer } from '../helpers/server';
import { API, expr, node, ORDERS, ordersFlow, shopAssistant, wire } from './flows';
import { pageKit, Recorder, settle, sleep, still } from './recorder';

// The demo shop's own API, on a name /etc/hosts points at loopback, so the
// canvas reads like a real integration. Everything here is made up.
process.env.KILASFLOW_FILM_OUTBOUND = '1';

let shop: Server;
let delay = { api: 0, model: 0, chunk: 0 };
const ANSWER = [
	'Yes, ', 'Toraja ', 'is ', 'in ', 'stock: ', '**18 ', 'bags ', 'of ', '250 g**, ', 'roasted ', 'this ', 'Monday.\n\n',
	'Order ', 'before ', '3 pm ', 'and ', 'it ', 'ships ', 'today. ', 'Shall ', 'I ', 'set ', 'one ', 'aside ', 'for ', 'you?'
];

const test = base.extend<{ kf: E2EServer }>({
	kf: async ({}, use) => {
		const kf = await startServer({ stubEndpoint: 'api.kopikilas.example:80' });
		await use(kf);
		await kf.close();
	}
});

test.beforeEach(async ({ page }) => {
	await page.addInitScript(pageKit);
	await page.addInitScript((theme) => localStorage.setItem('kilasflow.theme', theme), process.env.FILM_THEME ?? 'dark');
	delay = { api: 0, model: 0, chunk: 0 };
});

test.beforeAll(async () => {
	shop = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', async () => {
			const path = new URL(request.url ?? '/', API).pathname;
			const json = (value: unknown) => {
				response.writeHead(200, { 'content-type': 'application/json' });
				response.end(JSON.stringify(value));
			};
			if (path.includes('chat/completions')) {
				const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
				const answered = (body.messages ?? []).some((message: { role?: string }) => message.role === 'tool');
				await sleep(delay.model);
				const tool = [{ index: 0, id: 'call_1', type: 'function', function: { name: 'check_stock', arguments: '{}' } }];
				if (body.stream !== true) {
					json({
						choices: [
							answered
								? { message: { role: 'assistant', content: ANSWER.join('') }, finish_reason: 'stop' }
								: { message: { role: 'assistant', tool_calls: tool }, finish_reason: 'tool_calls' }
						],
						usage: { prompt_tokens: 212, completion_tokens: 41, total_tokens: 253 }
					});
					return;
				}
				response.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
				const frame = (payload: unknown) => response.write(`data: ${JSON.stringify(payload)}\n\n`);
				if (!answered) frame({ choices: [{ index: 0, delta: { role: 'assistant', tool_calls: tool } }] });
				else
					for (const part of ANSWER) {
						frame({ choices: [{ index: 0, delta: { role: 'assistant', content: part } }] });
						await sleep(delay.chunk);
					}
				frame({ choices: [{ index: 0, delta: {}, finish_reason: answered ? 'stop' : 'tool_calls' }], usage: { prompt_tokens: 212, completion_tokens: 41, total_tokens: 253 } });
				response.end('data: [DONE]\n\n');
				return;
			}
			await sleep(delay.api);
			if (path === '/orders') json(ORDERS);
			else if (path === '/stock') json({ product: 'Toraja', size: '250 g', bags: 18, roasted: 'Monday' });
			else json({ ok: true, queued: true });
		});
	});
	shop.listen(80, '127.0.0.1');
	await once(shop, 'listening');
});

test.afterAll(async () => {
	shop.closeAllConnections();
	shop.close();
});

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const graphNode = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
async function centre(page: Page, locator: ReturnType<Page['locator']>): Promise<{ x: number; y: number }> {
	const box = await locator.boundingBox();
	if (!box) throw new Error('no box');
	return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

async function openAssistant(page: Page, kf: E2EServer): Promise<void> {
	const workflow = await createWorkflow(kf.baseURL, shopAssistant());
	await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'agent')).toBeVisible();
	await page.getByTestId('workflow-chat-button').click();
	await expect(page.getByTestId('workflow-chat-input')).toBeVisible();
	await page.getByTestId('workflow-canvas').focus();
	await page.keyboard.press('1');
	await settle(page);
}
const QUESTION = 'Is the Toraja still in stock?';

test.describe('macro', () => {
	test.use({ deviceScaleFactor: 2 });

	test('chat typing, close', async ({ page, kf }) => {
		await openAssistant(page, kf);
		const input = page.getByTestId('workflow-chat-input');
		await input.focus();
		const rec = new Recorder(page, 'chat-type', 10);
		await rec.begin({ x: 1100, y: 300 });
		await rec.hold(0.35);
		await rec.type(QUESTION, 0.075);
		rec.mark('typed');
		await rec.hold(0.9);
		await rec.end();
	});

	test('node picker', async ({ page, kf }) => {
		const workflow = await createWorkflow(kf.baseURL, ordersFlow());
		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
		await expect(graphNode(page, 'vip')).toBeVisible();
		await graphNode(page, 'vip').click();
		await page.keyboard.press('Tab');
		const picker = page.getByTestId('node-picker');
		await expect(picker.getByRole('option').first()).toBeVisible();
		await settle(page);
		await still(page, 'picker-open');
		const list = picker.getByRole('listbox');
		await list.evaluate((element) => (element.scrollTop = 520));
		await settle(page);
		const box = (await list.boundingBox())!;
		const rec = new Recorder(page, 'picker', 30);
		await rec.begin({ x: box.x + box.width * 0.62, y: box.y + 120 });
		rec.mark('scroll');
		const t0 = Date.now();
		const span = 2.6 * 1000; // page time, which the recorder slows
		await list.evaluate(async (element, duration) => {
			const w = window as any;
			const start = performance.now();
			await new Promise<void>((done) => {
				const step = () => {
					const u = Math.min(1, (performance.now() - start) / duration);
					element.scrollTop = 520 + 400 * (u < 0.15 ? (u * u) / 0.3 : u - 0.075);
					if (u < 1) requestAnimationFrame(step);
					else done();
				};
				step();
				void w;
			});
		}, span);
		console.log(`picker scroll took ${Date.now() - t0} ms`);
		await rec.hold(0.15);
		rec.mark('search');
		await rec.type('whatsapp', 0.07);
		await rec.hold(1.5);
		await rec.end();
	});

	test('node view, items paired', async ({ page, kf }) => {
		const workflow = await createWorkflow(kf.baseURL, ordersFlow());
		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
		await expect(graphNode(page, 'price')).toBeVisible();
		await page.getByTestId('toolbar-run').click();
		await expect(graphNode(page, 'log').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
		await graphNode(page, 'price').dblclick();
		const view = page.getByTestId('node-view');
		await expect(view).toBeVisible();
		await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'Table' }).click();
		await view.locator('[data-node-view-column="out"]').getByRole('radio', { name: 'Table' }).click();
		const rows = (side: 'in' | 'out') => view.locator(`[data-node-view-column="${side}"]`).getByTestId('run-table').locator('tbody tr');
		await expect(rows('out')).toHaveCount(6);
		await settle(page, 1500);
		const first = await centre(page, rows('in').nth(0));
		const last = await centre(page, rows('in').nth(4));
		const rec = new Recorder(page, 'node-view', 34);
		await rec.begin({ x: first.x, y: first.y - 40 });
		await rec.hold(0.3);
		await rec.glide(first.x + 12, last.y, 3.4);
		await rec.hold(1.6);
		await rec.end();
		await still(page, 'node-view-still');
	});

	test('api monitoring', async ({ page, kf }) => {
		await page.setViewportSize({ width: 960, height: 660 });
		const v1 = async (method: string, path: string, body?: unknown) => {
			const response = await fetch(`${kf.baseURL}/api/v1${path}`, {
				method,
				headers: body === undefined ? {} : { 'content-type': 'application/json' },
				body: body === undefined ? undefined : JSON.stringify(body)
			});
			const text = await response.text();
			if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
			return text ? JSON.parse(text) : undefined;
		};
		const doc = ordersApiDocument() as any;
		delete doc.nodes[0].parameters.options.rateLimit;
		// Each route asks the shop's own API first, as a real one would.
		delay = { api: 9, model: 0, chunk: 0 };
		doc.nodes.push(node('ask', 'Ask the shop', 'httpRequest', 160, 0, { method: 'GET', url: `${API}/shop` }));
		doc.connections = [wire('place', 'main', 'ask'), wire('ask', 'main', 'respond')];
		doc.nodes[1].parameters.responseBodyJSON.value = doc.nodes[1].parameters.responseBodyJSON.value.replaceAll('$json.', "$('Place order').item.json.");
		const place = await createWorkflow(kf.baseURL, doc);
		await v1('POST', `/workflows/${place.id}/activate`);
		for (const [name, path, message] of [
			['Track an order', '/orders/:orderId', '{{ JSON.stringify({ orderId: $("Track an order").item.json.params.orderId, status: "roasting" }) }}'],
			['List beans', '/beans', '{{ JSON.stringify([{ name: "Toraja", bags: 18 }, { name: "Flores", bags: 42 }]) }}']
		] as const) {
			const created = await createWorkflow(kf.baseURL, {
				schemaVersion: 1,
				name,
				nodes: [
					node('in', name, 'apiEndpoint', 0, 0, { method: 'GET', version: 'v1', path, summary: name, responseMode: 'responseNode' }),
					node('ask', 'Ask the shop', 'httpRequest', 160, 0, { method: 'GET', url: `${API}/shop` }),
					node('out', 'Respond', 'respondToWebhook', 320, 0, { respondWith: 'json', responseCode: 200, responseBodyJSON: expr(message) })
				],
				connections: [wire('in', 'main', 'ask'), wire('ask', 'main', 'out')],
				settings: {}
			} as any);
			await v1('POST', `/workflows/${created.id}/activate`);
		}
		const listed = await v1('GET', '/endpoints');
		const token = (await v1('POST', '/endpoint-keys', { name: 'storefront' })).token as string;
		const root = `${kf.baseURL}${listed.baseUrl}/v1`;
		const call = async (method: string, path: string, body?: unknown, key = true) => {
			const response = await fetch(`${root}${path}`, {
				method,
				headers: { ...(key ? { 'x-api-key': token } : {}), ...(body ? { 'content-type': 'application/json' } : {}) },
				body: body ? JSON.stringify(body) : undefined
			});
			await response.text();
			return response.status;
		};
		const seen: Record<string, number> = {};
		const count = (status: number) => (seen[status] = (seen[status] ?? 0) + 1);
		for (let i = 0; i < 46; i += 1) count(await call('POST', '/stores/7/orders', { sku: i % 19 === 7 ? 'x' : `BEAN-${100 + i}`, quantity: 1 + (i % 5) }));
		for (let i = 0; i < 128; i += 1) count(await call('GET', `/orders/KK-${2000 + i}`));
		for (let i = 0; i < 212; i += 1) count(await call('GET', '/beans'));
		count(await call('POST', '/stores/7/orders', { sku: 'BEAN-200', quantity: 2 }, false));
		for (const [sku, quantity] of [['TORAJA-250', 2], ['FLORES-1KG', 1], ['GAYO-500', 3]] as const) {
			count(await call('POST', '/stores/7/orders', { sku, quantity }));
			count(await call('GET', '/beans'));
		}
		console.log(`FILM api statuses ${JSON.stringify(seen)}`);
		await sleep(2500);
		await page.goto(`${kf.baseURL}/apis`);
		await expect(page.getByText('/v1/stores/:storeId/orders').first()).toBeVisible();
		await still(page, 'api-monitoring');
		await page.setViewportSize({ width: 1200, height: 750 });
		await still(page, 'api-monitoring-wide');
	});

	test('data table', async ({ page, kf }) => {
		const store = await createDatastore(kf.baseURL, 'Customers');
		await addColumn(kf.baseURL, store.id, 'company', 'string');
		await addColumn(kf.baseURL, store.id, 'city', 'string');
		await addColumn(kf.baseURL, store.id, 'orders', 'number');
		const rows: Array<[string, string, number]> = [
			['Warung Sari', 'Ubud', 42], ['Toko Makmur', 'Surabaya', 87], ['Kopi Senja', 'Bandung', 65], ['Batik Lestari', 'Solo', 91],
			['Bengkel Jaya', 'Malang', 23], ['Laundry Bersih', 'Jakarta', 74], ['Rumah Teh', 'Bogor', 58], ['Kedai Pagi', 'Yogyakarta', 110],
			['Roti Hangat', 'Semarang', 36], ['Dapur Ibu', 'Denpasar', 69], ['Studio Rana', 'Medan', 17], ['Toko Kelontong Asri', 'Makassar', 48]
		];
		for (const [company, city, orders] of rows) await insertRow(kf.baseURL, store.id, { company, city, orders });
		await page.goto(`${kf.baseURL}/datastores/${store.id}`);
		await expect(page.getByRole('heading', { name: 'Customers' })).toBeVisible();
		const header = page.getByRole('button', { name: /sort.*orders/i });
		await header.click();
		await header.click();
		await still(page, 'data-table');
	});

	test('chat widget on a shop page', async ({ page }) => {
		const model = await startScriptedModel();
		model.script = () => [
			'Yes! ', 'You ', 'can ', '**pause ', 'or ', 'skip** ', 'a ', 'month ', 'from ', 'your ', 'account. ', 'Your ', 'next ', 'bag ', 'ships ', 'on ', 'the ', '1st, ', 'so ', 'you ', 'have ', 'until ', 'then.'
		];
		process.env.KILASFLOW_FILM_OUTBOUND = '';
		const kf = await startServer({ stubEndpoint: model.endpoint });
		process.env.KILASFLOW_FILM_OUTBOUND = '1';
		const host = await startPageHost();
		try {
			const chat = await publishChat(
				kf.baseURL,
				agentChatDocument('Kopi Kilas assistant', { mode: 'webhook', options: { allowedOrigins: host.origin, responseMode: 'streaming' } }, { baseURL: model.baseURL, stream: true })
			);
			const url = host.serve(
				'/',
				widgetHostPage({
					instance: kf.baseURL,
					title: 'Kopi Kilas',
					body: SHOP_PAGE,
					chat: {
						webhookUrl: chat.url,
						mode: 'window',
						theme: 'light',
						enableStreaming: true,
						initialMessages: ['Hi! Questions about beans or your subscription?'],
						i18n: { title: 'Kopi Kilas', subtitle: 'We reply in a few seconds' }
					}
				})
			);
			await page.emulateMedia({ colorScheme: 'light' });
			await page.goto(url);
			await page.getByRole('button', { name: 'Open chat' }).click();
			await page.locator('textarea.kf-input').focus();
			await settle(page, 1200);
			const rec = new Recorder(page, 'widget', 10);
			model.chunkDelayMs = 0.05 * 1000 * 10;
			await rec.begin({ x: 640, y: 640 });
			await rec.hold(0.25);
			await rec.type('Can I skip next month?', 0.06);
			await rec.hold(0.25);
			rec.mark('send');
			await page.keyboard.press('Enter');
			await expect(page.locator('.kf-message[data-role="bot"][data-status="done"]').last()).toContainText('until then', { timeout: 120_000 });
			rec.mark('answered');
			await rec.hold(1.6);
			await rec.end();
		} finally {
			await kf.close();
			await model.close();
			await host.close();
		}
	});
});

const SHOP_PAGE = `
<style>
	body { margin: 0; font-family: 'Inter', system-ui, -apple-system, 'Segoe UI', sans-serif; color: #1f2937; background: #fafaf9; }
	header { display: flex; align-items: center; justify-content: space-between; padding: 20px 64px; border-bottom: 1px solid #e7e5e4; background: #fff; }
	header strong { font-size: 20px; }
	nav a { margin-left: 28px; color: #57534e; text-decoration: none; }
	.hero { padding: 88px 64px 56px; max-width: 760px; }
	.hero h1 { font-size: 48px; line-height: 1.1; margin: 0 0 20px; }
	.hero p { font-size: 19px; line-height: 1.6; color: #57534e; margin: 0 0 28px; }
	.hero a { display: inline-block; padding: 14px 22px; border-radius: 10px; background: #0f766e; color: #fff; text-decoration: none; font-weight: 600; }
	.cards { display: grid; grid-template-columns: repeat(3, minmax(0, 260px)); gap: 20px; padding: 0 64px; }
	.card { background: #fff; border: 1px solid #e7e5e4; border-radius: 14px; padding: 20px; }
	.card h2 { font-size: 17px; margin: 0 0 8px; }
	.card p { margin: 0; color: #57534e; line-height: 1.5; }
</style>
<header><strong>Kopi Kilas</strong><nav><a href="#">Beans</a><a href="#">Subscriptions</a><a href="#">Wholesale</a></nav></header>
<section class="hero"><h1>Fresh-roasted beans, at your door every month.</h1>
<p>Single-origin coffee from Bali, Flores and Toraja, roasted to order and shipped within two days.</p><a href="#">Start a subscription</a></section>
<section class="cards"><div class="card"><h2>Roasted to order</h2><p>Every bag is roasted the week it ships.</p></div>
<div class="card"><h2>Pause any time</h2><p>Skip a month or change beans from your account.</p></div>
<div class="card"><h2>Free shipping</h2><p>On every subscription across Indonesia.</p></div></section>`;

test('chat run, wide', async ({ page, kf }) => {
	await page.setViewportSize({ width: 960, height: 660 });
	await openAssistant(page, kf);
	await page.getByTestId('workflow-chat-input').fill(QUESTION);
	await settle(page);
	const rate = 5;
	delay = { api: 0.55 * 1000 * rate, model: 0.6 * 1000 * rate, chunk: 0.045 * 1000 * rate };
	const send = await centre(page, page.getByTestId('workflow-chat-send'));
	const rec = new Recorder(page, 'chat-run', rate);
	await rec.begin({ x: send.x - 160, y: send.y - 90 });
	await rec.glide(send.x, send.y, 0.5);
	rec.mark('send');
	await page.mouse.down();
	await page.mouse.up();
	await rec.hold(0.2);
	await rec.glide(send.x + 60, send.y - 150, 0.6);
	await expect(page.getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')).toContainText('set one aside', { timeout: 120_000 });
	rec.mark('answered');
	await rec.hold(2);
	await rec.end();
	await still(page, 'chat-run-done');
	await page.setViewportSize({ width: 1200, height: 750 });
	await page.getByTestId('workflow-canvas').focus();
	await page.keyboard.press('1');
	await still(page, 'chat-run-done-wide');
});

for (const [name, width, height] of [['chat-run-done', 960, 660], ['chat-run-done-wide', 1200, 750]] as const)
	test(`chat still ${name}`, async ({ page, kf }) => {
		await page.setViewportSize({ width, height });
		delay = { api: 120, model: 700, chunk: 25 };
		await openAssistant(page, kf);
		await page.getByTestId('workflow-chat-input').fill(QUESTION);
		await page.getByTestId('workflow-chat-send').click();
		await expect(page.getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')).toContainText('set one aside', { timeout: 60_000 });
		await page.waitForTimeout(1200);
		const close = page.getByRole('button', { name: /dismiss|close/i }).filter({ visible: true });
		console.log(`FILM closers ${JSON.stringify(await close.evaluateAll((all) => all.map((one) => one.getAttribute('aria-label') ?? one.textContent)))}`);
		await page.getByTestId('workflow-canvas').getByRole('button', { name: /^(Dismiss|Close)/ }).first().click({ timeout: 3000 }).catch(() => close.first().click({ timeout: 3000 }));
		await page.getByTestId('workflow-canvas').focus();
		await page.keyboard.press('1');
		await page.mouse.move(width - 4, 80);
		await still(page, name);
	});

test('orders run, wide', async ({ page, kf }) => {
	const workflow = await createWorkflow(kf.baseURL, ordersFlow());
	await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'log')).toBeVisible();
	await page.getByTestId('workflow-canvas').focus();
	await page.keyboard.press('1');
	await settle(page, 1200);
	await still(page, 'orders-idle');
	const rate = 5;
	delay = { api: 0.21 * 1000 * rate, model: 0, chunk: 0 };
	const run = await centre(page, page.getByTestId('toolbar-run'));
	const rec = new Recorder(page, 'orders-run', rate);
	await rec.begin({ x: run.x - 140, y: run.y + 130 });
	await rec.glide(run.x, run.y, 0.55);
	rec.mark('run');
	await page.mouse.down();
	await page.mouse.up();
	await rec.hold(0.15);
	await rec.glide(run.x - 40, run.y + 210, 0.8);
	await expect(graphNode(page, 'log').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded', { timeout: 120_000 });
	rec.mark('done');
	await rec.hold(2.2);
	await rec.end();
	await still(page, 'orders-done');
	const state = await fetch(`${kf.baseURL}/api/v1/workflows/${workflow.id}`);
	console.log(`FILM orders ${state.status}`);
});

test('api reference', async ({ page }) => {
	const { publishOrdersApi } = await import('../fixtures/api-endpoints');
	const api = await publishOrdersApi({ publicDocs: true });
	try {
		await page.goto(`${api.server.baseURL.replace('127.0.0.1', 'flows.kopikilas.example')}${api.baseUrl}/docs`);
		await expect(page.getByText('Place an order').first()).toBeVisible();
		await page.getByText('Place an order').first().click();
		await settle(page, 2000);
		await still(page, 'api-reference');
	} finally {
		await api.server.close();
	}
});

// Not for the site: how a run that waits on an approval with a time limit looks.
test('approval page', async ({ page, kf }) => {
	const workflow = await createWorkflow(kf.baseURL, {
		schemaVersion: 1,
		name: 'Refund approval',
		nodes: [
			node('start', 'Manual Trigger', 'manual', 0, 0),
			node('ask', 'Manager approves', 'wait', 280, 0, { resume: 'form', limitWaitTime: true, limitType: 'afterTimeInterval', limitAmount: 2, limitUnit: 'hours' }),
			node('after', 'Refund', 'set', 560, 0, { mode: 'raw', jsonOutput: expr('{{ { approved: $json.approved } }}') })
		],
		connections: [wire('start', 'main', 'ask'), wire('ask', 'main', 'after')],
		settings: {}
	});
	const api = async (method: string, path: string, body?: unknown) =>
		(await fetch(`${kf.baseURL}/api/v1${path}`, { method, headers: { 'content-type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) })).json();
	const run = await api('POST', `/workflows/${workflow.id}/run`, {});
	let state: any;
	for (let i = 0; i < 40; i += 1) {
		state = await api('GET', `/executions/${run.id}`);
		if (state.status === 'waiting') break;
		await sleep(250);
	}
	console.log(`FILM approval ${state.status} ${Boolean(state.approvalUrl)}`);
	await page.goto(`${kf.baseURL}/executions/${run.id}`);
	await settle(page, 1500);
	await still(page, 'approval-run');
	await page.goto(new URL(state.approvalUrl, kf.baseURL).toString());
	await settle(page, 1500);
	await still(page, 'approval-page');
	await page.getByRole('button', { name: 'Approve' }).click();
	await settle(page, 1200);
	await still(page, 'approval-done');
	await page.goto(`${kf.baseURL}/executions/${run.id}`);
	await settle(page, 1500);
	await still(page, 'approval-after');
	console.log(`FILM approval after ${JSON.stringify((await api('GET', `/executions/${run.id}`)).output)}`);
});
