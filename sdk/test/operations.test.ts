import { describe, expect, it, vi } from 'vitest';

import { KilasFlowClient } from '../src/server.js';

/** Records what the SDK sent so a test can assert on the request, not a mock. */
function recordingFetch(response: { status?: number; body?: unknown; headers?: Record<string, string> } = {}) {
	const calls: Array<{ url: string; init: RequestInit }> = [];
	const fetchImpl = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
		calls.push({ url: String(url), init: init ?? {} });
		const status = response.status ?? 200;
		const headers = new Headers({ 'Content-Type': 'application/json', ...(response.headers ?? {}) });
		if (status === 204) return new Response(null, { status: 204, headers });
		return new Response(JSON.stringify(response.body ?? {}), { status, headers });
	}) as unknown as typeof globalThis.fetch;
	return { calls, fetchImpl };
}

function client(fetchImpl: typeof globalThis.fetch) {
	return new KilasFlowClient({ baseUrl: 'https://flows.example', fetch: fetchImpl });
}

function pathOf(call: { url: string }): string {
	const url = new URL(call.url);
	return `${url.pathname}${url.search}`;
}

describe('partial and draft runs', () => {
	it('names the destination on a run of a saved revision', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.runWorkflow('wf-1', undefined, { destinationNodeId: 'node-b', destinationMode: 'exclusive' });
		// A mode without a destination says nothing, so nothing is sent.
		await sdk.runWorkflow('wf-1', { n: 1 }, { destinationMode: 'exclusive' });

		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ destinationNodeId: 'node-b', destinationMode: 'exclusive' });
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual({ input: { n: 1 } });
	});

	it('marks a test run on both run endpoints and sends nothing for an ordinary one', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);
		const document = { schemaVersion: 1, name: 'Unsaved', nodes: [], connections: [], settings: {} };

		await sdk.runWorkflow('wf-1', undefined, { test: true });
		await sdk.runWorkflow('wf-1', undefined, { test: false });
		await sdk.runWorkflowDraft('wf-1', document, { test: true });

		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ test: true });
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual({});
		expect(JSON.parse(String(calls[2]!.init.body))).toEqual({ document, test: true });
	});

	it('sends an unsaved draft to the draft run and reads back the document that ran', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);
		const document = { schemaVersion: 1, name: 'Unsaved', nodes: [], connections: [], settings: {} };

		await sdk.runWorkflowDraft('wf-1', document, { destinationNodeId: 'node-b', triggerNodeId: '' });
		await sdk.getExecutionDocument('exec-1');

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'POST /api/v1/workflows/wf-1/run-draft',
			'GET /api/v1/executions/exec-1/document'
		]);
		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ document, destinationNodeId: 'node-b' });
	});
});

describe('workflow history', () => {
	it('targets the documented endpoints', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.listWorkflowVersions('wf-1', { limit: 10, cursor: 'abc' });
		await sdk.publishWorkflowVersion('wf-1', 'wfv-1', 'ship it');
		await sdk.restoreWorkflowVersion('wf-1', 'wfv-1');
		await sdk.listWorkflowPublishEvents('wf-1');

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'GET /api/v1/workflows/wf-1/versions?limit=10&cursor=abc',
			'POST /api/v1/workflows/wf-1/versions/wfv-1/publish',
			'POST /api/v1/workflows/wf-1/versions/wfv-1/restore',
			'GET /api/v1/workflows/wf-1/publish-events'
		]);
	});

	it('sends no body when a publish has no audit reason', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		await client(fetchImpl).publishWorkflowVersion('wf-1', 'wfv-1');

		expect(calls[0]!.init.body).toBeUndefined();
		expect(new Headers(calls[0]!.init.headers).get('Content-Type')).toBeNull();
	});

	it('sends the reason when one is given', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		await client(fetchImpl).restoreWorkflowVersion('wf-1', 'wfv-1', 'bad deploy');

		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ reason: 'bad deploy' });
	});
});

