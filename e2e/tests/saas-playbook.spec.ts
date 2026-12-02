import { randomBytes } from 'node:crypto';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { test, expect } from '../fixtures';
import { withEnv } from '../fixtures/epic-external';
import { loadDocPage, sh } from '../helpers/doc-snippets';
import { startServer } from '../helpers/server';

// FEAT-n010f0. The SaaS integration playbook's commands, run from the page.
//
// The spec reads docs/src/content/docs/guides/saas-playbook.md and runs every
// `sh` block in the page's order against a server with authentication on, then
// builds the recipe's workflow from the two node documents the page prints and
// compares the contract the page quotes with the one the server answers. The
// page's `js`/`ts` blocks are type-checked by `make docs-snippets-check`.
//
// Closest existing test: none runs with authentication on. The Go API tests
// cover each endpoint; what is new here is that the requests come from the
// page, so the page cannot drift from the product. A block the page gains
// without a step here fails the last assertion.
//
// What is substituted, and nothing else: the page's example addresses
// (`https://flows.example.com`, `https://app.example.com`) become this
// instance's, and its `wf_…` and `cred_…` placeholders become ids the earlier
// steps created. The variables a block reads (`$TENANT_KEY`, `$OLD_KEY` and so
// on) hold what the earlier blocks printed, as they would in a reader's shell.

const playbookPage = 'docs/src/content/docs/guides/saas-playbook.md';

// The JSON documents a block's curl commands printed, in order.
function jsonDocuments(stdout: string): any[] {
	return stdout
		.split('\n')
		.filter((line) => line.trim().startsWith('{'))
		.map((line) => JSON.parse(line));
}

async function api(baseURL: string, key: string, method: string, path: string, body?: unknown): Promise<{ status: number; body: any }> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: { Authorization: `Bearer ${key}`, 'content-type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await response.text();
	return { status: response.status, body: text === '' ? null : JSON.parse(text) };
}

