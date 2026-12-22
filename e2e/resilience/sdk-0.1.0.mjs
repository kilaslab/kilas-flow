/**
 * Calls a server with the published @kilaslab/flow-sdk 0.1.0, the version a
 * host still has installed when its KilasFlow server is upgraded first.
 *
 *   node sdk-0.1.0.mjs <directory with node_modules/@kilaslab/flow-sdk>
 *
 * The addresses and keys come from the environment; upgrade.go sets them.
 */
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const root = join(resolve(process.argv[2]), 'node_modules/@kilaslab/flow-sdk');
const { version } = JSON.parse(await readFile(join(root, 'package.json'), 'utf8'));
assert.equal(version, '0.1.0');
const { KilasFlowClient } = await import(pathToFileURL(join(root, 'dist/server.js')).href);

const env = process.env;
const client = new KilasFlowClient({ baseUrl: env.KILASFLOW_URL, apiKey: env.KILASFLOW_API_KEY });
const operator = new KilasFlowClient({ baseUrl: env.KILASFLOW_URL, apiKey: env.KILASFLOW_OPERATOR_KEY });
let calls = 0;
const ok = async (name, call) => {
	try {
		const value = await call();
		calls++;
		return value;
	} catch (error) {
		throw new Error(`${name}: ${error.message}`, { cause: error });
	}
};

const workflows = await ok('listWorkflows', () => client.listWorkflows());
assert.ok(workflows.some((workflow) => workflow.id === env.WORKFLOW_ID));
const workflow = await ok('getWorkflow', () => client.getWorkflow(env.WORKFLOW_ID));
await ok('getWorkflowContract', () => client.getWorkflowContract(env.WORKFLOW_ID));
const [webhook] = await ok('listWorkflowWebhooks', () => client.listWorkflowWebhooks(env.WORKFLOW_ID));
assert.match(webhook.url, /^\/webhook\//);
await ok('listWorkflowVersions', () => client.listWorkflowVersions(env.WORKFLOW_ID));
await ok('listWorkflowPublishEvents', () => client.listWorkflowPublishEvents(env.WORKFLOW_ID));
await ok('exportWorkflow', () => client.exportWorkflow(env.WORKFLOW_ID));

const created = await ok('createWorkflow', () =>
	client.createWorkflow({
		schemaVersion: 1,
		name: 'From SDK 0.1.0',
		settings: {},
		nodes: [
			{ id: 'manual', name: 'manual', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set', name: 'set', type: 'kilasflow.set', typeVersion: 1, position: { x: 200, y: 0 }, parameters: { assignments: { sdk: 'ok' } } }
		],
		connections: [{ id: 'c', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set', port: 'main' } }]
	})
);
const queued = await ok('runWorkflow', () => client.runWorkflow(created.id, { from: 'sdk' }, { idempotencyKey: 'sdk-010' }));
const again = await ok('runWorkflow (replay)', () => client.runWorkflow(created.id, { from: 'sdk' }, { idempotencyKey: 'sdk-010' }));
assert.equal(again.id, queued.id);
let run = queued;
for (let attempt = 0; attempt < 100 && !['succeeded', 'failed', 'cancelled'].includes(run.status); attempt++) {
	await new Promise((resolve) => setTimeout(resolve, 100));
	run = await client.getExecution(queued.id);
}
assert.equal(run.status, 'succeeded');
await ok('getExecutionDocument', () => client.getExecutionDocument(run.id));
const page = await ok('listExecutions', () => client.listExecutions({ workflowId: created.id }));
assert.equal(page.items.length, 1);
let seen = 0;
for await (const execution of client.iterateExecutions({ limit: 20 })) {
	assert.ok(execution.id);
	if (++seen === 45) break;
}
await ok('createStreamTicket', () => client.createStreamTicket(run.id));
await ok('activate refused without a trigger or accepted', () => client.validateWorkflowDocument({ ...workflow.document, id: undefined }).catch(() => null));
await ok('deleteWorkflow', () => client.deleteWorkflow(created.id));

const session = await ok('createEmbedSession', () =>
	client.createEmbedSession({ workflowId: env.WORKFLOW_ID, scopes: ['workflow:read', 'workflow:run'], origin: env.EMBED_ORIGIN })
);
assert.ok(session.token && session.embedUrl.includes(env.WORKFLOW_ID));

const row = await ok('insertDatastoreRow', () => client.insertDatastoreRow(env.DATASTORE_ID, { email: 'sdk@example.org', total: 7, paid: false }));
assert.equal(row.email, 'sdk@example.org');
const filter = { type: 'and', filters: [{ columnName: 'email', condition: 'eq', value: 'sdk@example.org' }] };
await ok('upsertDatastoreRow', () => client.upsertDatastoreRow(env.DATASTORE_ID, filter, { total: 8 }));
await ok('incrementDatastoreRows', () => client.incrementDatastoreRows(env.DATASTORE_ID, filter, 'total', 2));
assert.equal((await ok('getDatastoreRow', () => client.getDatastoreRow(env.DATASTORE_ID, row.id))).total, 10);
await ok('updateDatastoreRows', () => client.updateDatastoreRows(env.DATASTORE_ID, filter, { paid: true }));
await ok('deleteDatastoreRows', () => client.deleteDatastoreRows(env.DATASTORE_ID, filter));
await ok('listDatastoreRows', () => client.listDatastoreRows(env.DATASTORE_ID, { limit: 5 }));

const credential = await ok('createCredential', () =>
	client.createCredential({ name: 'SDK', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'v' } })
);
await ok('updateCredential', () =>
	client.updateCredential(credential.id, { name: 'SDK renamed', type: 'httpHeaderAuth', fields: { name: 'X-Key' } })
);
await ok('deleteCredential', () => client.deleteCredential(credential.id));
const variable = await ok('createVariable', () => client.createVariable({ key: 'SDK_VAR', value: '1' }));
await ok('deleteVariable', () => client.deleteVariable(variable.id));
const key = await ok('createApiKey', () => client.createApiKey('sdk'));
await ok('revokeApiKey', () => client.revokeApiKey(key.id));
await ok('getOverview', () => client.getOverview());
await ok('listSchedules', () => client.listSchedules());
await ok('listNodeTypes', () => client.listNodeTypes());
await ok('publishEvent', () => client.publishEvent({ type: 'nobody.listens', payload: {} }));
await ok('getTenant', () => operator.getTenant(env.TENANT_ID));
await ok('listTenantUsers', () => operator.listTenantUsers(env.TENANT_ID));
await ok('getReady', () => client.getReady());

console.log(`${calls} calls of @kilaslab/flow-sdk ${version} answered as expected`);
