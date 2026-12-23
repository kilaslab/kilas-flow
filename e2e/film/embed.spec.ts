import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { mkdir } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect, type Browser, type FrameLocator, type Page } from '@playwright/test';

import { freePort, operatorKey, startServer, type E2EServer } from '../helpers/server';
import { pageKit, Recorder, sleep, still } from './recorder';
import { expr, node, wire } from './flows';
import { provisionTenants } from '../../examples/provision.mjs';

// FEAT-q4vx8m. The example host apps under examples/ (Next.js with
// @kilaslab/flow-react, SvelteKit with @kilaslab/flow-svelte), each run as a
// production build against a real KilasFlow binary with authentication on:
// the operator key creates the two tenants exactly as examples/setup.mjs does,
// and the app holds only the tenant keys. One server and one app per example.
//
// The apps are built beforehand (`make examples-check`, which `make
// test-examples` runs first); this spec only starts them. Each scene is also saved to e2e/examples/output/ for the showcase.

const repo = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');
const output = join(repo, 'e2e', 'examples', 'output');

interface ExampleApp {
	name: 'nextjs' | 'sveltekit';
	dir: string;
	command: (port: number) => string[];
	env: (port: number) => Record<string, string>;
}

const APPS: ExampleApp[] = [
	{
		name: 'nextjs',
		dir: join(repo, 'examples', 'nextjs'),
		command: (port) => ['node_modules/next/dist/bin/next', 'start', '--port', String(port), '--hostname', '127.0.0.1'],
		env: () => ({})
	},
	{
		name: 'sveltekit',
		dir: join(repo, 'examples', 'sveltekit'),
		command: () => ['build'],
		env: (port) => ({ PORT: String(port), HOST: '127.0.0.1', ORIGIN: `http://127.0.0.1:${port}` })
	}
];

interface Running {
	server: E2EServer;
	app: ChildProcess;
	appUrl: string;
	logs: string[];
	keys: Record<string, string>;
}

async function startExample(example: ExampleApp): Promise<Running> {
	const port = await freePort();
	const appUrl = `http://127.0.0.1:${port}`;
	const key = operatorKey();
	// The app's origin is the one origin this KilasFlow lets frame the editor.
	const server = await startServer({ operatorKey: key, allowedOrigin: appUrl });
	const logs: string[] = [];
	const keys: Record<string, string> = {};
	let app: ChildProcess | undefined;
	try {
		app = await spawnApp(example, port, appUrl, server, key, logs, keys);
		return { server, app, appUrl, logs, keys };
	} catch (error) {
		// A start that fails stops what it started: afterAll has nothing to stop.
		await stopExample({ server, app });
		throw error;
	}
}

async function spawnApp(example: ExampleApp, port: number, appUrl: string, server: E2EServer, key: string, logs: string[], shared: Record<string, string>): Promise<ChildProcess> {
	const keys = await provisionTenants({ baseUrl: server.baseURL, operatorKey: key });
	Object.assign(shared, keys);
	const [program, ...args] = [process.execPath, ...example.command(port)];
	const app = spawn(program!, args, {
		cwd: example.dir,
		env: {
			...process.env,
			NODE_ENV: 'production',
			KILASFLOW_URL: server.baseURL,
			KILASFLOW_PUBLIC_URL: server.baseURL,
			APP_ORIGIN: appUrl,
			SESSION_SECRET: randomBytes(32).toString('base64url'),
			ACME_API_KEY: keys.acme!,
			BIRCH_API_KEY: keys.birch!,
			...example.env(port)
		},
		stdio: ['ignore', 'pipe', 'pipe']
	});
	app.stdout?.on('data', (chunk: Buffer) => logs.push(chunk.toString()));
	app.stderr?.on('data', (chunk: Buffer) => logs.push(chunk.toString()));
	for (let attempt = 0; ; attempt += 1) {
		if (app.exitCode !== null) throw new Error(`${example.name} exited before it served:\n${logs.join('')}`);
		try {
			const response = await fetch(`${appUrl}/login`, { signal: AbortSignal.timeout(2_000) });
			if (response.ok) break;
		} catch {
			// Not listening yet.
		}
		if (attempt > 120) {
			app.kill('SIGKILL');
			throw new Error(`${example.name} did not serve /login:\n${logs.join('')}`);
		}
		await new Promise((resolveDelay) => setTimeout(resolveDelay, 250));
	}
	return app;
}

async function stopExample(running: { server: E2EServer; app?: ChildProcess } | undefined): Promise<void> {
	if (!running) return;
	const { app } = running;
	if (app && app.exitCode === null) {
		app.kill('SIGTERM');
		await Promise.race([once(app, 'exit'), new Promise((resolveDelay) => setTimeout(resolveDelay, 5_000))]);
		if (app.exitCode === null) app.kill('SIGKILL');
	}
	await running.server.close();
}

async function signIn(browser: Browser, appUrl: string, user: 'ana' | 'vic' | 'bima'): Promise<Page> {
	const page = await browser.newPage({ viewport: { width: 1200, height: 750 }, deviceScaleFactor: 2 });
	await page.addInitScript(pageKit);
	await page.goto(`${appUrl}/login`);
	await page.getByTestId(`login-${user}`).click();
	await page.waitForURL(/\/automations$/);
	return page;
}

const frame = (page: Page, surface: 'editor' | 'executions' | 'datastore') => page.frameLocator(`[data-kilasflow="${surface}"] iframe`);
const readOnly = (surface: FrameLocator) => surface.getByText('Read only', { exact: true }).filter({ visible: true }).first();