describe('staging', () => {
	it('targets the documented endpoints', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.getWorkflowStaging('wf/1');
		await sdk.stageWorkflow('wf-1', { credentials: { live: 'test' } });
		await sdk.promoteWorkflowStaging('wf-1', { versionId: 'wfv-2', reason: 'tried' });
		await sdk.rollbackWorkflow('wf-1');
		await sdk.unstageWorkflow('wf-1');
		await sdk.listEndpoints(undefined, { environment: 'staging' });
		await sdk.getEndpointsOpenAPI(undefined, { environment: 'staging' });
		await sdk.listExecutions({ environment: 'staging' });

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'GET /api/v1/workflows/wf%2F1/staging',
			'PUT /api/v1/workflows/wf-1/staging',
			'POST /api/v1/workflows/wf-1/staging/promote',
			'POST /api/v1/workflows/wf-1/rollback',
			'DELETE /api/v1/workflows/wf-1/staging',
			'GET /api/v1/endpoints?environment=staging',
			'GET /api/v1/endpoints/openapi.json?environment=staging',
			'GET /api/v1/executions?environment=staging'
		]);
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual({ credentials: { live: 'test' } });
		expect(JSON.parse(String(calls[2]!.init.body))).toEqual({ versionId: 'wfv-2', reason: 'tried' });
	});
});

describe('credentials', () => {
	it('targets the documented endpoints', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);
		const body = { name: 'prod', type: 'api-key', fields: { token: 'secret' } };

		await sdk.listCredentialTypes();
		await sdk.createCredential(body);
		await sdk.getCredential('cred-1');
		await sdk.updateCredential('cred-1', body);
		await sdk.testCredential('cred-1');
		await sdk.testCredentialPayload('api-key', { fields: { token: 'candidate' } });

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'GET /api/v1/credential-types',
			'POST /api/v1/credentials',
			'GET /api/v1/credentials/cred-1',
			'PUT /api/v1/credentials/cred-1',
			'POST /api/v1/credentials/cred-1/test',
			'POST /api/v1/credential-types/api-key/test'
		]);
	});

	it('returns nothing for a credential delete', async () => {
		const { fetchImpl } = recordingFetch({ status: 204 });
		await expect(client(fetchImpl).deleteCredential('cred-1')).resolves.toBeUndefined();
	});

	it('returns the typed probe result rather than an opaque body', async () => {
		const probe = { ok: false, detail: 'connection refused' };
		const { fetchImpl } = recordingFetch({ body: probe });
		await expect(client(fetchImpl).testCredential('cred-1')).resolves.toEqual(probe);
	});
});

describe('authentication and keys', () => {
	it('targets the documented endpoints', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.login({ email: 'owner@example.com', password: 's3cret' });
		await sdk.getMe();
		await sdk.listApiKeys();
		await sdk.createApiKey('ci');
		await sdk.revokeApiKey('key-1');
		await sdk.createStreamTicket('exec-1');

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'POST /api/v1/auth/login',
			'GET /api/v1/auth/me',
			'GET /api/v1/api-keys',
			'POST /api/v1/api-keys',
			'DELETE /api/v1/api-keys/key-1',
			'POST /api/v1/stream-tickets'
		]);
		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({
			email: 'owner@example.com',
			password: 's3cret'
		});
		expect(JSON.parse(String(calls[3]!.init.body))).toEqual({ label: 'ci' });
		expect(JSON.parse(String(calls[5]!.init.body))).toEqual({ executionId: 'exec-1' });
	});

	it('returns nothing for a logout', async () => {
		const { fetchImpl } = recordingFetch({ status: 204 });
		await expect(client(fetchImpl).logout()).resolves.toBeUndefined();
	});
});

describe('notifications', () => {
	it('reads the delivery log with its filters', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: [] });
		await client(fetchImpl).listNotificationDeliveries({ status: 'dead', limit: 10 });

		expect(calls).toHaveLength(1);
		expect(calls[0]!.init.method).toBe('GET');
		const url = new URL(calls[0]!.url);
		expect(url.pathname).toBe('/api/v1/notifications/deliveries');
		expect(url.searchParams.get('status')).toBe('dead');
		expect(url.searchParams.get('limit')).toBe('10');
	});
});

describe('schedules', () => {
	it('completes the surface listSchedules starts', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);
		const schedule = { workflowId: 'wf-1', cron: '*/5 * * * *', active: true };

		await sdk.createSchedule(schedule);
		await sdk.updateSchedule('sched-1', schedule);
		await sdk.deleteSchedule('sched-1');
		await sdk.previewSchedule({ cron: 'TZ=Asia/Jakarta 0 9 * * 1-5', locale: 'id' });
		await sdk.listScheduleTimezones();
		await sdk.getOverview();

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'POST /api/v1/schedules',
			'PUT /api/v1/schedules/sched-1',
			'DELETE /api/v1/schedules/sched-1',
			'GET /api/v1/schedules/preview?cron=TZ%3DAsia%2FJakarta+0+9+*+*+1-5&locale=id',
			'GET /api/v1/schedules/timezones',
			'GET /api/v1/overview'
		]);
	});

	it('returns nothing for a schedule delete', async () => {
		const { fetchImpl } = recordingFetch({ status: 204 });
		await expect(client(fetchImpl).deleteSchedule('sched-1')).resolves.toBeUndefined();
	});
});

