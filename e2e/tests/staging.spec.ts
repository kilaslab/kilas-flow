import { expect, test } from '../fixtures';
import { createEmbedSession, createWorkflow } from '../helpers/seed';
import { pickOption } from '../helpers/styled-select';

// Staging and production of one API workflow, moved from the editor: a saved
// revision gets an address of its own with a test credential and an empty copy
// of the data table, is promoted, and production goes back. What the panel says
// is checked against what the two addresses answer and what the tables hold.

async function api(baseURL: string, method: string, path: string, body?: unknown, wantStatus = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await response.text();
	expect(response.status, `${method} ${path}: ${text}`).toBe(wantStatus);
	return text ? JSON.parse(text) : undefined;
}

const main = (from: string, to: string) => ({ id: `${from}-${to}`, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } });

function ordersWorkflow(revision: string, upstream: string, credential: string, table: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name: 'Orders API',
		nodes: [
			{ id: 'in', name: 'New order', type: 'kilasflow.apiEndpoint', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { method: 'POST', version: 'v1', path: '/orders', authentication: 'apiKey', responseMode: 'responseNode' } },
			{ id: 'ask', name: 'Check stock', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 260, y: 0 }, parameters: { method: 'GET', url: upstream, authentication: 'genericCredentialType', genericAuthType: 'httpHeaderAuth' }, credentials: { httpHeaderAuth: credential } },
			{ id: 'set', name: 'Order', type: 'kilasflow.set', typeVersion: 1, position: { x: 520, y: 0 }, parameters: { assignments: { revision } } },
			{ id: 'save', name: 'Save order', type: 'kilasflow.datastore', typeVersion: 1, position: { x: 780, y: 0 }, parameters: { resource: 'row', operation: 'insert', dataTableId: { __rl: true, mode: 'id', value: table }, columns: { mappingMode: 'autoMapInputData', value: {} } } },
			{ id: 'out', name: 'Answer', type: 'kilasflow.respondToWebhook', typeVersion: 1, position: { x: 1040, y: 0 }, parameters: { respondWith: 'json', responseBody: JSON.stringify({ revision }) } }
		],
		connections: [main('in', 'ask'), main('ask', 'set'), main('set', 'save'), main('save', 'out')],
		settings: {}
	};
}

async function order(url: string, key: string): Promise<{ status: number; revision?: string }> {
	const response = await fetch(`${url}/v1/orders`, { method: 'POST', headers: { 'content-type': 'application/json', 'x-api-key': key }, body: '{}' });
	const text = await response.text();
	return { status: response.status, ...(response.ok ? { revision: JSON.parse(text).revision } : {}) };
}

