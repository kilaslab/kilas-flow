import { execFile } from 'node:child_process';
import { createHmac, randomBytes } from 'node:crypto';
import { mkdir, readFile, readdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { startServer, type E2EServer } from '../helpers/server';

// A small shop's backend made of workflows (shop-backend/): accounts, login
// with a token, workspaces, stock, orders, a payment callback, a cache and a
// nightly job, on a PostgreSQL and a Redis started here. The scenes show how it
// reads in the editor, what a caller gets, and how a request that failed is
// found, explained and run again.

const HERE = dirname(fileURLToPath(import.meta.url));
const OUTPUT = join(HERE, 'output');
const DOCS = join(HERE, 'shop-backend');
const run = promisify(execFile);

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

interface Shop {
	server: E2EServer;
	base: string;
	hook: string;
	ids: Record<string, string>;
	sql: (statement: string) => Promise<string>;
	close: () => Promise<void>;
}

async function container(image: string, port: number, args: string[] = []): Promise<{ id: string; port: string }> {
	const { stdout } = await run('docker', ['run', '-d', '--rm', '-p', `127.0.0.1::${port}`, ...args, image]);
	const id = stdout.trim();
	const mapped = await run('docker', ['port', id, `${port}/tcp`]);
	return { id, port: mapped.stdout.trim().split('\n')[0].split(':').pop()! };
}

async function api(baseURL: string, method: string, path: string, body?: unknown): Promise<any> {
	const answer = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: body === undefined ? {} : { 'content-type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await answer.text();
	expect(answer.ok, `${method} ${path}: ${answer.status} ${text}`).toBe(true);
	return text ? JSON.parse(text) : undefined;
}

async function openShop(execution: 'durable' | 'fast' = 'durable'): Promise<Shop> {
	const pg = await container('postgres:17-alpine', 5432, ['-e', 'POSTGRES_USER=shop', '-e', 'POSTGRES_PASSWORD=shop']);
	const redis = await container('redis:8-alpine', 6379);
	const stop = () => run('docker', ['rm', '-f', pg.id, redis.id]).then(() => undefined);
	let server: E2EServer | undefined;
	try {
		const sql = async (statement: string) => {
			// Over TCP: the socket answers during the image's first, temporary start.
			const { stdout } = await run('docker', ['exec', pg.id, 'psql', '-h', '127.0.0.1', '-U', 'shop', '-v', 'ON_ERROR_STOP=1', '-Atc', statement]);
			return stdout.trim();
		};
		await expect.poll(() => sql('SELECT 1').catch(() => ''), { timeout: 60_000 }).toBe('1');
		await sql(await readFile(join(DOCS, 'schema.sql'), 'utf8'));

		server = await startServer({ stubEndpoint: `127.0.0.1:${pg.port},127.0.0.1:${redis.port}` });
		const { baseURL } = server;
		const hook = randomBytes(24).toString('hex');
		const credential = async (name: string, type: string, fields: Record<string, string>) =>
			(await api(baseURL, 'POST', '/credentials', { name, type, fields })).id as string;
		const credentials: Record<string, string> = {
			postgres: await credential('Shop database', 'postgres', { host: '127.0.0.1', port: pg.port, database: 'shop', user: 'shop', password: 'shop', sslMode: 'disable' }),
			redis: await credential('Cache', 'redis', { host: '127.0.0.1', port: redis.port }),
			jwtAuth: await credential('App login', 'jwtAuth', { keyType: 'passphrase', algorithm: 'HS256', secret: randomBytes(32).toString('hex') }),
			hmacAuth: await credential('Payment provider', 'hmacAuth', {
				secret: hook,
				signatureHeader: 'X-Signature',
				algorithm: 'sha256',
				timestampHeader: 'X-Signature-Timestamp',
				tolerance: '300',
				signedContent: 'body'
			})
		};

		const ids: Record<string, string> = {};
		for (const file of (await readdir(DOCS)).filter((name) => name.endsWith('.json')).sort()) {
			const document = JSON.parse(await readFile(join(DOCS, file), 'utf8'));
			for (const node of document.nodes) {
				for (const slot of Object.keys(node.credentials ?? {})) node.credentials[slot] = credentials[slot];
				if (node.type === 'kilasflow.apiEndpoint' && execution === 'fast') node.parameters.options = { ...node.parameters.options, execution: 'fast' };
			}
			const created = await api(baseURL, 'POST', '/workflows', document);
			await api(baseURL, 'POST', `/workflows/${created.id}/activate`);
			ids[document.name] = created.id;
		}
		const base = `${baseURL}${(await api(baseURL, 'GET', '/endpoints')).baseUrl}/v1`;
		return { server, base, hook, ids, sql, close: async () => { await server!.close(); await stop(); } };
	} catch (error) {
		await server?.close();
		await stop();
		throw error;
	}
}

interface Answer {
	status: number;
	body: any;
	shown: string;
}

async function call(shop: Shop, method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<Answer> {
	const sent = body === undefined ? undefined : JSON.stringify(body);
	const answer = await fetch(`${shop.base}${path}`, {
		method,
		headers: { ...(sent ? { 'content-type': 'application/json' } : {}), ...headers },
		body: sent
	});
	const text = await answer.text();
	const flags = headers.authorization ? ` -H 'Authorization: Bearer $TOKEN'` : headers['x-signature'] ? ` -H 'X-Signature: …'` : '';
	return {
		status: answer.status,
		body: text ? JSON.parse(text) : undefined,
		shown: `$ curl -X ${method} https://api.example.com/v1${path}${flags}${sent ? ` -d '${sent}'` : ''}\nHTTP ${answer.status}  ${text}`
	};
}

function escape(text: string): string {
	return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

// signIn makes an account and a workspace with one product, and answers with
// everything a caller saw on the way.
async function signIn(shop: Shop, stock: number): Promise<{ auth: Record<string, string>; ws: number; log: Answer[] }> {
	const log: Answer[] = [];
	const say = async (want: number, ...args: Parameters<typeof call>) => {
		const answer = await call(...args);
		expect(answer.status, answer.shown).toBe(want);
		log.push(answer);
		return answer;
	};
	const account = { email: 'ana@example.com', password: 'correct horse battery' };
	await say(201, shop, 'POST', '/auth/signup', { ...account, name: 'Ana' });
	await say(409, shop, 'POST', '/auth/signup', { ...account, name: 'Ana' });
	await say(401, shop, 'POST', '/auth/login', { ...account, password: 'a guess' });
	const login = await say(200, shop, 'POST', '/auth/login', account);
	login.shown = login.shown.replace(login.body.token, `${login.body.token.slice(0, 20)}…`);
	const auth = { authorization: `Bearer ${login.body.token}` };
	const ws = (await say(201, shop, 'POST', '/workspaces', { name: 'Tea house' }, auth)).body.id as number;
	await say(201, shop, 'POST', `/workspaces/${ws}/products`, { sku: 'TEA-250', name: 'Black tea', price: 45000, stock }, auth);
	return { auth, ws, log };
}

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');

async function openWorkflow(page: Page, shop: Shop, name: string): Promise<void> {
	await page.goto(`${shop.server.baseURL}/app/workflows/${shop.ids[name]}`);
	await expect(canvas(page).locator('.svelte-flow__node').first()).toBeVisible();
}

test('50 a backend made of workflows', async ({ page }) => {
	test.setTimeout(180_000);
	const shop = await openShop('fast');
	try {
		await openWorkflow(page, shop, 'POST /auth/login');
		await shoot(page, '50-backend-login');
		await canvas(page).locator('.svelte-flow__node').filter({ hasText: 'Sign token' }).first().dblclick();
		await expect(page.getByTestId('node-view')).toBeVisible();
		await page.waitForTimeout(800);
		await shoot(page, '51-backend-sign-token');

		await openWorkflow(page, shop, 'POST /workspaces/:ws/orders');
		await shoot(page, '52-backend-order');
		await canvas(page).locator('.svelte-flow__node').filter({ hasText: 'Request' }).first().dblclick();
		// The option this scene is about, which says what it gives up.
		const setting = page.getByTestId('node-view').getByText('Execution', { exact: true });
		await setting.evaluate((element) => element.scrollIntoView({ block: 'center' }));
		await expect(page.getByTestId('node-view').getByText('a crash loses the requests in flight')).toBeVisible();
		await page.waitForTimeout(800);
		await shoot(page, '53-backend-fast-endpoint');

		// Sixty callers at once for twenty-five in stock.
		const { auth, ws, log } = await signIn(shop, 25);
		const orders = await Promise.all(
			Array.from({ length: 60 }, () => call(shop, 'POST', `/workspaces/${ws}/orders`, { items: [{ sku: 'TEA-250', qty: 1 }] }, auth))
		);
		const placed = orders.filter((order) => order.status === 201);
		const refused = orders.filter((order) => order.status === 409);
		expect(placed).toHaveLength(25);
		expect(refused).toHaveLength(35);
		// The workflow told a check of the database from an outage by its name.
		expect(new Set(refused.map((order) => order.body.error))).toEqual(new Set(['Out of stock.']));
		expect(await shop.sql('SELECT stock FROM products')).toBe('0');
		log.push(placed[0], refused[0]);
		log[log.length - 1].shown += '\n\n# 60 of these at the same moment, 25 in stock: 25 placed, 35 refused, stock 0';

		const event = { id: 'evt_1', orderId: placed[0].body.id, amount: placed[0].body.total };
		const sentAt = String(Math.floor(Date.now() / 1000));
		const signature = createHmac('sha256', shop.hook).update(`${sentAt}.${JSON.stringify(event)}`).digest('hex');
		const signed = { 'x-signature': signature, 'x-signature-timestamp': sentAt };
		for (let time = 0; time < 2; time++) {
			const paid = await call(shop, 'POST', '/payments/webhook', event, signed);
			expect([200, 202], paid.shown).toContain(paid.status);
			log.push(paid);
		}
		expect(await shop.sql("SELECT count(*) FROM orders WHERE status = 'paid'")).toBe('1');

		await page.setContent(
			`<!doctype html><html><head><style>
			body{margin:0;padding:24px 32px;background:#0f1115;color:#d7dae0;font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace}
			pre{margin:0 0 12px;white-space:pre-wrap;word-break:break-all}
			</style></head><body>${log.map((answer) => `<pre>${escape(answer.shown)}</pre>`).join('')}</body></html>`
		);
		await shoot(page, '54-backend-calls');
	} finally {
		await shop.close();
	}
});

test('55 a request that failed, found, explained and run again', async ({ page }) => {
	test.setTimeout(180_000);
	const shop = await openShop();
	try {
		const { auth, ws } = await signIn(shop, 25);
		const products = `/workspaces/${ws}/products`;
		// The mistake: a column renamed while a workflow still reads the old name.
		await shop.sql('ALTER TABLE products RENAME COLUMN price TO price_cents');
		const broken = await call(shop, 'GET', products, undefined, auth);
		expect(broken.status).toBeGreaterThanOrEqual(500);

		const requests = async () => (await api(shop.server.baseURL, 'GET', '/endpoints/requests')).items as Array<Record<string, any>>;
		await expect.poll(async () => (await requests()).find((item) => item.status >= 500)?.executionId ?? '', { timeout: 20_000 }).not.toBe('');
		const failed = (await requests()).find((item) => item.status >= 500)!.executionId as string;

		await page.goto(`${shop.server.baseURL}/apis`);
		await expect(page.getByText('/v1/workspaces/:ws/products').first()).toBeVisible();
		await page.locator(`a[href="/executions/${failed}"]`).first().scrollIntoViewIfNeeded();
		await shoot(page, '55-failed-request-log');

		await page.locator(`a[href="/executions/${failed}"]`).first().click();
		await expect(page.getByRole('alert')).toContainText('price');
		const step = page.locator('.svelte-flow__node').filter({ hasText: 'Read products' }).first();
		await step.click();
		await shoot(page, '56-failed-request-run');

		// Put right, the same request runs again from its record.
		await shop.sql('ALTER TABLE products RENAME COLUMN price_cents TO price');
		await page.getByTestId('retry-execution').click();
		await page.getByRole('menuitem').first().click();
		await expect(page.getByTestId('retry-of').getByRole('link')).toHaveAttribute('href', `/executions/${failed}`);
		await expect(page.getByText('Succeeded').first()).toBeVisible();
		await shoot(page, '57-failed-request-retried');
	} finally {
		await shop.close();
	}
});