// What each customer built in its own editor: a branch, two calls to the host's API, a table row.
const WORDS = {
	acme: { name: 'Ship new orders', ws: 'acme-ops', order: 'Order created', big: 'Over $100?', a: 'Book a courier', b: 'Print a post label', save: 'Save to orders', tell: 'Tell the customer', payload: { orderId: 'AC-4417', customer: 'Sari', total: 128 } },
	birch: { name: 'Kirim pesanan baru', ws: 'birch-ops', order: 'Pesanan masuk', big: 'Di atas $100?', a: 'Pesan kurir', b: 'Cetak label pos', save: 'Simpan ke pesanan', tell: 'Kabari pelanggan', payload: { orderId: 'BB-2093', customer: 'Dewi', total: 34 } }
} as const;

function shipping(slug: 'acme' | 'birch', table: string) {
	const w = WORDS[slug];
	const call = (id: string, name: string, x: number, y: number, path: string) => node(id, name, 'httpRequest', x, y, { method: 'POST', url: `http://api.orderly.example${path}` });
	const from = (field: string) => expr(`{{ $('${w.order}').item.json.payload.${field} }}`);
	return {
		schemaVersion: 1,
		name: w.name,
		settings: {},
		metadata: { 'orderly:workspace': w.ws },
		nodes: [
			node('order', w.order, 'hostEvent', 0, 100, { events: ['order.created'] }),
			node('big', w.big, 'if', 190, 100, {
				conditions: { combinator: 'and', options: { caseSensitive: true }, conditions: [{ leftValue: expr('{{ $json.payload.total }}'), operator: { type: 'number', operation: 'gte' }, rightValue: '100' }] }
			}),
			call('a', w.a, 400, 0, '/couriers'),
			call('b', w.b, 400, 200, '/labels'),
			node('save', w.save, 'datastore', 610, 100, {
				resource: 'row',
				operation: 'insert',
				dataTableId: { __rl: true, mode: 'id', value: table },
				columns: { mappingMode: 'defineBelow', value: { orderId: from('orderId'), customer: from('customer'), total: from('total') } }
			}),
			call('tell', w.tell, 800, 100, '/messages')
		],
		connections: [wire('order', 'main', 'big'), wire('big', 'true', 'a'), wire('big', 'false', 'b'), wire('a', 'main', 'save'), wire('b', 'main', 'save'), wire('save', 'main', 'tell')]
	};
}

test('two customers of one SaaS, each in its own brand', async ({ browser }) => {
	process.env.KILASFLOW_FILM_OUTBOUND = '1';
	let delay = 0;
	const api = createServer((request, response) => {
		request.resume();
		request.on('end', async () => (await sleep(delay), response).writeHead(200, { 'content-type': 'application/json' }).end('{"ok":true}'));
	}).listen(80, '127.0.0.1');
	await once(api, 'listening');
	const running = await startExample(APPS.find((app) => app.name === 'sveltekit')!);
	try {
		for (const [slug, user] of [['acme', 'ana'], ['birch', 'bima']] as const) {
			const page = await signIn(browser, running.appUrl, user);
			await expect(page.getByTestId('automation-row')).toHaveCount(1);
			const call = async (method: string, path: string, body?: unknown) => {
				const response = await fetch(`${running.server.baseURL}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${running.keys[slug]}`, 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
				if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${await response.text()}`);
				return response.json();
			};
			const tables = await call('GET', '/datastores');
			const table = (tables.items ?? tables).find((item: { name: string }) => item.name === 'orders').id;
			const workflow = await call('POST', '/workflows', shipping(slug, table));
			await call('POST', `/workflows/${workflow.id}/activate`);
			// Execute starts the run with the order the event would carry.
			await page.route(/\/workflows\/[^/]+\/run(-draft|\/draft)?$|\/run$/, async (route) => {
				if (route.request().method() !== 'POST') return route.continue();
				const body = JSON.parse(route.request().postData() || '{}');
				await route.continue({ postData: JSON.stringify({ ...body, input: { eventId: 'evt-1', type: 'order.created', payload: WORDS[slug].payload } }) });
			});
			await page.goto(`${running.appUrl}/automations/${workflow.id}`);
			const editor = frame(page, 'editor');
			await expect(editor.locator('.svelte-flow__node').filter({ hasText: WORDS[slug].tell })).toBeVisible({ timeout: 30_000 });
			await still(page, `embed-${slug}-idle`);
			// The recording, at a fifth of the speed, played back at full speed.
			const box = (await editor.getByRole('button', { name: slug === 'acme' ? /^Execute workflow$/ : /^Jalankan (otomasi|alur kerja|workflow)$/ }).boundingBox())!;
			const run = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
			const rate = 5;
			delay = 0.42 * 1000 * rate;
			const rec = new Recorder(page, `embed-run-${slug}`, rate);
			await rec.begin({ x: run.x + 210, y: run.y - 60 });
			await rec.glide(run.x + 30, run.y + 4, 0.7);
			rec.mark('run');
			await page.mouse.down();
			await page.mouse.up();
			await rec.hold(0.15);
			await rec.glide(run.x + 170, run.y - 20, 0.8);
			await expect(editor.getByText(slug === 'acme' ? 'Run succeeded.' : 'Proses berhasil.').first()).toBeVisible({ timeout: 90_000 });
			rec.mark('done');
			await rec.hold(1.6);
			await rec.end();
			delay = 0;
			await still(page, `embed-${slug}`);
			await page.close();
		}
	} finally {
		await stopExample(running);
		api.closeAllConnections();
		api.close();
	}
});
