// Endpoint keys on the API page: a key minted in the dashboard is the key the
// workspace's endpoints accept, its scope is the scope they enforce, and
// revoking it closes them to its holder. Until this page a key could only be
// minted with curl against /api/v1/endpoint-keys.
import { test, expect } from '../fixtures';
import { ordersApiDocument } from '../fixtures/api-endpoints';
import { createWorkflow } from '../helpers/seed';

// pingApiDocument is a GET /v1/ping endpoint that also wants an endpoint key
// and answers as soon as the request is admitted.
function pingApiDocument(): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name: 'Ping API',
		nodes: [
			{
				id: 'ping',
				name: 'Ping',
				type: 'kilasflow.apiEndpoint',
				typeVersion: 1,
				position: { x: 0, y: 0 },
				parameters: { method: 'GET', version: 'v1', path: '/ping', authentication: 'apiKey', responseMode: 'immediate' }
			}
		],
		connections: [],
		settings: {}
	};
}

// v1 is the instance's public API on an instance without authentication,
// where every call lands in the default workspace.
async function v1(baseURL: string, method: string, path: string, want = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, { method });
	const text = await response.text();
	expect(response.status, `${method} ${path}: ${text}`).toBe(want);
	return text ? JSON.parse(text) : undefined;
}

async function callWith(url: string, method: string, key: string | null, body?: unknown): Promise<number> {
	const answer = await fetch(url, {
		method,
		headers: { ...(key ? { 'x-api-key': key } : {}), ...(body === undefined ? {} : { 'content-type': 'application/json' }) },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	await answer.text();
	return answer.status;
}

test('a key made on the API page opens only the endpoints it names, until it is revoked', async ({ page, server }) => {
	for (const document of [ordersApiDocument(), pingApiDocument()]) {
		const workflow = await createWorkflow(server.baseURL, document);
		await v1(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	}
	const listed = await v1(server.baseURL, 'GET', '/endpoints');
	const orders = `${server.baseURL}${listed.baseUrl}/v1/stores/7/orders`;
	const ping = `${server.baseURL}${listed.baseUrl}/v1/ping`;
	const order = { sku: 'TEA-250', quantity: 3 };

	await page.goto(`${server.baseURL}/apis`);
	const keys = page.getByTestId('endpoint-keys');
	await expect(keys.getByText('No endpoint keys')).toBeVisible();
	// Its row is gone: focus is on the section's heading, not lost.
	await expect(keys.getByRole('heading', { name: 'Endpoint keys', exact: true })).toBeFocused();

	await keys.getByRole('button', { name: 'New endpoint key' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByRole('heading', { name: 'Create an endpoint key' })).toBeVisible();

	// A scoped key with nothing ticked is refused in the form: the server would
	// read an empty scope as every endpoint, the opposite of what was asked.
	await dialog.getByRole('checkbox', { name: 'Only some endpoints' }).check();
	await dialog.getByLabel('Requests a minute').fill('12.5');
	await dialog.getByRole('button', { name: 'Create key' }).click();
	await expect(dialog.getByText('Give the key a name.')).toBeVisible();
	await expect(dialog.getByText('Use a whole number from 0 to 100000, or leave it empty.')).toBeVisible();
	await expect(dialog.getByText('Tick at least one endpoint, or untick Only some endpoints.')).toBeVisible();
	await expect(dialog.getByLabel('Name', { exact: true })).toBeFocused();
	expect(await v1(server.baseURL, 'GET', '/endpoint-keys')).toEqual([]);

	// Only the endpoints that take a key are offered, each once.
	await expect(dialog.getByRole('checkbox', { name: 'POST /v1/stores/:storeId/orders' })).toBeVisible();
	await expect(dialog.getByRole('checkbox', { name: 'GET /v1/ping' })).toBeVisible();

	await dialog.getByLabel('Name', { exact: true }).fill('storefront');
	await dialog.getByLabel('Requests a minute').fill('120');
	await dialog.getByRole('checkbox', { name: 'POST /v1/stores/:storeId/orders' }).check();
	await dialog.getByRole('button', { name: 'Create key' }).click();

	const minted = dialog.getByTestId('minted-endpoint-key');
	await expect(minted).toBeVisible();
	const token = (await minted.innerText()).trim();
	expect(token.length).toBeGreaterThan(20);
	await dialog.getByRole('button', { name: 'Done' }).click();
	await expect(dialog).toBeHidden();

	// The list shows what the key may do, and never the key again.
	await expect(keys.getByText('storefront', { exact: true })).toBeVisible();
	await expect(keys.getByText('120 a minute')).toBeVisible();
	await expect(keys.getByText('POST /v1/stores/:storeId/orders')).toBeVisible();
	expect(await page.locator('body').innerText()).not.toContain(token);

	const stored = await v1(server.baseURL, 'GET', '/endpoint-keys');
	expect(stored).toHaveLength(1);
	expect(stored[0]).toMatchObject({ name: 'storefront', rateLimitPerMinute: 120, endpoints: ['POST /v1/stores/:storeId/orders'] });
	expect(JSON.stringify(stored)).not.toContain(token);

	// The endpoints enforce what the form said.
	expect(await callWith(orders, 'POST', token, order)).toBe(201);
	expect(await callWith(ping, 'GET', token)).toBe(403);
	expect(await callWith(ping, 'GET', null)).toBe(401);
	expect(await callWith(orders, 'POST', `${token}x`, order)).toBe(401);

	// Cancelling the revoke keeps the key.
	await keys.getByRole('button', { name: 'Actions for storefront' }).click();
	await page.getByRole('menuitem', { name: 'Revoke' }).click();
	await expect(dialog.getByRole('heading', { name: 'Revoke storefront?' })).toBeVisible();
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	expect(await callWith(orders, 'POST', token, order)).toBe(201);

	await keys.getByRole('button', { name: 'Actions for storefront' }).click();
	await page.getByRole('menuitem', { name: 'Revoke' }).click();
	await dialog.getByRole('button', { name: 'Revoke', exact: true }).click();
	await expect(dialog).toBeHidden();
	await expect(keys.getByText('No endpoint keys')).toBeVisible();
	// Its row is gone: focus is on the section's heading, not lost.
	await expect(keys.getByRole('heading', { name: 'Endpoint keys' })).toBeFocused();
	expect(await v1(server.baseURL, 'GET', '/endpoint-keys')).toEqual([]);
	expect(await callWith(orders, 'POST', token, order)).toBe(401);
});

test('a key with no scope calls every endpoint that takes a key', async ({ page, server }) => {
	for (const document of [ordersApiDocument(), pingApiDocument()]) {
		const workflow = await createWorkflow(server.baseURL, document);
		await v1(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	}
	const listed = await v1(server.baseURL, 'GET', '/endpoints');

	await page.goto(`${server.baseURL}/apis`);
	const keys = page.getByTestId('endpoint-keys');
	await keys.getByRole('button', { name: 'New endpoint key' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Name', { exact: true }).fill('  back office  ');
	await dialog.getByRole('button', { name: 'Create key' }).click();
	const token = (await dialog.getByTestId('minted-endpoint-key').innerText()).trim();
	await dialog.getByRole('button', { name: 'Done' }).click();

	await expect(keys.getByText('back office', { exact: true })).toBeVisible();
	await expect(keys.getByText('Every endpoint that takes a key')).toBeVisible();
	await expect(keys.getByText('no limit of its own')).toBeVisible();

	expect(await callWith(`${server.baseURL}${listed.baseUrl}/v1/ping`, 'GET', token)).toBe(200);
	expect(
		await callWith(`${server.baseURL}${listed.baseUrl}/v1/stores/7/orders`, 'POST', token, { sku: 'MUG-12', quantity: 1 })
	).toBe(201);
});
