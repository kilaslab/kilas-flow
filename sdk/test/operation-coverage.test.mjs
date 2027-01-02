/**
 * Operation coverage gate.
 *
 * This file is JavaScript on purpose: the SDK typechecks under
 * `moduleResolution: bundler`, which leaves `node:` imports unresolved, and
 * this gate shells out to a helper script and reads files. The mock-transport
 * behaviour tests stay in TypeScript next to it.
 */
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { KilasFlowClient } from '../src/server.ts';

const sdkDir = join(dirname(fileURLToPath(import.meta.url)), '..');

/**
 * The operation surface, from docs/src/content/docs/reference/api-contract.md:
 * every operation id the API declares, and the client method that covers it.
 *
 * Two operations stream rather than answer JSON, so they are covered by a URL
 * builder on the KilasFlowClient instead of a request method — the same
 * precedent `executionEventsUrl` set: a host rendering an icon or opening an
 * event stream wants a URL, not bytes forced through a JSON transport.
 */
const OPERATION_COVERAGE = {
	'create-workflow': 'createWorkflow',
	'list-workflows': 'listWorkflows',
	'get-workflow': 'getWorkflow',
	'update-workflow': 'updateWorkflow',
	'set-workflow-metadata': 'setWorkflowMetadata',
	'delete-workflow': 'deleteWorkflow',
	'run-workflow': 'runWorkflow',
	'activate-workflow': 'activateWorkflow',
	'deactivate-workflow': 'deactivateWorkflow',
	'list-workflow-versions': 'listWorkflowVersions',
	'get-workflow-version': 'getWorkflowVersion',
	'publish-workflow-version': 'publishWorkflowVersion',
	'restore-workflow-version': 'restoreWorkflowVersion',
	'get-workflow-staging': 'getWorkflowStaging',
	'stage-workflow': 'stageWorkflow',
	'unstage-workflow': 'unstageWorkflow',
	'promote-workflow-staging': 'promoteWorkflowStaging',
	'rollback-workflow': 'rollbackWorkflow',
	'list-workflow-publish-events': 'listWorkflowPublishEvents',
	'list-workflow-webhooks': 'listWorkflowWebhooks',
	'list-workflow-triggers': 'listWorkflowTriggers',
	'listen-for-webhook-request': 'listenForWebhookRequest',
	'get-webhook-listen': 'getWebhookListen',
	'stop-webhook-listen': 'stopWebhookListen',
	'get-workflow-contract': 'getWorkflowContract',
	'list-variables': 'listVariables',
	'create-variable': 'createVariable',
	'update-variable': 'updateVariable',
	'delete-variable': 'deleteVariable',
	'workflow-diagnostics': 'getWorkflowDiagnostics',
	'validate-workflow-document': 'validateWorkflowDocument',
	'duplicate-workflow': 'duplicateWorkflow',
	// The host → workflow path: one event, every active workflow listening
	// for it. The operation the embedding guides point a host's backend at.
	'publish-event': 'publishEvent',
	'list-event-subscriptions': 'listEventSubscriptions',
	'list-tools': 'listTools',
	'call-tool': 'callTool',
	'list-executions': 'listExecutions',
	'get-execution': 'getExecution',
	'get-execution-binary': 'getExecutionBinary',
	'cancel-execution': 'cancelExecution',
	'retry-execution': 'retryExecution',
	'delete-execution': 'deleteExecution',
	'eval-expression': 'evalExpression',
	'get-execution-document': 'getExecutionDocument',
	'run-workflow-draft': 'runWorkflowDraft',
	'stream-execution-events': 'executionEventsUrl',
	'list-credential-types': 'listCredentialTypes',
	'test-credential-payload': 'testCredentialPayload',
	'list-credentials': 'listCredentials',
	'create-credential': 'createCredential',
	'get-credential': 'getCredential',
	'update-credential': 'updateCredential',
	'delete-credential': 'deleteCredential',
	'test-credential': 'testCredential',
	login: 'login',
	logout: 'logout',
	'get-me': 'getMe',
	'list-api-keys': 'listApiKeys',
	'create-api-key': 'createApiKey',
	'revoke-api-key': 'revokeApiKey',
	'create-stream-ticket': 'createStreamTicket',
	'list-schedules': 'listSchedules',
	'list-notification-deliveries': 'listNotificationDeliveries',
	'create-schedule': 'createSchedule',
	'update-schedule': 'updateSchedule',
	'delete-schedule': 'deleteSchedule',
	'preview-schedule': 'previewSchedule',
	'list-schedule-timezones': 'listScheduleTimezones',
	'get-overview': 'getOverview',
	'get-usage': 'getUsage',
	'list-endpoints': 'listEndpoints',
	'get-endpoints-openapi': 'getEndpointsOpenAPI',
	'get-endpoint-stats': 'getEndpointStats',
	'list-endpoint-requests': 'listEndpointRequests',
	'get-endpoint-host': 'getEndpointHost',
	'set-endpoint-host': 'setEndpointHost',
	'list-endpoint-hosts': 'listEndpointHosts',
	'remove-endpoint-host': 'removeEndpointHost',
	'delete-endpoint-host': 'deleteEndpointHost',
	'list-endpoint-keys': 'listEndpointKeys',
	'create-endpoint-key': 'createEndpointKey',
	'delete-endpoint-key': 'deleteEndpointKey',
	'list-node-types': 'listNodeTypes',
	'get-node-icon': 'nodeIconUrl',
	'load-node-property-options': 'loadNodePropertyOptions',
	'load-node-property-schema': 'loadNodePropertySchema',
	'get-expression-grammar': 'getExpressionGrammar',
	'import-workflow': 'importWorkflow',
	'import-workflows': 'importWorkflows',
	'convert-workflow-fragment': 'convertWorkflowFragment',
	'export-workflow': 'exportWorkflow',
	'create-embed-session': 'createEmbedSession',
	// The embed-scoped datastore subset (FEAT-1c70nt): the definition and row
	// reads a datastore session may reach, plus the single-row insert proving
	// the write scope. The management surface — DDL, columns, filtered
	// writes, transfer — is covered below (FEAT-nc6z9r), completing what the
	// subset starts.
	'get-datastore': 'getDatastore',
	'get-datastore-endpoint-workflow': 'getDatastoreEndpointWorkflow',
	'list-datastore-rows': 'listDatastoreRows',
	'count-datastore-rows': 'countDatastoreRows',
	'get-datastore-row': 'getDatastoreRow',
	'insert-datastore-row': 'insertDatastoreRow',
	'list-datastores': 'listDatastores',
	'create-datastore': 'createDatastore',
	'rename-datastore': 'renameDatastore',
	'delete-datastore': 'deleteDatastore',
	'clear-datastore': 'clearDatastore',
	'add-datastore-column': 'addDatastoreColumn',
	'rename-datastore-column': 'renameDatastoreColumn',
	'set-datastore-column-unique': 'setDatastoreColumnUnique',
	'delete-datastore-column': 'deleteDatastoreColumn',
	'update-datastore-rows': 'updateDatastoreRows',
	'delete-datastore-rows': 'deleteDatastoreRows',
	'upsert-datastore-row': 'upsertDatastoreRow',
	'increment-datastore-rows': 'incrementDatastoreRows',
	'export-datastore-rows': 'exportDatastoreRows',
	'import-datastore-rows': 'importDatastoreRows',
	'get-datastore-import': 'getDatastoreImport',
	'upload-datastore-file': 'uploadDatastoreFile',
	'download-datastore-file': 'downloadDatastoreFile',
	'clear-datastore-file': 'clearDatastoreFile',
	'get-health': 'getHealth',
	'get-ready': 'getReady',
	'get-updates': 'getUpdates',
	'check-updates': 'checkUpdates',
	// The operator surface: tenants, their accounts, and keys minted for
	// another tenant. The server refuses anything but an operator credential,
	// but every operation is still reachable through a client method.
	'list-tenants': 'listTenants',
	'create-tenant': 'createTenant',
	'get-tenant': 'getTenant',
	'get-tenant-usage': 'getTenantUsage',
	'update-tenant': 'updateTenant',
	// The one operation here that is irreversible, and the only one a caller
	// confirms by repeating it: it reports zero counts once nothing is left.
	'delete-tenant': 'deleteTenant',
	'create-tenant-api-key': 'createTenantApiKey',
	'list-tenant-users': 'listTenantUsers',
	'create-tenant-user': 'createTenantUser',
	'disable-tenant-user': 'disableTenantUser',
	'enable-tenant-user': 'enableTenantUser',
	'set-tenant-user-password': 'setTenantUserPassword'

};

