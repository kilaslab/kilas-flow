import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { mintEndpointKey, ordersApiDocument, publishOrdersApi, type PublishedApi } from '../fixtures/api-endpoints';
import { createWorkflow } from '../helpers/seed';

// The API builder: an endpoint in the editor, a real request and its answers,
// and the reference the workspace publishes for its callers.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

function escape(text: string): string {
	return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

test('16 an API endpoint in the editor', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, ordersApiDocument());
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const canvas = page.locator('[data-testid="workflow-canvas"]');
	await expect(canvas.locator('.svelte-flow__node').first()).toBeVisible();
	await shoot(page, '16-api-endpoint-canvas');
	await canvas.locator('.svelte-flow__node').filter({ hasText: 'Place order' }).first().dblclick();
	await page.waitForTimeout(800);
	await shoot(page, '17-api-endpoint-settings');
});

test('18 requests against a published API, and its reference', async ({ page }) => {
	let api: PublishedApi | undefined;
	try {
		api = await publishOrdersApi({ publicDocs: true });
		const key = await mintEndpointKey(api);
		const url = `${api.server.baseURL}${api.baseUrl}/v1/stores/7/orders?dryRun=true`;
		const badUrl = `${api.server.baseURL}${api.baseUrl}/v1/stores/seven/orders`;

		// Three real requests, printed as a caller sees them.
		const cases: Array<{ title: string; target: string; headers: Record<string, string>; body: unknown }> = [
			{ title: 'A valid order', target: url, headers: { 'x-api-key': key }, body: { sku: 'TEA-250', quantity: 3 } },
			{
				title: 'An order the endpoint refuses before the workflow runs',
				target: badUrl,
				headers: { 'x-api-key': key },
				body: { sku: 'tea', quantity: 0, color: 'red' }
			},
			{ title: 'No key', target: url, headers: {}, body: { sku: 'TEA-250', quantity: 3 } }
		];
		const blocks: string[] = [];
		for (const entry of cases) {
			const answer = await fetch(entry.target, {
				method: 'POST',
				headers: { 'content-type': 'application/json', ...entry.headers },
				body: JSON.stringify(entry.body)
			});
			const text = await answer.text();
			let pretty = text;
			try {
				pretty = JSON.stringify(JSON.parse(text), null, 2);
			} catch {
				// Not JSON: shown as it came.
			}
			const shown = entry.target.replace(api.server.baseURL, 'https://flow.example.com');
			const keyFlag = entry.headers['x-api-key'] ? ` \\\n  -H 'X-API-Key: kfk1_…'` : '';
			blocks.push(
				`<h2>${escape(entry.title)}</h2><pre><span class="cmd">$ curl -X POST '${escape(shown)}'${keyFlag} \\\n  -H 'Content-Type: application/json' \\\n  -d '${escape(JSON.stringify(entry.body))}'</span>\n<span class="status">HTTP ${answer.status} ${escape(answer.headers.get('content-type') ?? '')}</span>\n${escape(pretty)}</pre>`
			);
		}
		await page.setContent(
			`<!doctype html><html><head><style>
			body{margin:0;padding:28px 36px;background:#0f1115;color:#d7dae0;font:14px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace}
			h1{font:600 18px ui-sans-serif,system-ui,sans-serif;margin:0 0 18px}
			h2{font:500 14px ui-sans-serif,system-ui,sans-serif;color:#9aa3b2;margin:18px 0 6px}
			pre{margin:0;padding:12px 16px;background:#171a21;border:1px solid #262b36;border-radius:8px;white-space:pre-wrap}
			.cmd{color:#8fd19e}.status{color:#f0c674}
			</style></head><body><h1>Orders API, called from a terminal</h1>${blocks.join('')}</body></html>`
		);
		await shoot(page, '18-api-requests');

		await page.goto(`${api.server.baseURL}${api.baseUrl}/docs`);
		await expect(page.getByText('Place an order').first()).toBeVisible();
		await shoot(page, '19-api-reference');
		await page.getByText('Place an order').first().click();
		await page.waitForTimeout(800);
		await shoot(page, '20-api-reference-operation');
	} finally {
		await api?.server.close();
	}
});

