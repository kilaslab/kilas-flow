import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { mkdir } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect, type Browser, type FrameLocator, type Page } from '@playwright/test';

import { freePort, operatorKey, startServer, type E2EServer } from '../helpers/server';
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
}

async function startExample(example: ExampleApp): Promise<Running> {
	const port = await freePort();
	const appUrl = `http://127.0.0.1:${port}`;
	const key = operatorKey();
	// The app's origin is the one origin this KilasFlow lets frame the editor.
	const server = await startServer({ operatorKey: key, allowedOrigin: appUrl });
	const logs: string[] = [];
	let app: ChildProcess | undefined;
	try {
		app = await spawnApp(example, port, appUrl, server, key, logs);
		return { server, app, appUrl, logs };
	} catch (error) {
		// A start that fails stops what it started: afterAll has nothing to stop.
		await stopExample({ server, app });
		throw error;
	}
}

async function spawnApp(example: ExampleApp, port: number, appUrl: string, server: E2EServer, key: string, logs: string[]): Promise<ChildProcess> {
	const keys = await provisionTenants({ baseUrl: server.baseURL, operatorKey: key });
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
	const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
	await page.goto(`${appUrl}/login`);
	await page.getByTestId(`login-${user}`).click();
	await page.waitForURL(/\/automations$/);
	return page;
}

const frame = (page: Page, surface: 'editor' | 'executions' | 'datastore') => page.frameLocator(`[data-kilasflow="${surface}"] iframe`);
const readOnly = (surface: FrameLocator) => surface.getByText('Read only', { exact: true }).filter({ visible: true }).first();