// Closest existing tests are the schedules ones above; executions had no
// request-shape test of their own to extend.
describe('executions', () => {
	it('retries on the original revision with no body, and on the current one by name', async () => {
		const { calls, fetchImpl } = recordingFetch({ status: 201, body: { id: 'exec-2', retryOf: 'exec-1' } });
		const sdk = client(fetchImpl);
		const controller = new AbortController();

		await sdk.retryExecution('exec-1');
		await sdk.retryExecution('exec-1', controller.signal);
		await sdk.retryExecution('exec-1', { useCurrentRevision: true, signal: controller.signal });
		await sdk.retryExecution('exec-1', { useCurrentRevision: false });

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual(
			Array(4).fill('POST /api/v1/executions/exec-1/retry')
		);
		expect(calls.map((call) => call.init.body)).toEqual([
			undefined,
			undefined,
			JSON.stringify({ useCurrentRevision: true }),
			undefined
		]);
		// The transport composes the caller's signal with its own timeout, so
		// the signal is checked by what it does: aborting the caller's aborts
		// the request made with it, in either position.
		controller.abort();
		expect(calls.map((call) => call.init.signal?.aborted)).toEqual([false, true, true, false]);
	});

	it('deletes one execution and returns nothing', async () => {
		const { calls, fetchImpl } = recordingFetch({ status: 204 });
		await expect(client(fetchImpl).deleteExecution('exec/1')).resolves.toBeUndefined();
		expect(`${calls[0]!.init.method} ${pathOf(calls[0]!)}`).toBe('DELETE /api/v1/executions/exec%2F1');
	});

	it('passes the start bounds of a listing through as written', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: { items: [] } });
		await client(fetchImpl).listExecutions({
			startedAfter: '2026-12-01T00:00:00Z',
			startedBefore: '2026-12-02T00:00:00Z'
		});
		const url = new URL(calls[0]!.url);
		expect(url.searchParams.get('startedAfter')).toBe('2026-12-01T00:00:00Z');
		expect(url.searchParams.get('startedBefore')).toBe('2026-12-02T00:00:00Z');
	});
});

describe('node catalogue', () => {
	it('targets the documented endpoints', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);
		const input = { property: 'table', parameters: { database: 'app' } };

		await sdk.listNodeTypes();
		await sdk.loadNodePropertyOptions('postgres', input);
		await sdk.loadNodePropertySchema('postgres', input);
		await sdk.getExpressionGrammar();

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'GET /api/v1/node-types',
			'POST /api/v1/node-types/postgres/load-options',
			'POST /api/v1/node-types/postgres/load-schema',
			'GET /api/v1/expression-grammar'
		]);
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual(input);
	});

	it('builds icon URLs without touching the network', () => {
		const { fetchImpl } = recordingFetch();
		const sdk = client(fetchImpl);

		expect(sdk.nodeIconUrl('postgres')).toBe('https://flows.example/api/v1/node-types/postgres/icon');
		expect(sdk.nodeIconUrl('postgres', { theme: 'dark', version: '1' })).toBe(
			'https://flows.example/api/v1/node-types/postgres/icon?version=1&theme=dark'
		);
		// A type name is a path segment, not a path.
		expect(sdk.nodeIconUrl('../../etc')).toBe('https://flows.example/api/v1/node-types/..%2F..%2Fetc/icon');
	});
});

describe('interop', () => {
	it('passes the foreign document through untouched inside a typed envelope', async () => {
		const n8n = { nodes: [{ name: 'Start' }], connections: {} };
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		await client(fetchImpl).importWorkflow({ workflow: n8n, name: 'Migrated' });

		const [call] = calls;
		expect(`${call!.init.method} ${new URL(call!.url).pathname}`).toBe('POST /api/v1/workflows/import');
		expect(JSON.parse(String(call!.init.body))).toEqual({ workflow: n8n, name: 'Migrated' });
	});

	it('converts pasted n8n nodes without saving anything', async () => {
		const fragment = { nodes: [{ name: 'Start', type: 'n8n-nodes-base.manualTrigger' }], connections: {} };
		const converted = {
			nodes: [{ id: 'start', name: 'Start', type: 'kilasflow.manual' }],
			connections: [],
			unsupported: []
		};
		const { calls, fetchImpl } = recordingFetch({ body: converted });
		const result = await client(fetchImpl).convertWorkflowFragment({ workflow: fragment });

		// A translator, not a write: one POST, no workflow id, and the foreign
		// document reaches the server exactly as the caller built it.
		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'POST /api/v1/workflows/convert'
		]);
		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ workflow: fragment });
		expect(result).toEqual(converted);
	});

	it('exports as n8n JSON', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		await client(fetchImpl).exportWorkflow('wf-1');

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'GET /api/v1/workflows/wf-1/export?format=n8n'
		]);
	});
});