test('the SaaS playbook works as written: every command on the page runs against a server with authentication on', async ({
	stub
}) => {
	const doc = await loadDocPage(playbookPage);
	const cwd = await mkdtemp(join(tmpdir(), 'kilasflow-playbook-'));
	const operatorKey = `kfa1_${randomBytes(6).toString('hex')}_${randomBytes(32).toString('hex')}`;
	// The variables the page's "Run the server for this" table lists. The embed
	// signing key, the encryption key and the allowed origin come from the
	// harness, which sets the same variables.
	const server = await withEnv(
		{
			KILASFLOW_AUTH_ENABLED: 'true',
			KILASFLOW_AUTH_SIGNING_KEY: randomBytes(32).toString('base64'),
			KILASFLOW_AUTH_OPERATOR_KEY: operatorKey,
			KILASFLOW_AUTH_BOOTSTRAP_EMAIL: 'owner@example.com',
			KILASFLOW_BOOTSTRAP_PASSWORD: randomBytes(16).toString('hex')
		},
		() => startServer({ allowedOrigin: stub.origin })
	);
	const hostOrigin = stub.origin;
	const run = (id: string, code: string, env: Record<string, string> = {}): Promise<string> =>
		sh(code.replaceAll('https://flows.example.com', server.baseURL).replaceAll('https://app.example.com', hostOrigin), {
			cwd,
			env: { BASE: server.baseURL, OP: `Authorization: Bearer ${operatorKey}`, KILASFLOW_AUTH_OPERATOR_KEY: operatorKey, ...env }
		}).catch((error) => {
			throw new Error(`playbook block "${id}": ${(error as Error).message}`);
		});

	try {
		// 1. Provision a tenant and its first key.
		const [tenant, firstKey] = jsonDocuments(await run('provision', doc.block('provision')));
		expect(tenant).toMatchObject({ id: 'acme', name: 'Acme' });
		// The answer the block's last comment shows.
		expect(firstKey).toMatchObject({ label: 'acme backend', id: expect.stringMatching(/^key_/), createdAt: expect.any(String) });
		expect(firstKey.token).toMatch(/^kfa1_[0-9a-f]+_.+/);
		expect(firstKey.token.split('_')[1]).toBe(firstKey.prefix);
		// "A taken id answers 409."
		expect((await api(server.baseURL, operatorKey, 'POST', '/tenants', { id: 'acme', name: 'Acme' })).status).toBe(409);

		// 2. Rotate. The block is three steps a reader does one after another,
		// because the third needs the token the first printed.
		const [mint, storeTheToken, revoke] = doc.block('rotate').split(/\n\s*\n/);
		expect(storeTheToken.trim().split('\n').every((line) => line.startsWith('#'))).toBe(true);
		const [secondKey] = jsonDocuments(await run('rotate', mint, { OLD_KEY: firstKey.token }));
		expect(secondKey.token).toMatch(/^kfa1_/);
		expect(secondKey.token).not.toBe(firstKey.token);
		await run('rotate', revoke, { OLD_KEY_ID: firstKey.id, NEW_KEY: secondKey.token });
		expect((await api(server.baseURL, firstKey.token, 'GET', '/workflows')).status).toBe(401);
		expect((await api(server.baseURL, secondKey.token, 'GET', '/workflows')).status).toBe(200);
		const tenantKey: string = secondKey.token;

		// 5. Mint an embed session, for a workflow made the way step 4 makes one.
		const workflow = await api(server.baseURL, tenantKey, 'POST', '/workflows', {
			schemaVersion: 1,
			name: 'Welcome flow',
			nodes: [],
			connections: [],
			settings: {}
		});
		expect(workflow.status).toBe(201);
		const [session] = jsonDocuments(
			await run('embed-session', doc.block('embed-session').replaceAll('wf_…', workflow.body.id), { TENANT_KEY: tenantKey })
		);
		expect(session.token).toMatch(/^kfe1\./);
		expect(session.origin).toBe(hostOrigin);
		expect(session.embedUrl).toBe(`/embed/${workflow.body.id}`);
		expect([...session.scopes].sort()).toEqual(['workflow:read', 'workflow:run', 'workflow:write']);
		// "The token is valid for 15 minutes by default."
		const lifetime = new Date(session.expiresAt).getTime() - Date.now();
		expect(lifetime).toBeGreaterThan(14 * 60_000);
		expect(lifetime).toBeLessThanOrEqual(15 * 60_000);

		// 7. Provision a credential. The secret is never returned.
		const [credential] = jsonDocuments(await run('credential', doc.block('credential'), { TENANT_KEY: tenantKey }));
		expect(credential).toMatchObject({
			name: 'CRM token',
			type: 'httpBearerAuth',
			fields: { token: '••••••••' },
			allowedDomains: ['api.crm.example.com']
		});
		expect(credential.id).toMatch(/^cred_/);

		// The recipe: the two nodes the page prints, wired in the order of its
		// diagram, with the header credential the page says the trigger checks.
		const toolSecret = randomBytes(16).toString('hex');
		const header = await api(server.baseURL, tenantKey, 'POST', '/credentials', {
			name: 'Tool caller',
			type: 'httpHeaderAuth',
			fields: { name: 'X-Reference-Key', value: toolSecret }
		});
		expect(header.status).toBe(201);
		const hook = JSON.parse(doc.block('tool-webhook').replaceAll('cred_…', header.body.id));
		const answer = JSON.parse(doc.block('tool-respond'));
		const tool = await api(server.baseURL, tenantKey, 'POST', '/workflows', {
			schemaVersion: 1,
			name: 'Order lookup tool',
			nodes: [hook, answer],
			connections: [{ id: 'c1', kind: 'main', source: { nodeId: hook.id, port: 'main' }, target: { nodeId: answer.id, port: 'main' } }],
			settings: {}
		});
		expect(tool.status, JSON.stringify(tool.body)).toBe(201);
		expect((await api(server.baseURL, tenantKey, 'POST', `/workflows/${tool.body.id}/activate`)).status).toBe(200);
		// "Activate the workflow, then read its address."
		const webhooks = await api(server.baseURL, tenantKey, 'GET', `/workflows/${tool.body.id}/webhooks`);
		const toolRoute: string = webhooks.body[0].url;
		const callTool = (headers: Record<string, string>): Promise<Response> =>
			fetch(`${server.baseURL}${toolRoute}`, {
				method: 'POST',
				headers: { 'Content-Type': 'application/json', ...headers },
				body: JSON.stringify({ orderId: 'A-1001' })
			});
		const first = await callTool({ 'X-Reference-Key': toolSecret, 'X-Tool-Call-Id': 'call-1' });
		expect(first.status).toBe(200);
		expect(await first.json()).toEqual({ orderId: 'A-1001', status: 'shipped' });
		// A repeated call id starts nothing and does not get the first answer.
		const repeat = await callTool({ 'X-Reference-Key': toolSecret, 'X-Tool-Call-Id': 'call-1' });
		expect(repeat.status).toBe(200);
		expect(await repeat.json()).toMatchObject({ duplicate: true, executionId: expect.stringMatching(/^exec_/) });
		expect((await callTool({ 'X-Tool-Call-Id': 'call-2' })).status).toBe(401);

		// The declared contract the page quotes, against the one the server gives
		// for the workflow it describes: a sub-workflow trigger that declares
		// `email` and `limit`, active.
		const quoted = JSON.parse(doc.block('contract'));
		const callable = await api(server.baseURL, tenantKey, 'POST', '/workflows', {
			schemaVersion: 1,
			name: quoted.name,
			nodes: [
				{
					id: quoted.entry.nodeId,
					name: quoted.entry.nodeName,
					type: quoted.entry.nodeType,
					typeVersion: 1,
					position: { x: 0, y: 0 },
					parameters: {
						inputSource: 'fields',
						workflowInputs: {
							values: Object.entries(quoted.input.schema.properties).map(([name, schema]) => ({
								name,
								type: (schema as { type: string }).type
							}))
						}
					}
				}
			],
			connections: [],
			settings: {}
		});
		expect(callable.status, JSON.stringify(callable.body)).toBe(201);
		expect((await api(server.baseURL, tenantKey, 'POST', `/workflows/${callable.body.id}/activate`)).status).toBe(200);
		const contract = (await api(server.baseURL, tenantKey, 'GET', `/workflows/${callable.body.id}/contract`)).body;
		expect(contract.workflowId).toBe(callable.body.id);
		expect(contract.versionId).toMatch(/^wfv_/);
		const { $schema: _schema, ...answered } = contract;
		expect({ ...answered, workflowId: 'wf_…', versionId: 'wfv_…' }).toEqual(quoted);

		// 10. Delete the tenant. Sent twice, as the page says to confirm it.
		const [deleted] = jsonDocuments(await run('delete-tenant', doc.block('delete-tenant')));
		expect(deleted).toMatchObject({ tenantId: 'acme', tenantRemoved: true });
		expect(deleted.removed.api_keys).toBeGreaterThan(0);
		expect(deleted.removed.credentials).toBe(2);
		const [again] = jsonDocuments(await run('delete-tenant', doc.block('delete-tenant')));
		expect(again).toMatchObject({ tenantId: 'acme', tenantRemoved: false });
		expect(Object.values(again.removed as Record<string, number>).every((count) => count === 0)).toBe(true);
		expect((await api(server.baseURL, tenantKey, 'GET', '/workflows')).status).toBe(401);

		// Every command and document block on the page was used above.
		expect(doc.unused()).toEqual([]);
	} finally {
		await server.close();
		await rm(cwd, { recursive: true, force: true });
	}
});
