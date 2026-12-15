// A workspace that publishes its API: an authenticated instance, one tenant
// with endpoints.publicDocs on, and an "Orders API" workflow whose API
// Endpoint node carries path, query and body schemas. Shared by the endpoint
// docs suite and the showcase, so both look at the same document.
import { expect } from '@playwright/test';

import { operatorKey, startServer, type E2EServer } from '../helpers/server';

type JsonObject = Record<string, unknown>;

export const TENANT = 'acme';

// ordersApiDocument is a POST /v1/stores/:storeId/orders endpoint that wants
// an endpoint key, validates its path, query and body, and answers 201.
export function ordersApiDocument(): JsonObject {
	return {
		schemaVersion: 1,
		name: 'Orders API',
		nodes: [
			{
				id: 'place',
				name: 'Place order',
				type: 'kilasflow.apiEndpoint',
				typeVersion: 1,
				position: { x: 0, y: 0 },
				parameters: {
					method: 'POST',
					version: 'v1',
					path: '/stores/:storeId/orders',
					summary: 'Place an order',
					responseMode: 'responseNode',
					authentication: 'apiKey',
					options: {
						rateLimit: 60,
						paramsSchema: JSON.stringify({
							type: 'object',
							properties: { storeId: { type: 'integer', minimum: 1 } }
						}),
						querySchema: JSON.stringify({
							type: 'object',
							properties: { dryRun: { type: 'boolean', description: 'Check the order without placing it' } }
						}),
						bodySchema: JSON.stringify({
							type: 'object',
							required: ['sku', 'quantity'],
							additionalProperties: false,
							properties: {
								sku: { type: 'string', pattern: '^[A-Z0-9-]{3,20}$', description: 'Product code' },
								quantity: { type: 'integer', minimum: 1, maximum: 100 },
								note: { type: 'string', maxLength: 200 }
							}
						})
					}
				}
			},
			{
				id: 'respond',
				name: 'Respond',
				type: 'kilasflow.respondToWebhook',
				typeVersion: 1,
				position: { x: 320, y: 0 },
				parameters: {
					respondWith: 'json',
					responseCode: 201,
					responseBodyJSON: {
						mode: 'expression',
						value:
							'{{ JSON.stringify({ orderId: "ord_" + $json.params.storeId + "_" + $json.body.sku, quantity: $json.body.quantity }) }}'
					},
					responseHeaders: { 'Content-Type': 'application/json' }
				}
			}
		],
		connections: [
			{
				id: 'c1',
				kind: 'main',
				source: { nodeId: 'place', port: 'main' },
				target: { nodeId: 'respond', port: 'main' }
			}
		],
		settings: {}
	};
}

export interface PublishedApi {
	server: E2EServer;
	// baseUrl is the workspace's endpoint root, /endpoints/<handle>.
	baseUrl: string;
	// tenantKey is a management key for the workspace.
	tenantKey: string;
	operatorKey: string;
	workflowId: string;
}

export async function call(
	baseURL: string,
	token: string,
	method: string,
	path: string,
	body?: unknown,
	want = 200
): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: {
			authorization: `Bearer ${token}`,
			...(body === undefined ? {} : { 'content-type': 'application/json' })
		},
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await response.text();
	expect(response.status, `${method} ${path}: ${text}`).toBe(want);
	return text ? JSON.parse(text) : undefined;
}

// publishOrdersApi boots an authenticated instance and leaves the Orders API
// active, with its reference published or not.
export async function publishOrdersApi(options: { publicDocs: boolean }): Promise<PublishedApi> {
	const operator = operatorKey();
	const server = await startServer({ operatorKey: operator });
	try {
		await call(server.baseURL, operator, 'POST', '/tenants', { id: TENANT, name: 'Acme' }, 201);
		if (options.publicDocs) {
			await call(server.baseURL, operator, 'PATCH', `/tenants/${TENANT}`, {
				settings: { endpoints: { publicDocs: true } }
			});
		}
		const key = await call(server.baseURL, operator, 'POST', `/tenants/${TENANT}/api-keys`, { label: 'e2e' }, 201);
		const tenantKey = key.token as string;
		const workflow = await call(server.baseURL, tenantKey, 'POST', '/workflows', ordersApiDocument(), 201);
		await call(server.baseURL, tenantKey, 'POST', `/workflows/${workflow.id}/activate`);
		const listed = await call(server.baseURL, tenantKey, 'GET', '/endpoints');
		expect(listed.items).toHaveLength(1);
		return { server, baseUrl: listed.baseUrl, tenantKey, operatorKey: operator, workflowId: workflow.id };
	} catch (error) {
		await server.close();
		throw error;
	}
}

// mintEndpointKey creates a key the workspace's API callers present in
// X-API-Key, limited to the Orders endpoint.
export async function mintEndpointKey(api: PublishedApi): Promise<string> {
	const created = await call(
		api.server.baseURL,
		api.tenantKey,
		'POST',
		'/endpoint-keys',
		{ name: 'storefront', endpoints: ['POST /v1/stores/:storeId/orders'], rateLimitPerMinute: 120 },
		201
	);
	return created.token as string;
}