describe('system', () => {
	it('targets the liveness and readiness probes', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.getHealth();
		await sdk.getReady();

		expect(calls.map((call) => `${call.init.method} ${new URL(call.url).pathname}`)).toEqual([
			'GET /api/v1/health',
			'GET /api/v1/ready'
		]);
	});
});

describe('tenant deletion', () => {
	it('targets the documented endpoint and returns the typed removal counts', async () => {
		const { calls, fetchImpl } = recordingFetch({
			body: {
				tenantId: 'acme',
				tenantRemoved: true,
				removed: { workflows: 2, tenants: 1, schedules: 0 },
				datastoreTables: 1,
				binaries: { executions: 1, files: 3, bytes: 4096 }
			}
		});

		// A tenant id is a path segment, not a path: the id reaches the server
		// exactly as it was given, so a slash cannot name the tenant next door.
		const deletion = await client(fetchImpl).deleteTenant('acme/../globex');

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'DELETE /api/v1/tenants/acme%2F..%2Fglobex'
		]);
		// The counts are what makes a deletion verifiable, so the typed result
		// has to be the server's document rather than an opaque body.
		expect(deletion).toEqual({
			tenantId: 'acme',
			tenantRemoved: true,
			removed: { workflows: 2, tenants: 1, schedules: 0 },
			datastoreTables: 1,
			binaries: { executions: 1, files: 3, bytes: 4096 }
		});
	});
});

describe('tenant settings', () => {
	it('patches the encoded tenant path with the merge patch as given', async () => {
		const tenant = {
			id: 'acme/x',
			name: 'Acme',
			createdAt: '2026-11-26T00:00:00Z',
			userCount: 0,
			settings: { rateLimit: { runPerMinute: 30 } },
			settingsVersion: 1
		};
		const { calls, fetchImpl } = recordingFetch({ body: tenant });
		const patch = { settings: { rateLimit: { runPerMinute: 30, webhookPerMinute: null } } };

		const updated = await client(fetchImpl).updateTenant('acme/x', patch);

		expect(calls.map((call) => `${call.init.method} ${pathOf(call)}`)).toEqual([
			'PATCH /api/v1/tenants/acme%2Fx'
		]);
		expect(JSON.parse(String(calls[0]?.init.body))).toEqual(patch);
		expect(updated).toEqual(tenant);
	});
});

describe('host events', () => {
	it('publishes one event and returns the fan-out report', async () => {
		const { calls, fetchImpl } = recordingFetch({
			body: { matched: [{ workflowId: 'wf-1', executionId: 'exec-1' }], filtered: [] }
		});
		const sdk = client(fetchImpl);

		const result = await sdk.publishEvent(
			{ eventId: 'evt-1', type: 'message.received', payload: { contactId: 'c-1' }, customData: { customer: 'Sari' } },
			{ idempotencyKey: 'publish-1' }
		);

		expect(calls[0]!.init.method).toBe('POST');
		expect(pathOf(calls[0]!)).toBe('/api/v1/events');
		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({
			eventId: 'evt-1',
			type: 'message.received',
			payload: { contactId: 'c-1' },
			customData: { customer: 'Sari' }
		});
		expect(new Headers(calls[0]!.init.headers).get('Idempotency-Key')).toBe('publish-1');
		expect(result.matched).toEqual([{ workflowId: 'wf-1', executionId: 'exec-1' }]);
	});

	it('sends only the type when nothing else was given', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: { matched: [], filtered: [] } });
		await client(fetchImpl).publishEvent({ type: 'booking.created' });

		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ type: 'booking.created' });
		expect(new Headers(calls[0]!.init.headers).get('Idempotency-Key')).toBeNull();
	});
});

describe('event subscriptions', () => {
	it('lists the types workflows listen for', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: { types: ['contact.tagged', 'message.received'] } });

		expect(await client(fetchImpl).listEventSubscriptions()).toEqual(['contact.tagged', 'message.received']);
		expect(calls[0]!.init.method).toBe('GET');
		expect(pathOf(calls[0]!)).toBe('/api/v1/events/subscriptions');
	});
});