// v1 is the instance's public API on an instance without authentication,
// where every call lands in the default workspace.
async function v1(baseURL: string, method: string, path: string, body?: unknown, want = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: body === undefined ? {} : { 'content-type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await response.text();
	expect(response.status, `${method} ${path}: ${text}`).toBe(want);
	return text ? JSON.parse(text) : undefined;
}

test('29 how a published API answered, on the API page', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, ordersApiDocument());
	await v1(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	const listed = await v1(server.baseURL, 'GET', '/endpoints');
	const created = await v1(
		server.baseURL,
		'POST',
		'/endpoint-keys',
		{ name: 'storefront', endpoints: ['POST /v1/stores/:storeId/orders'] },
		201
	);
	const key = created.token as string;
	const url = `${server.baseURL}${listed.baseUrl}/v1/stores/7/orders`;

	// Four orders: three placed, one refused by the body schema, and one call
	// without a key.
	const calls: Array<{ headers: Record<string, string>; body: unknown; want: number }> = [
		{ headers: { 'x-api-key': key }, body: { sku: 'TEA-250', quantity: 3 }, want: 201 },
		{ headers: { 'x-api-key': key }, body: { sku: 'MUG-12', quantity: 1 }, want: 201 },
		{ headers: { 'x-api-key': key }, body: { sku: 'tea', quantity: 0 }, want: 400 },
		{ headers: {}, body: { sku: 'TEA-250', quantity: 3 }, want: 401 },
		{ headers: { 'x-api-key': key }, body: { sku: 'CUP-04', quantity: 6 }, want: 201 }
	];
	for (const entry of calls) {
		const answer = await fetch(url, {
			method: 'POST',
			headers: { 'content-type': 'application/json', ...entry.headers },
			body: JSON.stringify(entry.body)
		});
		await answer.text();
		expect(answer.status).toBe(entry.want);
	}

	// The log is written in batches about once a second.
	await expect
		.poll(async () => (await v1(server.baseURL, 'GET', '/endpoints/requests')).items.length, { timeout: 15_000 })
		.toBe(calls.length);

	const browserErrors: string[] = [];
	page.on('console', (message) => {
		if (message.type() === 'error') browserErrors.push(message.text());
	});
	page.on('pageerror', (error) => browserErrors.push(error.message));
	await page.goto(`${server.baseURL}/apis`);
	try {
		await expect(page.getByText('/v1/stores/:storeId/orders').first()).toBeVisible();
		await expect(page.getByText('401').first()).toBeVisible();
	} catch (error) {
		// The showcase's artifacts are not always at hand: print what the page
		// showed instead, so the job log says why.
		console.log(`API page at ${page.url()}:\n${await page.locator('body').innerText()}`);
		console.log(`browser errors:\n${browserErrors.join('\n')}`);
		throw error;
	}
	await shoot(page, '29-api-monitoring');
});

test('30 endpoint keys made on the API page', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, ordersApiDocument());
	await v1(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	await v1(server.baseURL, 'POST', '/endpoint-keys', { name: 'back office', rateLimitPerMinute: 600 }, 201);

	await page.goto(`${server.baseURL}/apis`);
	const keys = page.getByTestId('endpoint-keys');
	await expect(keys.getByText('back office', { exact: true })).toBeVisible();
	await keys.getByRole('button', { name: 'New endpoint key' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Name', { exact: true }).fill('storefront');
	await dialog.getByLabel('Requests a minute').fill('120');
	await dialog.getByRole('checkbox', { name: 'Only some endpoints' }).check();
	await dialog.getByRole('checkbox', { name: 'POST /v1/stores/:storeId/orders' }).check();
	await shoot(page, '30-endpoint-key-create');

	await dialog.getByRole('button', { name: 'Create key' }).click();
	await expect(dialog.getByTestId('minted-endpoint-key')).toBeVisible();
	await dialog.getByRole('button', { name: 'Done' }).click();
	await expect(keys.getByText('storefront', { exact: true })).toBeVisible();
	await keys.scrollIntoViewIfNeeded();
	await shoot(page, '31-endpoint-keys');
});
