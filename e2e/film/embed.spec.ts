import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { mkdir } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect, type Browser, type FrameLocator, type Page } from '@playwright/test';

import { freePort, operatorKey, startServer, type E2EServer } from '../helpers/server';
import { still } from './recorder';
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
	const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 3 });
	await page.goto(`${appUrl}/login`);
	await page.getByTestId(`login-${user}`).click();
	await page.waitForURL(/\/automations$/);
	return page;
}

const frame = (page: Page, surface: 'editor' | 'executions' | 'datastore') => page.frameLocator(`[data-kilasflow="${surface}"] iframe`);
const readOnly = (surface: FrameLocator) => surface.getByText('Read only', { exact: true }).filter({ visible: true }).first();


test('two customers of one SaaS, each in its own brand', async ({ browser }) => {
	delete process.env.KILASFLOW_FILM_OUTBOUND;
	const running = await startExample(APPS.find((app) => app.name === 'sveltekit')!);
	try {
		const acme = await signIn(browser, running.appUrl, 'ana');
		const starter = acme.getByTestId('automation-row').filter({ hasText: 'Save new orders' });
		await expect(starter).toHaveCount(1);
		for (let i = 0; i < 7; i += 1) {
			await acme.getByTestId('simulate-order').click();
			await expect(acme.getByTestId('order-status')).toContainText('It started 1 automation.');
			await acme.waitForTimeout(500);
		}
		await starter.locator('a').click();
		await expect(frame(acme, 'editor').locator('.svelte-flow__node').filter({ hasText: 'Save to orders' })).toBeVisible({ timeout: 30_000 });
		await still(acme, 'embed-acme');
		await acme.goto(`${running.appUrl}/orders`);
		await expect(frame(acme, 'datastore').getByText(/AC-\d{4}/).first()).toBeVisible({ timeout: 45_000 });
		await still(acme, 'embed-orders');
		await acme.close();
		const birch = await signIn(browser, running.appUrl, 'bima');
		await birch.getByTestId('automation-row').filter({ hasText: 'Simpan pesanan baru' }).locator('a').click();
		await expect(frame(birch, 'editor').locator('.svelte-flow__node').filter({ hasText: 'Save to orders' })).toBeVisible({ timeout: 30_000 });
		await still(birch, 'embed-birch');
		await birch.close();
	} finally {
		await stopExample(running);
	}
});