/**
 * Operations with no client method, and why. An entry here must justify itself
 * with a real constraint — "not yet" is not a reason — and the gate below fails
 * on an exclusion without one.
 */
const EXCLUSIONS = {
	// handlers/connected_apps.go: the apps a person let in to /mcp.
	'list-connected-apps':
		'It lists the apps people signed in to /mcp, for the Settings page. A host manages its tenants, not the ' +
		'assistants of the people in them.',
	'disconnect-app': 'It is the button beside that list.',
	'get-app-request':
		'It is what the page that asks "let this app in?" reads. It takes only the session of a signed-in person, ' +
		'which a KilasFlowClient, holding a key, never has.',
	'answer-app-request': 'It is the answer to that page, and takes only the same session.',
	// handlers/setup.go: the page a new server opens with.
	'get-setup':
		'It says whether the server still waits for its owner account, which is over before a host has a key to ' +
		'make a client with. Only the setup page of the dashboard asks.',
	'create-owner':
		'It creates the account of the person who runs the server, once, and answers with a session cookie for ' +
		'their browser. A KilasFlowClient reads only the JSON body and holds a key that exists only after an ' +
		'owner or an operator key does. A setup without a browser uses `kilasflow -create-owner` or the ' +
		'bootstrap settings.',
	// handlers/oauth.go: the sign-in is bound to the browser that starts it.
	'start-credential-oauth':
		'The Google sign-in is bound to the browser that starts it, and a backend client cannot be that browser. ' +
		'The response sets an HttpOnly nonce cookie scoped to the OAuth callback and the callback completes only ' +
		'when that cookie comes back with the state ("this sign-in was not started in this browser"); the state ' +
		'also records the starting request\'s Origin as the postMessage target and, unless server.public_url is ' +
		'set, the redirect URI comes from its Host. A KilasFlowClient runs on a host\'s server with a bearer key and its transport reads only the ' +
		'JSON body, so the cookie would stay in the server process while the end user\'s browser opened the ' +
		'returned authorizeUrl without it and was refused at the callback. An embed session is refused the ' +
		'whole /credentials mutation prefix and the browser entry carries no API client by design, so the ' +
		'only caller is the first-party dashboard in its own session.',
	// handlers/execution_chat_reply.go: answers the editor's own chat dock.
	'reply-to-execution-chat':
		'It answers a Respond to Chat question in a run the editor\'s chat dock started, and only a member\'s ' +
		'dashboard session may call it: the handler answers 403 to an API key and to an embed session (both are ' +
		'also refused at the scope gate), and the node waits only in a run whose actor is a signed-in member. A ' +
		'KilasFlowClient holds a bearer key, so every call it could make would be refused; a host\'s own chat ' +
		'goes through the public Chat Trigger, whose Respond to Chat sessions answer at /webhook/<route>.'
};