describe('tools', () => {
	it('lists the published tools', async () => {
		const tool = { name: 'check_status', description: 'Looks up a repair.', inputSchema: { type: 'object' }, workflowId: 'wf-1', workflowName: 'Status', nodeId: 'n' };
		const { calls, fetchImpl } = recordingFetch({ body: { tools: [tool] } });

		expect(await client(fetchImpl).listTools()).toEqual([tool]);
		expect(calls[0]!.init.method).toBe('GET');
		expect(pathOf(calls[0]!)).toBe('/api/v1/tools');
	});

	it('calls one with its input, context and key', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: { status: 'succeeded', executionId: 'exec-1', result: { ready: true } } });
		const sdk = client(fetchImpl);

		const answer = await sdk.callTool(
			'check status',
			{ input: { receipt: 'SRV-1' }, context: { contact: 'c-1' }, customData: { customer: 'Sari' } },
			{ idempotencyKey: 'call-1' }
		);

		expect(calls[0]!.init.method).toBe('POST');
		expect(pathOf(calls[0]!)).toBe('/api/v1/tools/check%20status/call');
		expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ input: { receipt: 'SRV-1' }, context: { contact: 'c-1' }, customData: { customer: 'Sari' } });
		expect(new Headers(calls[0]!.init.headers).get('Idempotency-Key')).toBe('call-1');
		expect(answer.result).toEqual({ ready: true });

		await sdk.callTool('opening_hours');
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual({});
	});
});

describe('host metadata', () => {
	it('creates with metadata and replaces it without a revision body', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: {} });
		const sdk = client(fetchImpl);

		await sdk.createWorkflow({
			schemaVersion: 1,
			name: 'Sales reply',
			nodes: [],
			connections: [],
			settings: {},
			metadata: { externalRef: 'rule-7', folder: 'sales' }
		});
		await sdk.setWorkflowMetadata('wf 1', { folder: 'archive' });
		await sdk.setWorkflowMetadata('wf-1', {});

		expect(JSON.parse(String(calls[0]!.init.body)).metadata).toEqual({ externalRef: 'rule-7', folder: 'sales' });
		expect(calls[1]!.init.method).toBe('PUT');
		expect(pathOf(calls[1]!)).toBe('/api/v1/workflows/wf%201/metadata');
		expect(JSON.parse(String(calls[1]!.init.body))).toEqual({ metadata: { folder: 'archive' } });
		// An empty map is sent, not dropped: it is how a host clears the labels.
		expect(JSON.parse(String(calls[2]!.init.body))).toEqual({ metadata: {} });
	});

	it('filters the list by repeated metadata parameters', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: [] });
		const sdk = client(fetchImpl);

		await sdk.listWorkflows({ metadata: { folder: 'sales', 'acme:takesOverReply': true, ref: 'a=b,c' }, limit: 50 });
		const url = new URL(calls[0]!.url);
		expect(url.searchParams.getAll('metadata')).toEqual(['folder=sales', 'acme:takesOverReply', 'ref=a=b,c']);
		expect(url.searchParams.get('limit')).toBe('50');

		// The signal-only call it took before still works and sends no query.
		const controller = new AbortController();
		await sdk.listWorkflows(controller.signal);
		expect(pathOf(calls[1]!)).toBe('/api/v1/workflows');
		controller.abort();
		expect(calls[1]!.init.signal?.aborted).toBe(true);
	});

	it('refuses a filter key the server would read as a different key', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: [] });
		await expect(client(fetchImpl).listWorkflows({ metadata: { 'a=b': 'c' } })).rejects.toThrow(/cannot hold "="/);
		expect(calls).toHaveLength(0);
	});

	it('filters executions by repeated customData parameters', async () => {
		const { calls, fetchImpl } = recordingFetch({ body: { items: [] } });
		const sdk = client(fetchImpl);

		await sdk.listExecutions({ workflowId: 'wf_1', customData: { orderId: 'A-1', customer: true, note: 'a=b' } });
		const url = new URL(calls[0]!.url);
		expect(url.searchParams.getAll('customData')).toEqual(['orderId=A-1', 'customer', 'note=a=b']);
		expect(url.searchParams.get('workflowId')).toBe('wf_1');

		// No filter sends no customData parameter at all.
		await sdk.listExecutions();
		expect(new URL(calls[1]!.url).searchParams.has('customData')).toBe(false);

		await expect(sdk.listExecutions({ customData: { 'a=b': 'c' } })).rejects.toThrow(/cannot hold "="/);
		expect(calls).toHaveLength(2);
	});
});