test('a revision is tried on staging, promoted to production and taken back, from the editor', async ({ page, server, stub }) => {
	const upstream = `http://127.0.0.1:${stub.port}/stock`;
	const credential = (name: string, value: string) => api(server.baseURL, 'POST', '/credentials', { name, type: 'httpHeaderAuth', fields: { name: 'X-Shop-Token', value } }, 201);
	const live = await credential('Shop', 'live-token');
	await credential('Shop test', 'test-token');
	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'Orders', columns: [{ name: 'revision', type: 'string', required: true }] }, 201);
	const workflow = await createWorkflow(server.baseURL, ordersWorkflow('one', upstream, live.id, table.id));
	await api(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	const productionKey = (await api(server.baseURL, 'POST', '/endpoint-keys', { name: 'app' }, 201)).token;
	const production = `${server.baseURL}${(await api(server.baseURL, 'GET', '/endpoints')).baseUrl}`;
	await api(server.baseURL, 'PUT', `/workflows/${workflow.id}`, ordersWorkflow('two', upstream, live.id, table.id));
	const rows = async (id: string) => (await api(server.baseURL, 'GET', `/datastores/${id}/rows?limit=100`)).items.map((row: { revision: string }) => row.revision);

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('open-staging').click();
	const panel = page.getByTestId('staging-panel');
	await expect(panel.getByTestId('staging-side-production')).toContainText('Revision 1');
	await expect(panel.getByTestId('staging-side-staging')).toContainText('Nothing yet');

	// Nothing goes on staging before each thing it uses has been chosen, and
	// the list offers credentials of the same type only.
	const put = panel.getByTestId('staging-put');
	await expect(put).toHaveText('Put revision 2 on staging');
	await expect(put).toBeDisabled();
	await pickOption(page, panel.getByLabel('Shop', { exact: true }), 'Shop test');
	await expect(put).toBeDisabled();
	await pickOption(page, panel.getByLabel('Orders', { exact: true }), 'New empty copy');
	await expect(panel.getByLabel('Orders', { exact: true })).toHaveText('Orders (staging)');
	await put.click();
	await expect(panel.getByTestId('staging-side-staging')).toContainText('Revision 2');
	await expect(panel.getByText('Staging has your newest revision.')).toBeVisible();

	const copy = (await api(server.baseURL, 'GET', '/datastores')).items.find((item: { name: string }) => item.name === 'Orders (staging)');
	expect(copy.columns.find((column: { name: string }) => column.name === 'revision')).toMatchObject({ type: 'string', required: true });

	// The key is made on the API page, which the panel leads to.
	const staging = (await panel.getByTestId('staging-url').innerText()).trim();
	expect(staging).not.toBe(production);
	await panel.getByRole('link', { name: 'Make a staging key' }).click();
	await expect(page.getByTestId('api-side').getByRole('button', { name: 'Staging' })).toHaveAttribute('aria-pressed', 'true');
	await expect(page.getByTestId('api-base-url')).toContainText(staging);
	const keys = page.getByTestId('endpoint-keys');
	await keys.getByRole('button', { name: 'New endpoint key' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByRole('radio', { name: 'Staging' })).toBeChecked();
	await dialog.getByLabel('Name', { exact: true }).fill('tester');
	await dialog.getByRole('button', { name: 'Create key' }).click();
	const stagingKey = (await dialog.getByTestId('minted-endpoint-key').innerText()).trim();
	await dialog.getByRole('button', { name: 'Done' }).click();
	await expect(keys.getByRole('listitem').filter({ hasText: 'tester' })).toContainText('Staging');
	await expect(keys.getByRole('listitem').filter({ hasText: 'app' })).not.toContainText('Staging');

	// Each address runs its own revision with its own credential and table, and
	// neither takes the other's key.
	stub.requests.length = 0;
	expect(await order(staging, stagingKey)).toEqual({ status: 200, revision: 'two' });
	expect(await order(production, productionKey)).toEqual({ status: 200, revision: 'one' });
	expect((await order(staging, productionKey)).status).toBe(403);
	expect((await order(production, stagingKey)).status).toBe(403);
	expect(stub.requests.map((request) => request.headers['x-shop-token'])).toEqual(['test-token', 'live-token']);
	expect(await rows(copy.id)).toEqual(['two']);
	expect(await rows(table.id)).toEqual(['one']);

	// The request log and the runs say which side answered.
	// The log is written a second after the answer, and the page reads it once.
	await expect(async () => {
		await page.reload();
		await expect(page.getByTestId('api-requests')).toContainText('/v1/orders', { timeout: 2_000 });
	}).toPass();
	await page.getByTestId('api-side').getByRole('button', { name: 'Production' }).click();
	await expect(page.getByTestId('api-base-url')).toContainText(production);
	await page.goto(`${server.baseURL}/executions`);
	await expect(page.getByTestId('open-execution')).toHaveCount(2);
	await expect(page.getByTestId('run-on-staging')).toHaveCount(1);
	await pickOption(page, page.getByLabel('Environment'), 'Staging');
	await expect(page.getByTestId('open-execution')).toHaveCount(1);
	await expect(page).toHaveURL(/environment=staging/);

	// Promote, then back: production moves, staging and its choices stay.
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('open-staging').click();
	await panel.getByTestId('staging-promote').click();
	const question = panel.getByTestId('staging-confirm');
	await expect(question).toContainText('Production changes from revision 1 to revision 2.');
	await page.keyboard.press('Escape');
	await expect(question).toHaveCount(0);
	await expect(panel).toBeVisible();
	await expect(panel.getByTestId('staging-promote')).toBeFocused();
	expect((await order(production, productionKey)).revision).toBe('one');
	await panel.getByTestId('staging-promote').click();
	await panel.getByTestId('staging-confirm-go').click();
	await expect(panel.getByTestId('staging-side-production')).toContainText('Revision 2');
	await expect(panel.getByTestId('staging-promote')).toBeDisabled();
	stub.requests.length = 0;
	expect((await order(production, productionKey)).revision).toBe('two');
	expect(stub.requests.map((request) => request.headers['x-shop-token'])).toEqual(['live-token']);

	await panel.getByTestId('staging-rollback').click();
	await expect(question).toContainText('Go back to revision 1?');
	await panel.getByTestId('staging-confirm-go').click();
	await expect(panel.getByTestId('staging-side-production')).toContainText('Revision 1');
	expect((await order(production, productionKey)).revision).toBe('one');
	expect((await order(staging, stagingKey)).revision).toBe('two');

	// Stopped, its address is gone and production is not.
	await panel.getByTestId('staging-stop').click();
	await panel.getByTestId('staging-confirm-go').click();
	await expect(panel.getByTestId('staging-side-staging')).toContainText('Stopped');
	expect((await order(staging, stagingKey)).status).toBe(404);
	expect((await order(production, productionKey)).status).toBe(200);
	await expect(panel.getByLabel('Shop', { exact: true })).toHaveText('Shop test');

	// The history of the workflow tells all of it.
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'History', exact: true }).click();
	await page.getByRole('tab', { name: 'Publish timeline' }).click();
	await expect(page.getByRole('list', { name: 'Publish history' })).toContainText('was put on staging');
	await expect(page.getByRole('list', { name: 'Publish history' })).toContainText('Staging was stopped');
});

test('a workflow without an API endpoint, and an embedded editor, have no staging', async ({ page, server, stub }) => {
	const plain = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Plain',
		nodes: [{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${plain.id}`);
	await expect(page.getByTestId('workflow-canvas')).toBeVisible();
	await expect(page.getByTestId('open-staging')).toHaveCount(0);
	await page.goto(`${server.baseURL}/apis`);
	await expect(page.getByTestId('endpoint-keys')).toBeVisible();
	await expect(page.getByTestId('api-side')).toHaveCount(0);

	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'Orders', columns: [{ name: 'revision', type: 'string' }] }, 201);
	const live = await api(server.baseURL, 'POST', '/credentials', { name: 'Shop', type: 'httpHeaderAuth', fields: { name: 'X-Shop-Token', value: 'live' } }, 201);
	const workflow = await createWorkflow(server.baseURL, ordersWorkflow('one', `http://127.0.0.1:${stub.port}/stock`, live.id, table.id));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, scopes: ['workflow:write', 'workflow:publish', 'workflow:activate'] });
	await page.goto(
		`${stub.url('/host')}?server=${encodeURIComponent(server.baseURL)}&workflow=${encodeURIComponent(workflow.id)}&token=${encodeURIComponent(session.token)}&scopes=${encodeURIComponent(session.scopes.join(','))}`
	);
	const frame = page.frameLocator('#e2e-frame');
	await expect(frame.getByTestId('workflow-canvas')).toBeVisible({ timeout: 30_000 });
	await expect(frame.getByTestId('open-staging')).toHaveCount(0);
});