const execFileAsync = promisify(execFile);

async function liveOperationIds() {
	const workspace = await mkdtemp(join(tmpdir(), 'kilasflow-sdk-coverage-'));
	try {
		const specPath = join(workspace, 'openapi.json');
		await execFileAsync(process.execPath, ['scripts/dump-openapi.mjs', specPath], {
			cwd: sdkDir,
			timeout: 300_000
		});
		const document = JSON.parse(await readFile(specPath, 'utf8'));
		return Object.values(document.paths).flatMap((pathItem) =>
			Object.values(pathItem)
				.map((operation) => operation.operationId)
				.filter((id) => typeof id === 'string')
		);
	} finally {
		await rm(workspace, { recursive: true, force: true });
	}
}

describe('operation coverage', () => {
	it('names a real client method for every covered operation', () => {
		for (const [operation, method] of Object.entries(OPERATION_COVERAGE)) {
			expect(
				typeof KilasFlowClient.prototype[method],
				`${operation} names ${method}, which does not exist on KilasFlowClient`
			).toBe('function');
		}
	});

	/**
	 * `sdk/README.md` is baked into the immutable tarball, so a total or a
	 * missing method name there cannot be corrected for a published version:
	 * the count and the method list are asserted against the coverage map,
	 * which the test above ties to the live document.
	 */
	it('states the same surface in the shipped README', async () => {
		const readme = await readFile(join(sdkDir, 'README.md'), 'utf8');
		const methods = Object.values(OPERATION_COVERAGE);
		const unnamed = methods.filter((method) => !readme.includes(`\`${method}\``));
		expect(unnamed, `methods the shipped README never names: ${unnamed.join(', ')}`).toEqual([]);

		const stated = readme.match(/all\s+(\d+)\s+under `\/api\/v1`/);
		expect(stated, 'the README no longer states how many operations the surface covers').not.toBeNull();
		expect(Number(stated[1]), 'the README states a different total than the coverage map').toBe(
			Object.keys(OPERATION_COVERAGE).length
		);
	});

	// Boots a real binary, so this is the slowest test in the package by far.
	// That is the point: the document comes from the server, never from a
	// checked-in copy, so a new handler without a client method fails here.
	it(
		'covers every operation the server declares',
		{ timeout: 300_000 },
		async () => {
			const operationIds = await liveOperationIds();

			const missing = operationIds.filter((id) => !(id in OPERATION_COVERAGE) && !(id in EXCLUSIONS));
			expect(missing, `operations with no client method and no exclusion: ${missing.join(', ')}`).toEqual([]);

			const stale = Object.keys(OPERATION_COVERAGE).filter((id) => !operationIds.includes(id));
			expect(stale, `covered operations the server no longer declares: ${stale.join(', ')}`).toEqual([]);

			const unjustified = Object.entries(EXCLUSIONS).filter(([, reason]) => !reason.trim());
			expect(unjustified, 'exclusions without a stated reason').toEqual([]);
		}
	);
});