for (const example of APPS) {
	test.describe(`${example.name} example`, () => {
		test.describe.configure({ mode: 'serial' });
		let running: Running | undefined;

		test.beforeAll(async () => {
			running = await startExample(example);
			await mkdir(output, { recursive: true });
		});

		// A failed test carries both logs. (afterAll's testInfo is the hook's
		// own, which has not failed, so the logs are attached per test.)
		test.afterEach(async ({}, testInfo) => {
			if (running && testInfo.status !== testInfo.expectedStatus) {
				await testInfo.attach(`${example.name}-app-log`, { body: running.logs.join(''), contentType: 'text/plain' });
				await testInfo.attach(`${example.name}-kilasflow-log`, { path: running.server.logPath, contentType: 'text/plain' });
			}
		});

		test.afterAll(async () => {
			await stopExample(running);
		});

		const shot = (page: Page, scene: string) => page.screenshot({ path: join(output, `${example.name}-${scene}.png`) });

		test('an admin sees the folder, a test order runs the starter, and the run and the row show up', async ({ browser }) => {
			const { appUrl } = running!;
			const page = await signIn(browser, appUrl, 'ana');
			await expect(page.getByTestId('tenant-name')).toHaveText('Acme Coffee');

			// The folder, listed by the browser itself with a workspace session.
			const starter = page.getByTestId('automation-row').filter({ hasText: 'Save new orders' });
			await expect(starter).toHaveCount(1);
			await shot(page, '01-automations');

			// A host event: one publish from the backend, the starter runs.
			await page.getByTestId('simulate-order').click();
			const status = page.getByTestId('order-status');
			await expect(status).toContainText('It started 1 automation.');
			const orderId = /Order (\S+) placed/.exec((await status.textContent()) ?? '')?.[1];
			expect(orderId).toMatch(/^AC-\d{4}$/);

			// The editor, white-labelled for Acme, on the starter's canvas.
			await starter.locator('a').click();
			await page.waitForURL(/\/automations\/wf_[^/]+$/);
			const editor = frame(page, 'editor');
			await expect(editor.locator('.svelte-flow__node').filter({ hasText: 'Save to orders' })).toBeVisible({ timeout: 30_000 });
			await expect(editor.getByText('Acme Automations').first()).toBeVisible();
			await shot(page, '02-editor');

			// The run history, with the run the order started.
			await page.getByTestId('runs-tab').click();
			await page.waitForURL(/\/runs$/);
			const runs = frame(page, 'executions').getByTestId('embed-executions');
			await expect(runs.getByTestId('embed-execution-row').first()).toBeVisible({ timeout: 30_000 });
			await shot(page, '03-runs');

			// The orders table, with the row the run wrote.
			await page.goto(`${appUrl}/orders`);
			await expect(async () => {
				await page.reload();
				await expect(frame(page, 'datastore').getByText(orderId!)).toBeVisible({ timeout: 5_000 });
			}).toPass({ timeout: 45_000 });
			await shot(page, '04-orders');

			// Usage, metered by KilasFlow for this tenant.
			await page.goto(`${appUrl}/usage`);
			expect(Number(await page.getByTestId('usage-executions').textContent())).toBeGreaterThanOrEqual(1);
			await shot(page, '05-usage');
			await page.close();
		});

		test('a new automation is filed in the folder by the workspace session and opens in the editor', async ({ browser }) => {
			const page = await signIn(browser, running!.appUrl, 'ana');
			await expect(page.getByTestId('automation-row').first()).toBeVisible();
			const before = await page.getByTestId('automation-row').count();
			await page.getByTestId('new-automation').click();
			// The host's own folder check passes for it: the server filed it.
			await page.waitForURL(/\/automations\/wf_[^/]+$/);
			await expect(page.getByTestId('automation-name')).toContainText('Automation ');
			await expect(frame(page, 'editor').locator('.svelte-flow__node').filter({ hasText: 'Order created' })).toBeVisible({ timeout: 30_000 });
			await page.goto(`${running!.appUrl}/automations`);
			await expect(page.getByTestId('automation-row')).toHaveCount(before + 1);
			await page.close();
		});

		test('a viewer gets the read-only editor and grid and no admin actions', async ({ browser }) => {
			const page = await signIn(browser, running!.appUrl, 'vic');
			await expect(page.getByTestId('automation-row').first()).toBeVisible();
			await expect(page.getByTestId('new-automation')).toHaveCount(0);
			await expect(page.getByTestId('simulate-order')).toHaveCount(0);

			await page.getByTestId('automation-row').filter({ hasText: 'Save new orders' }).locator('a').click();
			// The editor says so in the brand bar and in its own status, so take any one that shows.
			await expect(readOnly(frame(page, 'editor'))).toBeVisible({ timeout: 30_000 });
			await page.goto(`${running!.appUrl}/orders`);
			await expect(readOnly(frame(page, 'datastore'))).toBeVisible({ timeout: 30_000 });
			await shot(page, '06-viewer-orders');
			await page.close();
		});

		test("one customer never reaches another's automations, through the app or with its own token", async ({ browser }) => {
			const { appUrl, server } = running!;
			// Birch's starter, from Birch's own session, in Indonesian and dark.
			const birch = await signIn(browser, appUrl, 'bima');
			await expect(birch.getByTestId('tenant-name')).toHaveText('Birch Books');
			const birchRow = birch.getByTestId('automation-row').filter({ hasText: 'Simpan pesanan baru' });
			const birchWorkflow = await birchRow.getAttribute('data-workflow-id');
			expect(birchWorkflow).toMatch(/^wf_/);
			await birchRow.locator('a').click();
			await expect(frame(birch, 'editor').locator('.svelte-flow__node').filter({ hasText: 'Save to orders' })).toBeVisible({ timeout: 30_000 });
			await shot(birch, '07-birch-editor');
			await birch.close();

			// Acme's admin: the folder does not list it, and the app mints nothing for it.
			const acme = await browser.newPage();
			const listed = acme.waitForRequest((request) => request.url() === `${server.baseURL}/api/v1/workflows` && !!request.headers()['x-kilasflow-embed']);
			await acme.goto(`${appUrl}/login`);
			await acme.getByTestId('login-ana').click();
			const token = (await listed).headers()['x-kilasflow-embed']!;
			await expect(acme.getByTestId('automation-row').first()).toBeVisible();
			await expect(acme.locator(`[data-workflow-id="${birchWorkflow}"]`)).toHaveCount(0);
			expect((await acme.goto(`${appUrl}/automations/${birchWorkflow}`))?.status()).toBe(404);
			expect((await acme.goto(`${appUrl}/automations/${birchWorkflow}/runs`))?.status()).toBe(404);

			// And Acme's own token, used directly against KilasFlow from the
			// page's origin, reads Birch's workflow as one that does not exist.
			await acme.goto(`${appUrl}/usage`);
			const direct = await acme.evaluate(
				async ({ base, id, embedToken }) => (await fetch(`${base}/api/v1/workflows/${id}`, { headers: { 'X-KilasFlow-Embed': embedToken } })).status,
				{ base: server.baseURL, id: birchWorkflow!, embedToken: token }
			);
			expect(direct).toBe(404);
			await acme.close();
		});
	});
}
