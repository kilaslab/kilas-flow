import { apiJson } from '../fixtures/datastore';
import { operatorKey, startServer, type E2EServer } from '../helpers/server';
import { call } from '../fixtures/api-endpoints';
import { test as base } from './lib';
import { seedCredentials, seedRuns, seedTables, seedWorkflows, type Runs } from './seed';

export interface World { base: string; runs: Runs; workflows: string[]; tables: { orders: string; wide: string; empty: string; types: string } }

/** An API endpoint workflow, so the API page has routes and requests. */
const endpoint = (name: string, method: string, path: string, authentication = 'none') => ({
	schemaVersion: 1, name, settings: {},
	nodes: [
		{ id: 'in', name: 'Endpoint', type: 'kilasflow.apiEndpoint', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { method, version: 'v1', path, summary: name, responseMode: 'responseNode', authentication } },
		{ id: 'out', name: 'Respond', type: 'kilasflow.respondToWebhook', typeVersion: 1, position: { x: 300, y: 0 }, parameters: { respondWith: 'json', responseCode: 200, responseBodyJSON: '{"ok":true}' } }
	],
	connections: [{ id: 'c', kind: 'main', source: { nodeId: 'in', port: 'main' }, target: { nodeId: 'out', port: 'main' } }]
});

export async function seedWorld(b: string, size: { workflows: number; runs: number }): Promise<World> {
	const workflows = await seedWorkflows(b, size.workflows);
	const runs = await seedRuns(b, size.runs);
	await seedCredentials(b);
	const tables = await seedTables(b);
	for (const [i, cron] of ['0 9 * * 1-5', 'TZ=Asia/Jakarta 0 7 * * *', '*/5 * * * *', '30 2 1 * *'].entries()) await apiJson(b, 'POST', '/schedules', { workflowId: workflows[i * 4], cron, active: i !== 2 }, 201);
	for (const label of ['Storefront backend', 'Mobile app', 'The nightly job on the finance server that reads every invoice']) await apiJson(b, 'POST', '/api-keys', { label }, 201);
	for (const [key, value] of [['API_BASE', 'https://api.example.com/v2'], ['REGION', 'jakarta'], ['LONG', 'a very long value '.repeat(20)]]) await apiJson(b, 'POST', '/variables', { key, value }, 201);
	for (const [name, method, path, auth] of [['List products', 'GET', '/products', 'none'], ['Read one product', 'GET', '/products/:productId', 'none'], ['Place an order', 'POST', '/stores/:storeId/orders', 'apiKey']]) {
		const w = await apiJson(b, 'POST', '/workflows', endpoint(name, method, path, auth), 201);
		await apiJson(b, 'POST', `/workflows/${w.id}/activate`);
	}
	await apiJson(b, 'POST', '/endpoint-keys', { name: 'storefront', endpoints: ['POST /v1/stores/:storeId/orders'], rateLimitPerMinute: 120 }, 201);
	const root = (await apiJson(b, 'GET', '/endpoints')).baseUrl as string;
	const url = root.startsWith('http') ? root : b + root;
	for (let i = 0; i < 30; i += 1) await fetch(`${url}/v1/products${i % 3 ? `/${i}` : ''}`).catch(() => undefined);
	for (let i = 0; i < 4; i += 1) await fetch(`${url}/v1/stores/1/orders`, { method: 'POST' }).catch(() => undefined);
	return { base: b, runs, workflows, tables };
}

export const test = base.extend<object, { big: World; small: World }>({
	big: [async ({ server }, use) => { await use(await seedWorld(server.baseURL, { workflows: 300, runs: 2000 })); }, { scope: 'worker', timeout: 200_000 }],
	small: [async ({ stub }, use) => {
		const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
		await use(await seedWorld(server.baseURL, { workflows: 26, runs: 60 }));
		await server.close();
	}, { scope: 'worker', timeout: 200_000 }]
});

export async function authServer(): Promise<{ server: E2EServer; email: string; password: string; close: () => Promise<void> }> {
	const operator = operatorKey();
	const server = await startServer({ operatorKey: operator });
	await call(server.baseURL, operator, 'POST', '/tenants', { id: 'acme', name: 'Acme' }, 201);
	const email = 'sari@example.com';
	const password = 'a-long-demo-password-1';
	await call(server.baseURL, operator, 'POST', '/tenants/acme/users', { email, password, name: 'Sari' }, 201);
	return { server, email, password, close: server.close };
}
