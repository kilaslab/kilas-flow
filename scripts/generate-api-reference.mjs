/**
 * Renders the public API reference into the docs site from a real binary.
 *
 * The OpenAPI document comes from a KilasFlow server built and booted right
 * here via scripts/openapi-spec.mjs — never from a checked-in copy — so the
 * reference cannot describe an endpoint the server does not serve. Both the
 * web client and the host SDK already consume that module; this is the third
 * consumer and inherits the same property.
 *
 * Usage:
 *
 *   node scripts/generate-api-reference.mjs          # regenerate the pages
 *   node scripts/generate-api-reference.mjs --check  # fail if any page is stale
 *
 * The pages are committed and the check runs in CI (the `drift` job), the
 * same arrangement as the web API client and the SDK types. The docs build
 * itself stays Node-only: it never boots a binary, so a prose change never
 * needs a Go toolchain.
 *
 * Two things the OpenAPI document cannot express are curated in this file
 * rather than derived from it, because they are behaviour, not shape:
 *
 * - the embed verdict per operation is read from
 *   scripts/embed-permits/embed-permits.json, which `go run ./scripts/embed-permits`
 *   writes by asking internal/api/middleware's EmbedPermit (the gate EmbedAuth
 *   enforces) about every operation; only the checks a handler adds after the
 *   gate are curated here, and the run fails when one contradicts the table;
 * - the SSE behaviour prose (sequencing, terminal events, Last-Event-ID
 *   resume, the 20-second heartbeat) mirrors internal/api/handlers/executions.go
 *   and internal/events/events.go;
 * - the WorkflowValidationIssue payload mirrors
 *   internal/api/handlers/workflows.go.
 *
 * Every operation gets one curl call, its parameters, a table of the body it
 * takes and a JSON skeleton of what it answers, all resolved from the
 * document's own schemas. A body that two operations on a page answer with is
 * printed once. TypeScript is in the SDK reference.
 *
 * The same run publishes the document itself as docs/public/openapi.json,
 * so the site serves the exact spec the pages were rendered from.
 *
 * If any of those sources changes shape, update the curated block beside it.
 * If the OpenAPI document gains an operation this file does not map to a
 * contract group, the run fails naming the operation id — that is the check
 * that keeps a new endpoint from shipping undocumented.
 */

import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { dumpOpenAPISpec } from './openapi-spec.mjs';

const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const docsDir = join(repoDir, 'docs', 'src', 'content', 'docs', 'reference');
const generatedDir = join(docsDir, 'api');
const tmpSpecPath = join(repoDir, '.tmp', 'api-reference-openapi.json');

// Contract groups, in the order docs/src/content/docs/reference/api-contract.md
// presents them. Every operation in the live document must appear in exactly
// one group; an unmapped operation id fails the run.
const groups = [
	{ slug: 'workflows', title: 'Workflows', blurb: 'Create, read, update, run, activate and version workflows.', operations: ['create-workflow', 'validate-workflow-document', 'list-workflows', 'get-workflow', 'list-workflow-webhooks', 'listen-for-webhook-request', 'get-webhook-listen', 'stop-webhook-listen', 'list-workflow-triggers', 'get-workflow-contract', 'update-workflow', 'set-workflow-metadata', 'delete-workflow', 'run-workflow', 'run-workflow-draft', 'duplicate-workflow', 'activate-workflow', 'deactivate-workflow', 'list-workflow-versions', 'get-workflow-version', 'publish-workflow-version', 'restore-workflow-version', 'list-workflow-publish-events', 'workflow-diagnostics', 'get-workflow-staging', 'stage-workflow', 'unstage-workflow', 'promote-workflow-staging', 'rollback-workflow'] },
	{ slug: 'executions', title: 'Executions', blurb: 'List, read, follow, cancel, retry and delete executions, and download their files.', operations: ['list-executions', 'get-execution', 'get-execution-document', 'get-execution-binary', 'cancel-execution', 'retry-execution', 'reply-to-execution-chat', 'delete-execution', 'eval-expression', 'stream-execution-events'] },
	{ slug: 'credentials', title: 'Credentials', blurb: 'Credential types and stored credentials. No operation returns a secret.', operations: ['list-credential-types', 'test-credential-payload', 'list-credentials', 'create-credential', 'get-credential', 'update-credential', 'delete-credential', 'test-credential', 'start-credential-oauth'] },
	{ slug: 'auth', title: 'Authentication and keys', blurb: 'The first account, sign-in, API keys and stream tickets.', operations: ['get-setup', 'create-owner', 'login', 'logout', 'get-me', 'list-api-keys', 'create-api-key', 'revoke-api-key', 'get-app-request', 'answer-app-request', 'list-connected-apps', 'disconnect-app', 'create-stream-ticket'] },
	{ slug: 'schedules', title: 'Schedules', blurb: 'Schedules that start a workflow.', intro: ['A cron you send here is read in UTC. To use another zone, start it with `TZ=Area/City`, for example `TZ=Asia/Jakarta 0 9 * * *`. `CRON_TZ=` works too, and the cron may have a field for seconds in front.', 'A **Schedule** node is different. Its cron is read in the workflow\u2019s `timezone` setting, then in the server\u2019s `execution.default_timezone`, and in UTC when neither is set. The `cron` you get back starts with `TZ=` and that zone, unless it is UTC.'], operations: ['list-schedules', 'create-schedule', 'update-schedule', 'delete-schedule', 'preview-schedule', 'list-schedule-timezones'] },
	{ slug: 'overview', title: 'Overview', blurb: 'The counts of a tenant in one request: workflows, schedules, credentials and the last day of executions.', operations: ['get-overview'] },
	{ slug: 'usage', title: 'Usage', blurb: 'Executions, run time, node runs and model tokens of a tenant, for billing and quotas.', operations: ['get-usage'] },
	{ slug: 'endpoints', title: 'Endpoints', blurb: 'The API endpoints of a tenant, their public addresses and the keys of their callers.', operations: ['list-endpoints', 'get-endpoints-openapi', 'get-endpoint-host', 'set-endpoint-host', 'delete-endpoint-host', 'get-endpoint-stats', 'list-endpoint-requests', 'list-endpoint-keys', 'create-endpoint-key', 'delete-endpoint-key'] },
	{ slug: 'variables', title: 'Variables', blurb: 'Values that every workflow of a tenant reads as `$vars.KEY`.', operations: ['list-variables', 'create-variable', 'update-variable', 'delete-variable'] },
	{ slug: 'notifications', title: 'Notifications', blurb: 'The log of the notifications sent to a tenant.', operations: ['list-notification-deliveries'] },
	{ slug: 'host-events', title: 'Host events', blurb: 'Publish an event from your app, and every active workflow that listens for it runs.', operations: ['publish-event', 'list-event-subscriptions'] },
	{ slug: 'tools', title: 'Tools', blurb: 'List the workflows that your own AI agent can use as tools, and call one by name.', operations: ['list-tools', 'call-tool'] },
	{ slug: 'nodes', title: 'Node types', blurb: 'The nodes of a server, their icons, the choices of a field and the expression grammar.', operations: ['list-node-types', 'get-node-icon', 'load-node-property-options', 'load-node-property-schema', 'get-expression-grammar'] },
	{ slug: 'datastores', title: 'Datastores', blurb: 'Data tables: their columns, rows and files, import from CSV, JSON or NDJSON, and export to CSV.', operations: ['list-datastores', 'create-datastore', 'get-datastore', 'get-datastore-endpoint-workflow', 'rename-datastore', 'delete-datastore', 'add-datastore-column', 'rename-datastore-column', 'set-datastore-column-unique', 'delete-datastore-column', 'insert-datastore-row', 'get-datastore-row', 'list-datastore-rows', 'count-datastore-rows', 'update-datastore-rows', 'upsert-datastore-row', 'increment-datastore-rows', 'delete-datastore-rows', 'clear-datastore', 'import-datastore-rows', 'get-datastore-import', 'export-datastore-rows', 'upload-datastore-file', 'download-datastore-file', 'clear-datastore-file'] },
	{ slug: 'tenants', title: 'Tenants and accounts', blurb: 'Tenants, their users and their API keys, for the operator of a server.', intro: ['Every operation here needs the operator\u2019s key: an API key of the operator tenant. A customer\u2019s key and a signed-in session are refused.'], operations: ['list-tenants', 'create-tenant', 'get-tenant', 'update-tenant', 'delete-tenant', 'list-tenant-users', 'create-tenant-user', 'disable-tenant-user', 'enable-tenant-user', 'set-tenant-user-password', 'create-tenant-api-key', 'get-tenant-usage', 'list-endpoint-hosts', 'remove-endpoint-host'] },
	{ slug: 'interop', title: 'Interop', blurb: 'Import workflows from n8n, and export them.', operations: ['import-workflow', 'import-workflows', 'convert-workflow-fragment', 'export-workflow'] },
	{ slug: 'embed', title: 'Embed', blurb: 'Create a session that opens the embedded editor on one workflow, one data table or one folder.', operations: ['create-embed-session'] },
	{ slug: 'system', title: 'System', blurb: 'Whether the server is up, ready and up to date.', operations: ['get-health', 'get-ready', 'get-updates', 'check-updates'] },
];

// The SSE event names, with the Go types huma registers for them. The run
// asserts every one is present in the live document as a named schema. An
// event marked `unsent` is declared in Go and published by no code yet, so the
// page leaves it out.
const sseEvents = [
	{ name: 'execution.started', schema: 'ExecutionStartedEvent', terminal: false },
	{ name: 'execution.completed', schema: 'ExecutionCompletedEvent', terminal: true },
	{ name: 'execution.failed', schema: 'ExecutionFailedEvent', terminal: true },
	{ name: 'execution.cancelled', schema: 'ExecutionCancelledEvent', terminal: true },
	{ name: 'node.started', schema: 'NodeStartedEvent', terminal: false },
	{ name: 'node.output', schema: 'NodeOutputEvent', terminal: false, unsent: true },
	{ name: 'node.completed', schema: 'NodeCompletedEvent', terminal: false },
	{ name: 'node.failed', schema: 'NodeFailedEvent', terminal: false },
	{ name: 'execution.waiting', schema: 'ExecutionWaitingEvent', terminal: false },
	{ name: 'workflow.saved', schema: 'WorkflowSavedEvent', terminal: false, unsent: true },
	{ name: 'webhook.response', schema: 'WebhookResponseEvent', terminal: false },
	{ name: 'code.console', schema: 'CodeConsoleEvent', terminal: false },
	{ name: 'ai.model.started', schema: 'AIModelStartedEvent', terminal: false },
	{ name: 'ai.model.delta', schema: 'AIModelDeltaEvent', terminal: false },
	{ name: 'ai.model.completed', schema: 'AIModelCompletedEvent', terminal: false },
	{ name: 'ai.model.failed', schema: 'AIModelFailedEvent', terminal: false },
	{ name: 'ai.tool.started', schema: 'AIToolStartedEvent', terminal: false },
	{ name: 'ai.tool.completed', schema: 'AIToolCompletedEvent', terminal: false },
	{ name: 'ai.tool.failed', schema: 'AIToolFailedEvent', terminal: false },
	{ name: 'ai.tool.waiting', schema: 'AIToolWaitingEvent', terminal: false },
	{ name: 'ai.tool.progress', schema: 'AIToolProgressEvent', terminal: false },
	{ name: 'ai.agent.completed', schema: 'AIAgentCompletedEvent', terminal: false },
	{ name: 'ai.agent.failed', schema: 'AIAgentFailedEvent', terminal: false },
	{ name: 'execution.event', schema: 'OtherEvent', terminal: false },
];

// oneLine makes a Go description fit a paragraph or a table cell: a pipe is
// escaped everywhere, a tag or an asterisk only outside code spans.
function oneLine(text) {
	return String(text ?? '')
		.replace(/\s+/g, ' ')
		.trim()
		.split(/(`[^`]*`)/)
		.map((piece, index) => (index % 2 ? piece : piece.replace(/[<*]/g, '\\$&')).replace(/\|/g, '\\|'))
		.join('');
}

function listed(items, last = 'and') {
	return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} ${last} ${items.at(-1)}`;
}

const code = (value) => `\`${value}\``;

// typeName is a schema's type as a reader says it. Go marshals a nil slice as
// null, so the document types every list as "array or null"; the null says
// nothing about what to send.
function typeName(schema, schemas) {
	const [resolved] = resolveRef(schema, schemas);
	if (!resolved || typeof resolved !== 'object') return 'any';
	const types = (Array.isArray(resolved.type) ? resolved.type : [resolved.type]).filter((type) => type && type !== 'null');
	if (types.length === 0) return 'any';
	if (types[0] === 'array') {
		const item = typeName(resolved.items, schemas);
		return item === 'any' ? 'array' : `array of ${item}`;
	}
	return types.join(' or ');
}

// describe is a field's description with the values it takes.
function describe(description, schema) {
	const values = (schema?.enum ?? schema?.items?.enum ?? []).filter((value) => value !== '');
	const parts = [];
	if (description) parts.push(/[.?!]$/.test(description) ? description : `${description}.`);
	if (values.length > 0) parts.push(`One of ${listed(values.map(code), 'or')}.`);
	return parts.join(' ');
}

// table drops every column that no row fills.
function table(headings, rows) {
	const kept = headings.map((_, index) => index === 0 || rows.some((row) => row[index]));
	const line = (cells) => `| ${cells.filter((_, index) => kept[index]).join(' | ')} |`;
	return [line(headings), line(headings.map(() => '---')), ...rows.map(line), ''];
}

// Texts the Go types repeat on every operation they apply to. The page says
// them once: the idempotency rules in their guide, the operator's key at the
// top of its group. One that no longer matches fails the run.
const repeated = [
	{
		text: ': 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request\'s outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.',
		short: '.'
	},
	{
		text: ' 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request\'s outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.',
		short: ''
	},
	{
		text: ' Requires the operator credential: an API key scoped to the operator tenant. Any other principal, a customer\'s key or any session, is refused.',
		short: ''
	}
];

function withoutRepeats(text) {
	let short = String(text ?? '').replace(/\s+/g, ' ').trim();
	for (const entry of repeated) {
		if (!short.includes(entry.text)) continue;
		entry.used = true;
		short = short.replace(entry.text, entry.short);
	}
	return short;
}

function assertRepeatsAreUsed() {
	const unused = repeated.filter((entry) => !entry.used);
	if (unused.length > 0) {
		throw new Error(`api-reference: no operation says this any more, so update \`repeated\` in scripts/generate-api-reference.mjs: ${unused.map((entry) => entry.text).join(' / ')}`);
	}
}

// The bodies the curl calls send. A generated skeleton says "string" where a
// reader needs to see a value, so the calls people copy have one of their own.
// checkBody fails the run when one no longer fits the document.
const helloWorkflow = {
	schemaVersion: 1,
	name: 'Hello',
	nodes: [{ id: 'start', name: 'Start', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }],
	connections: [],
	settings: {}
};
const byEmail = { type: 'and', filters: [{ columnName: 'email', condition: 'eq', value: 'ada@example.com' }] };
const requestBodies = {
	'create-workflow': helloWorkflow,
	'validate-workflow-document': helloWorkflow,
	'update-workflow': helloWorkflow,
	'set-workflow-metadata': { metadata: { externalRef: 'rule-7', folder: 'sales' } },
	'run-workflow-draft': { document: helloWorkflow },
	'run-workflow': { input: { orderId: 42 } },
	'retry-execution': { useCurrentRevision: true },
	'reply-to-execution-chat': { sessionId: 'session-1', chatInput: 'Yes, go ahead' },
	'eval-expression': { expression: '{{ $json.total * 2 }}', nodeId: 'start' },
	'test-credential-payload': { fields: { apiKey: 'sk-...' } },
	'create-credential': { name: 'Acme', type: 'httpHeaderAuth', fields: { name: 'X-Api-Key', value: 'secret' }, allowedDomains: ['api.acme.example'] },
	'update-credential': { name: 'Acme', fields: { value: 'new-secret' } },
	'create-owner': { email: 'ada@example.com', password: 'a long password' },
	'login': { email: 'ada@example.com', password: 'a long password' },
	'create-api-key': { label: 'nightly-sync' },
	'create-schedule': { workflowId: 'WORKFLOW_ID', cron: 'TZ=Asia/Jakarta 0 9 * * *', active: true },
	'update-schedule': { cron: 'TZ=Asia/Jakarta 0 9 * * *', active: false },
	'create-endpoint-key': { name: 'mobile-app' },
	'set-endpoint-host': { host: 'api.acme.com' },
	'create-variable': { key: 'REGION', value: 'jakarta' },
	'update-variable': { key: 'REGION', value: 'bandung' },
	'publish-event': { type: 'order.created', payload: { orderId: 42 } },
	'call-tool': { input: { orderId: 42 } },
	'create-datastore': { name: 'customers', columns: [{ name: 'email', type: 'string' }, { name: 'plan', type: 'string' }] },
	'rename-datastore': { name: 'clients' },
	'add-datastore-column': { name: 'visits', type: 'number' },
	'rename-datastore-column': { name: 'tier' },
	'insert-datastore-row': { values: { email: 'ada@example.com', plan: 'pro' } },
	'update-datastore-rows': { filter: byEmail, values: { plan: 'free' } },
	'upsert-datastore-row': { filter: byEmail, values: { email: 'ada@example.com', plan: 'pro' } },
	'increment-datastore-rows': { filter: byEmail, column: 'visits', amount: 1 },
	'delete-datastore-rows': { filter: byEmail },
	'create-tenant': { id: 'acme', name: 'Acme' },
	'update-tenant': { settings: { limits: { maxActiveWorkflows: 20 } } },
	'create-tenant-user': { email: 'ada@acme.example', name: 'Ada', password: 'a long password' },
	'set-tenant-user-password': { password: 'a new long password' },
	'create-tenant-api-key': { label: 'acme-backend' },
	'create-stream-ticket': { executionId: 'EXECUTION_ID' },
	'create-embed-session': { workflowId: 'WORKFLOW_ID', scopes: ['workflow:read', 'workflow:write'], origin: 'https://app.example.com' }
};

function checkBody(operationId, body, schema, schemas) {
	const wrong = [];
	const check = (value, against, path) => {
		const [resolved] = resolveRef(against, schemas);
		if (Array.isArray(value)) value.forEach((entry, index) => check(entry, resolved?.items, `${path}[${index}]`));
		if (!resolved?.properties || !value || typeof value !== 'object' || Array.isArray(value)) return;
		for (const [key, entry] of Object.entries(value)) {
			if (resolved.properties[key]) check(entry, resolved.properties[key], `${path}.${key}`);
			else wrong.push(`${path}.${key} is unknown`);
		}
		for (const key of resolved.required ?? []) if (!(key in value)) wrong.push(`${path}.${key} is missing`);
	};
	check(body, schema, 'body');
	if (wrong.length > 0) throw new Error(`api-reference: requestBodies['${operationId}'] does not fit the document: ${wrong.join(', ')}`);
	return body;
}

// resolve follows one $ref into the document's components, returning the
// schema object and its registered name. Anything else is returned as it is
// with an empty name.
function resolveRef(schema, schemas) {
	if (!schema || typeof schema !== 'object' || typeof schema.$ref !== 'string') return [schema, ''];
	const name = schema.$ref.split('/').pop();
	return [schemas[name], name];
}

// fieldRows flattens an object schema into one row per field, nesting dotted
// paths for objects and, where `lists` is set, `[]` for lists of objects. The
// descriptions are the ones the Go types declare.
function fieldRows(schema, schemas, { lists = false, visiting = [], prefix = '' } = {}) {
	const rows = [];
	for (const [key, property] of Object.entries(schema.properties ?? {})) {
		if (key === '$schema') continue;
		const [resolved, name] = resolveRef(property, schemas);
		rows.push({
			path: `${prefix}${key}`,
			required: (schema.required ?? []).includes(key),
			type: typeName(property, schemas),
			description: describe(oneLine(property.description ?? resolved?.description), resolved),
		});
		const [item, itemName] = resolved?.items ? resolveRef(resolved.items, schemas) : [undefined, ''];
		const [nested, nestedName, step] = resolved?.properties ? [resolved, name, '.'] : lists && item?.properties ? [item, itemName, '[].'] : [];
		if (!nested || visiting.length >= 3 || visiting.includes(nestedName)) continue;
		rows.push(...fieldRows(nested, schemas, { lists, visiting: [...visiting, nestedName], prefix: `${prefix}${key}${step}` }));
	}
	return rows;
}

// exampleValue renders one placeholder value for a property, from what the
// document itself carries first — a default, an example, an enum's first
// value — and from the property's shape and name second. The result is a
// skeleton, not a record: it shows which field goes where, and the prose
// above it says what the fields mean.
function exampleValue(name, schema, schemas, depth = 0) {
	if (!schema || typeof schema !== 'object') return null;
	// The document types many fields as `["array", "null"]` or similar unions
	// with null, because that is how Go's `[]T` marshals. For an example the
	// non-null arm is the one a reader can learn the shape from.
	const types = Array.isArray(schema.type) ? schema.type : [schema.type];
	if (schema.default !== undefined) return schema.default;
	const example = Array.isArray(schema.examples) ? schema.examples[0] : undefined;
	if (example !== undefined) return example;
	if (Array.isArray(schema.enum) && schema.enum.length > 0) return schema.enum[0];
	if (typeof schema.const !== 'undefined') return schema.const;
	if (types.includes('array')) {
		const item = exampleValue(name, schema.items, schemas, depth);
		return item === null || item === undefined ? [] : [item];
	}
	if (types.includes('object')) {
		if (depth >= 3 || !schema.properties) return {};
		const built = {};
		for (const [key, property] of Object.entries(schema.properties)) {
			if (key === '$schema') continue;
			built[key] = exampleValue(key, property, schemas, depth + 1);
		}
		return built;
	}
	if (types.includes('string')) {
		if (schema.format === 'date-time') return '2026-01-02T15:04:05Z';
		if (/url/i.test(name)) return 'https://flows.example';
		if (/email/i.test(name)) return 'user@example.com';
		return 'string';
	}
	if (types.includes('integer') || types.includes('number')) return 0;
	if (types.includes('boolean')) return false;
	if (schema.oneOf || schema.anyOf) {
		const first = (schema.oneOf ?? schema.anyOf)[0];
		return exampleValue(name, first, schemas, depth);
	}
	if (schema.$ref) return exampleValue(name, schemas[schema.$ref.split('/').pop()], schemas, depth);
	return null;
}

// minimalExample builds a request skeleton from the required fields (plus any
// field carrying a default); fullExample builds a response skeleton from every
// field, because that is what a reader is learning to read.
function minimalExample(schema, schemas) {
	const built = {};
	for (const [key, property] of Object.entries(schema.properties ?? {})) {
		if (key === '$schema') continue;
		const required = (schema.required ?? []).includes(key);
		if (!required && property.default === undefined) continue;
		built[key] = exampleValue(key, property, schemas);
	}
	return built;
}

function fullExample(schema, schemas) {
	const built = {};
	for (const [key, property] of Object.entries(schema.properties ?? {})) {
		if (key === '$schema') continue;
		built[key] = exampleValue(key, property, schemas);
	}
	return built;
}

// curlExample renders the call. Path parameters keep their `{name}` braces so
// a reader can see what to substitute.
function curlExample(path, method, operation, body) {
	const success = Object.entries(operation.responses ?? {}).find(([status]) => status.startsWith('2'))?.[1];
	const answers = Object.keys(success?.content ?? {});
	const query = (operation.parameters ?? []).filter((parameter) => parameter.in === 'query' && parameter.required).map((parameter) => `${parameter.name}={${parameter.name}}`);
	const flags = [];
	if (method !== 'GET') flags.push(`-X ${method}`);
	if (answers.includes('text/event-stream')) flags.push('-N');
	if (answers.includes('application/octet-stream')) flags.push('-o file');
	const lines = [['curl', ...flags, `"$KILASFLOW_HOST${path}${query.length > 0 ? `?${query.join('&')}` : ''}"`].join(' ')];
	const needsKey = !Array.isArray(operation.security) || operation.security.some((way) => 'apiKey' in way);
	if (needsKey) lines.push('  -H "Authorization: Bearer $KILASFLOW_API_KEY"');
	else if (operation.security.length > 0) lines.push('  -b "__Host-kilasflow_session=$SESSION"');
	if (body) {
		lines.push(`  -H "content-type: ${body.type}"`);
		if (body.example === undefined) {
			lines.push('  --data-binary @file');
		} else {
			const flat = JSON.stringify(body.example);
			const text = flat.length > 72 ? JSON.stringify(body.example, null, 2) : flat;
			lines.push(`  -d '${text.replaceAll("'", "'\\''")}'`);
		}
	}
	return lines.join(' \\\n');
}

// The embed permit table. Every allow and deny below comes from
// scripts/embed-permits/embed-permits.json, which `go run ./scripts/embed-permits`
// writes by asking the real gate (internal/api/middleware.EmbedPermit — the
// decision EmbedAuth enforces) about every operation, once per embed scope. Nothing
// in this file restates a rule: when the gate changes and the table is not
// regenerated, `make generate-embed-permits-check` fails, and when the table
// and these pages disagree, `make generate-api-reference-check` does.
//
// What the gate cannot see is curated in `embedNotes`: the checks the handlers
// add after the gate lets a request through. The run fails when the table
// refuses an operation a note covers, so a note cannot go on describing one
// the server no longer allows.
const permitTablePath = join(repoDir, 'scripts', 'embed-permits', 'embed-permits.json');

async function loadPermitTable(byId) {
	let table;
	try {
		table = JSON.parse(await readFile(permitTablePath, 'utf8'));
	} catch (error) {
		throw new Error(`api-reference: cannot read ${permitTablePath}: ${error.message}. Run \`make generate-embed-permits\`.`);
	}
	const stale = [];
	for (const [id, found] of byId) {
		const entry = table.operations?.[id];
		if (!entry) stale.push(`${id} is missing from the table`);
		else if (entry.method !== found.method || entry.path !== found.path) {
			stale.push(`${id} is ${entry.method} ${entry.path} in the table but ${found.method} ${found.path} in the document`);
		}
	}
	for (const id of Object.keys(table.operations ?? {})) {
		if (!byId.has(id)) stale.push(`${id} is in the table but not in the document`);
	}
	if (stale.length > 0) {
		throw new Error(`api-reference: the embed permit table does not match the OpenAPI document (${stale.join('; ')}). Run \`make generate-embed-permits\`.`);
	}
	for (const note of embedNotes) {
		for (const id of note.operations) {
			const verdict = embedVerdictOf(table, id);
			if (verdict.allowing.length === 0) {
				throw new Error(`api-reference: embedNotes has a note for ${id}, but the embed permit table refuses it. Update embedNotes in scripts/generate-api-reference.mjs.`);
			}
		}
	}
	// Every operation a workspace session may call needs the handler-level
	// check that goes with it, and no note may describe one it may not.
	for (const id of Object.keys(table.operations)) {
		const open = workspaceAllowing(table, id).length > 0;
		if (open !== Object.hasOwn(workspaceNotes, id)) {
			throw new Error(`api-reference: the embed permit table says a workspace session is ${open ? 'allowed' : 'refused'} ${id}, but workspaceNotes ${open ? 'has no note for it' : 'describes it'}. Update workspaceNotes in scripts/generate-api-reference.mjs.`);
		}
	}
	return table;
}

// workspaceAllowing is the workspace scopes that open one operation.
function workspaceAllowing(table, operationId) {
	const entry = table.operations[operationId];
	return (table.workspaceScopes ?? []).filter((scope) => entry.workspace?.[scope]?.allow);
}

// What the handlers add to the four operations a workspace session (one host
// metadata folder) may call: the gate opens them by scope, and only the store
// knows which workflows are in the folder.
const workspaceNotes = {
	'list-workflows': 'The list holds only the workflows in the session’s folder, without their metadata. A `metadata` filter answers `403`.',
	'get-workflow': 'A workflow outside the session’s folder answers `404`.',
	'create-workflow': 'The workflow is created in the session’s folder. A body with `metadata` answers `403`, and the session’s confinement applies.',
	'duplicate-workflow': 'A workflow outside the session’s folder answers `404`. The copy goes in the folder and keeps no other metadata.'
};

// embedVerdictOf reads one operation's verdicts out of the table.
function embedVerdictOf(table, operationId) {
	const entry = table.operations[operationId];
	if (!entry) throw new Error(`api-reference: operation ${operationId} is not in the embed permit table. Run \`make generate-embed-permits\`.`);
	const scopes = table.subjects.flatMap((subject) => subject.scopes);
	const allowing = scopes.filter((scope) => entry.verdicts[scope]?.allow);
	return { entry, scopes, allowing };
}

const checkedDocument = 'What would run is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.';

const embedNotes = [
	{
		operations: ['list-node-types', 'get-node-icon', 'load-node-property-schema'],
		text: 'It answers with the nodes of the session’s own tenant.'
	},
	{
		operations: ['load-node-property-options'],
		text: 'It works only for the session’s own workflow.'
	},
	{
		operations: ['list-credentials'],
		text: 'The list holds only the credentials the session’s [confinement](/guides/embed-sessions/#confinement) allows.'
	},
	{
		operations: ['publish-workflow-version'],
		text: 'The version is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.'
	},
	{
		operations: ['run-workflow'],
		text: checkedDocument
	},
	{
		operations: ['retry-execution'],
		text: `A run of another workflow answers \`404\`, also when the session’s workflow started it as a sub-workflow. ${checkedDocument}`
	},
	{
		operations: ['cancel-execution'],
		text: 'A run of another workflow answers `404`, also when the session’s workflow started it as a sub-workflow.'
	},
	{
		operations: ['list-executions'],
		text: '`workflowId` must name the session’s own workflow.'
	},
	{
		operations: ['get-execution', 'get-execution-document', 'get-execution-binary', 'eval-expression', 'stream-execution-events'],
		text: 'A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.'
	},
	{
		operations: ['get-datastore', 'get-datastore-endpoint-workflow', 'list-datastore-rows', 'count-datastore-rows', 'get-datastore-row', 'export-datastore-rows', 'insert-datastore-row', 'update-datastore-rows', 'upsert-datastore-row', 'increment-datastore-rows', 'delete-datastore-rows', 'import-datastore-rows', 'get-datastore-import', 'upload-datastore-file', 'download-datastore-file', 'clear-datastore-file'],
		text: 'Another data table’s id answers `404`.'
	}
];

// The permit table holds one verdict per single scope. This operation needs
// two, so the table has it as refused by each alone; the pages say it here.
const needsTwoScopes = {
	'run-workflow-draft': ['workflow:run', 'workflow:write']
};

// The sentences under an operation an embed session may call, and nothing
// under one it may not: the permit table page lists those.
function embedVerdict(table, operationId) {
	const { entry, allowing } = embedVerdictOf(table, operationId);
	const both = needsTwoScopes[operationId];
	if (both) {
		if (allowing.length > 0) throw new Error(`api-reference: one scope opens ${operationId} now. Update needsTwoScopes in scripts/generate-api-reference.mjs.`);
		return `**Embed sessions** need both ${listed(both.map(code))}, and reach only their own workflow. ${checkedDocument}`;
	}
	const sentences = [];
	if (allowing.length > 0) {
		sentences.push(`**Embed sessions** need ${entry.requires ? code(entry.requires) : listed(allowing.map(code), 'or')}${entry.ownWorkflowOnly ? ', and reach only their own workflow' : ''}.`);
		const note = embedNotes.find((candidate) => candidate.operations.includes(operationId));
		if (note) sentences.push(note.text);
	}
	const workspace = workspaceAllowing(table, operationId);
	if (workspace.length > 0) {
		sentences.push(`A [workspace session](/guides/embed-sessions/#workspace-sessions) needs ${code(workspace.includes('workflow:read') ? 'workflow:read' : workspace[0])}. ${workspaceNotes[operationId]}`);
	}
	return sentences.join(' ');
}

const generatedBy = (source = 'the OpenAPI document of a real server') => `<!-- Generated from ${source} by scripts/generate-api-reference.mjs. Do not edit by hand. -->`;

function frontMatter(title, description, order) {
	return ['---', `title: ${title}`, `description: ${JSON.stringify(description)}`, 'sidebar:', `  order: ${order}`, '---', ''];
}

// The scope × operation grid, rendered from the same table. Operations no
// scope opens are listed beneath it with the server's own sentence.
function renderEmbedPermits(permits) {
	const scopes = permits.subjects.flatMap((subject) => subject.scopes);
	const link = (group, entry) => `[\`${entry.method} ${entry.path}\`](/reference/api/${group.slug}/)`;
	const mark = (verdict) => (verdict.allow ? 'yes' : 'no');
	const allowed = [];
	const denied = [];
	const workspace = [];
	const workspaceScopes = permits.workspaceScopes ?? [];
	for (const group of groups) {
		for (const id of group.operations) {
			const { entry, allowing } = embedVerdictOf(permits, id);
			if (allowing.length > 0) {
				allowed.push([link(group, entry), ...scopes.map((scope) => mark(entry.verdicts[scope]))]);
			} else if (!needsTwoScopes[id]) {
				const answers = [...new Set(scopes.map((scope) => `\`${entry.verdicts[scope].status}\` ${oneLine(entry.verdicts[scope].detail)}`))];
				denied.push([link(group, entry), answers.join(' ')]);
			}
			if (workspaceAllowing(permits, id).length > 0) {
				workspace.push([link(group, entry), ...workspaceScopes.map((scope) => mark(entry.workspace[scope])), workspaceNotes[id]]);
			}
		}
	}
	const twoScopes = Object.entries(needsTwoScopes).map(([id, both]) => `\`${permits.operations[id].method} ${permits.operations[id].path}\` needs both ${listed(both.map(code))}.`);
	return [
		...frontMatter('Embed permit table', 'Which operations an embed session may call, by scope.', 14),
		generatedBy('scripts/embed-permits/embed-permits.json'),
		'',
		'Each column is an [embed session](/guides/embed-sessions/) with that one scope, on its own workflow or data table. A session with several scopes may call what any of them allows.',
		'',
		'`workflow:write`, `workflow:run`, `workflow:publish` and `workflow:activate` include `workflow:read`, and `datastore:write` includes `datastore:read`. A session has scopes for a workflow or for a data table, never both.',
		'',
		'An allowed operation can still be refused. A run of another workflow and another data table answer `404`. A save, publish or run answers `403` when the workflow reaches outside the session’s [confinement](/guides/embed-sessions/#confinement).',
		'',
		'## Allowed operations',
		'',
		...table(['Operation', ...scopes.map(code)], allowed),
		...twoScopes,
		'',
		'## Refused operations',
		'',
		'No scope opens these.',
		'',
		...table(['Operation', 'Answer'], denied),
		'## Workspace sessions',
		'',
		'A [workspace session](/guides/embed-sessions/#workspace-sessions) is for a folder of workflows. It may call these operations and no others.',
		'',
		...table(['Operation', ...workspaceScopes.map(code), 'Inside the folder'], workspace)
	].join('\n');
}

// A long description opens with what the operation does, on its own.
function paragraphs(text) {
	const end = text.search(/[.?!] (?=[A-Z])/);
	return text.length < 280 || end < 0 ? [text] : [text.slice(0, end + 1), text.slice(end + 2)];
}

function renderAnswer(status, response, schemas, shown, heading) {
	const plain = ['OK', 'Created', 'Accepted', 'No Content'].includes(response.description);
	const note = plain ? '' : ` ${describe(oneLine(response.description))}`;
	const types = Object.keys(response.content ?? {});
	const label = `**Answers** \`${status}\``;
	if (types.length === 0) return [`${label}${plain ? ' with no body.' : `.${note}`}`, ''];
	const type = types[0];
	if (!type.endsWith('json')) return [`${label} with ${types.map(code).join(', ')}.${note}`, ''];
	const [resolved, name] = resolveRef(response.content[type].schema, schemas);
	const [item, itemName] = resolved?.items ? resolveRef(resolved.items, schemas) : [undefined, ''];
	const body = item ?? resolved;
	if (type === 'application/problem+json') {
		const added = Object.entries(body.properties).filter(([field]) => field !== '$schema' && !(field in schemas.ErrorModel.properties));
		const rows = fieldRows({ properties: Object.fromEntries(added) }, schemas).map((row) => [code(row.path), row.type, row.description]);
		return [`${label} with a [problem document](/reference/api/errors/).${note}`, '', ...(rows.length > 0 ? table(['Added field', 'Type', 'Description'], rows) : [])];
	}
	if (!body?.properties) return [`${label} with ${typeName(resolved, schemas) === 'object' ? 'a JSON object' : code(type)}.${note}`, ''];

	const key = item ? itemName : name;
	const seen = shown.get(key);
	if (seen) {
		const link = `[${seen.heading}](#${slug(seen.heading)})`;
		const what = seen.isList === Boolean(item) ? `the same body as ${link}` : item ? `a list of what ${link} answers` : `one object of the list that ${link} answers`;
		return [`${label} with ${what}.${note}`, ''];
	}
	shown.set(key, { heading, isList: Boolean(item) });
	const example = fullExample(body, schemas);
	const lines = [`${label}:${note}`, '', '```json', JSON.stringify(item ? [example] : example, null, 2), '```', ''];
	const optional = Object.keys(body.properties).filter((field) => field !== '$schema' && !(body.required ?? []).includes(field));
	if (optional.length > 0) lines.push(`Can be missing: ${optional.map(code).join(', ')}.`, '');
	const described = fieldRows(body, schemas).filter((row) => row.description);
	if (described.length > 0) lines.push(...table(['Field', 'Description'], described.map((row) => [code(row.path), row.description])));
	return lines;
}

function slug(heading) {
	return heading.toLowerCase().replace(/[^\w\- ]/g, '').replace(/ /g, '-');
}

function renderOperation({ path, method, operation }, schemas, permits, shown) {
	const heading = oneLine(operation.summary || operation.operationId);
	const lines = [`## ${heading}`, '', `\`${method} ${path}\` (\`${operation.operationId}\`)`, ''];
	for (const paragraph of paragraphs(oneLine(withoutRepeats(operation.description)))) {
		if (paragraph) lines.push(paragraph, '');
	}

	const bodyTypes = Object.keys(operation.requestBody?.content ?? {});
	const [bodySchema] = resolveRef(operation.requestBody?.content?.[bodyTypes[0]]?.schema, schemas);
	const isObject = Boolean(bodySchema?.properties);
	const curated = requestBodies[operation.operationId];
	const example = curated ? checkBody(operation.operationId, curated, bodySchema, schemas) : isObject ? minimalExample(bodySchema, schemas) : undefined;
	const sendsBody = bodyTypes.length > 0 && (operation.requestBody.required || Object.keys(example ?? {}).length > 0);
	const body = sendsBody ? { type: isObject ? bodyTypes[0] : bodyTypes.at(-1), example } : undefined;
	lines.push('```sh', curlExample(path, method, operation, body), '```', '');

	const parameters = operation.parameters ?? [];
	if (parameters.length > 0) {
		const where = { path: 'path', query: 'query', header: 'header', cookie: 'cookie' };
		lines.push(
			...table(
				['Parameter', 'In', 'Type', 'Description'],
				parameters.map((parameter) => [
					code(parameter.name),
					where[parameter.in],
					`${typeName(parameter.schema, schemas)}${parameter.required ? ', required' : ''}`,
					parameter.name === 'Idempotency-Key' ? 'Makes a retry safe. See [Idempotent requests](/guides/idempotency/).' : describe(oneLine(parameter.description), parameter.schema)
				])
			)
		);
	}
	if (bodyTypes.length > 0) {
		const optional = operation.requestBody.required ? '' : ', optional';
		if (isObject) {
			lines.push(
				...table(
					[`Body field${optional && ' (the body is optional)'}`, 'Type', 'Description'],
					fieldRows(bodySchema, schemas, { lists: true }).map((row) => [code(row.path), `${row.type}${row.required ? ', required' : ''}`, row.description])
				)
			);
		} else {
			lines.push(`**Body**${optional}: ${listed(bodyTypes.map(code), 'or')}.`, '');
		}
	}
	for (const [status, response] of Object.entries(operation.responses ?? {})) {
		// Every operation answers an error the same way: the Errors page.
		if (status === 'default') continue;
		lines.push(...renderAnswer(status, response, schemas, shown, heading));
	}
	const embed = embedVerdict(permits, operation.operationId);
	if (embed) lines.push(embed, '');
	return lines;
}

function renderGroupPage(group, operations, schemas, permits) {
	const lines = [...frontMatter(group.title, group.blurb, groups.indexOf(group) + 1), generatedBy(), ''];
	for (const paragraph of group.intro ?? []) lines.push(paragraph, '');
	const headings = new Set(operations.map(({ operation }) => slug(oneLine(operation.summary || operation.operationId))));
	if (headings.size !== operations.length) throw new Error(`api-reference: two operations of ${group.slug} have one summary`);
	const shown = new Map();
	for (const operation of operations) lines.push(...renderOperation(operation, schemas, permits, shown));
	return lines.join('\n');
}

// authSentences describe the document's own requirement. The document this
// page is generated from comes from a server that asks for a sign-in, as every
// new one does.
function authSentences(document) {
	if (!Array.isArray(document?.security) || document.security.length === 0) {
		throw new Error('the reference is generated from a server that asks for a sign-in, and this document requires none');
	}
	const open = Object.entries(document.paths ?? {}).flatMap(([path, item]) =>
		Object.entries(item)
			.filter(([, operation]) => Array.isArray(operation?.security) && operation.security.length === 0)
			.map(([method]) => `\`${method.toUpperCase()} ${path}\``)
	);
	return [
		'Send an API key as `Authorization: Bearer <key>`, or the session cookie of a signed-in user. You make a key in the app under **Settings**.',
		'',
		`These need neither: ${listed(open)}. No operation does on a server with \`auth.enabled\` set to \`false\`, or on one that had no sign-in before an upgrade, but there the [tenant operations](/reference/api/tenants/) answer \`403\`. See [Security](/operate/security/).`
	];
}

function renderOverview(version, total, document) {
	return [
		...frontMatter('HTTP API', 'Every operation of the KilasFlow API, by group.', 1),
		generatedBy(),
		'',
		`KilasFlow has ${total} operations, all under \`/api/v1\`. Paths, methods and operation ids [stay stable](/reference/api-contract/).`,
		'',
		...table(
			['Group', 'What you can do'],
			groups.map((group) => [`[${group.title}](/reference/api/${group.slug}/)`, group.blurb])
		),
		'## Sign in',
		'',
		...authSentences(document),
		'',
		'## Get the result of a run',
		'',
		'Running a workflow answers `202` before the run ends, without its result. Follow the run on `GET /api/v1/executions/{id}/events`, or read it with `GET /api/v1/executions/{id}`.',
		'',
		'## Rules for all operations',
		'',
		...table(
			['Page', 'What it has'],
			[
				['[Errors](/reference/api/errors/)', 'What an error answer looks like, and its codes'],
				['[Events](/reference/api/events/)', 'The events of a run, and how to go on after a lost connection'],
				['[Pagination](/reference/api/pagination/)', 'How to read a long list page by page'],
				['[Embed permit table](/reference/api/embed-permits/)', 'What an embed session may call, by scope'],
				['[Webhooks](/reference/api/webhooks/)', 'The addresses that start workflows, outside `/api/v1`']
			]
		),
		'## The OpenAPI document',
		'',
		`These pages come from [openapi.json](/openapi.json), the OpenAPI 3.1 document of KilasFlow ${version}. Use it to generate a client.`,
		'',
		'Your own server shows its reference at `/docs`, which works without internet. It serves its document at `/api/openapi.json`, and at `/api/openapi-3.0.json` for tools that cannot read 3.1. Both also exist as `.yaml`. `info.version` in the document is the version of your server. When your server and this site differ, go by your server.',
		''
	].join('\n');
}

function renderErrors(schemas) {
	const fields = (schema) =>
		table(
			['Field', 'Type', 'Description'],
			Object.entries(schema?.properties ?? {})
				.filter(([name]) => name !== '$schema')
				.map(([name, field]) => [code(name), typeName(field, schemas), describe(oneLine(field.description))])
		);
	return [
		...frontMatter('Errors', 'What an error answer looks like, and the codes your code can act on.', 10),
		generatedBy(),
		'',
		'Every error answers with a problem document (RFC 9457) of the type `application/problem+json`. Go by its status and by the codes below. The text in `detail` can change.',
		'',
		...fields(schemas.ErrorModel),
		'Each entry of `errors` has:',
		'',
		...fields(schemas.ErrorDetail),
		'A `503` of `GET /api/v1/ready` can have [one more field](/reference/api/system/).',
		'',
		'## Workflow validation issues',
		'',
		'A workflow that cannot run answers `422`. The `value` of each error then has `code`, `nodeId` and `connectionId`, so your app can point at the node. New codes can appear. Show one you do not know by its message, at `nodeId` when there is one.',
		'',
		'## Codes',
		'',
		'These errors have a code in `value.code`.',
		'',
		...table(
			['Code', 'Status', 'Meaning', 'What to do'],
			[
				['`idempotency_key_reused`', '`409`', 'The `Idempotency-Key` was used for a different request.', 'Send a new key.'],
				['`idempotency_key_in_flight`', '`409`', 'The first request with this key is still running.', 'Wait for `Retry-After`, and send the same key again.'],
				['`active_workflow_limit_reached`', '`409`', 'The tenant has `limits.maxActiveWorkflows` active workflows. `value.limit` and `value.active` have the numbers.', 'Deactivate a workflow, or ask the operator to raise the [limit](/operate/tenants/#tenant-settings).'],
				['`monthly_execution_limit_reached`', '`429`', 'The tenant has used the runs of `limits.maxExecutionsPerMonth`. `value.limit` and `value.used` have the numbers. A webhook, form, chat or endpoint has only `code` and `resetsAt`, beside `detail` and not in `value`.', 'Wait until `resetsAt`, or ask the operator to raise the [limit](/operate/tenants/#runs-per-month). There is no `Retry-After`.']
			]
		),
		'[Idempotent requests](/guides/idempotency/) explains the first two. Publishing a version of an active workflow is never refused for the third.',
		'',
		'`limits.maxConcurrentExecutions` refuses nothing. A run past it stays `queued` until another run of the tenant ends.',
		''
	].join('\n');
}

const eventMeanings = {
	'execution.started': 'The run started. With `data.recovered`, output you already have since the last wait comes again: a worker took the run over from one that stopped, or, with the status `queued`, the run waits in the queue until other large runs leave it memory.',
	'execution.completed': 'The run succeeded. The stream closes.',
	'execution.failed': 'The run failed. The stream closes.',
	'execution.cancelled': 'The run was cancelled. The stream closes.',
	'execution.waiting': 'The run waits, for a time, a call or a person.',
	'node.started': 'A node started.',
	'node.completed': 'A node succeeded.',
	'node.failed': 'A node failed.',
	'webhook.response': 'A Respond to Webhook node answered the caller.',
	'code.console': 'A Code node printed. `data.lines` has the `level` (`log`, `info`, `warn`, `error` or `debug`), `text` and `at` of each line. `data.truncated` is true when lines were dropped. The node run keeps the same lines as `console`.',
	'ai.model.started': 'An AI node called its model. `data` names the model and the iteration.',
	'ai.model.delta': 'The model wrote more text, in `data.delta`. It comes about four times a second.',
	'ai.model.completed': 'A model call ended. `data.usage` has the tokens, if the provider reports them.',
	'ai.model.failed': 'A model call failed, and the run goes on: a fallback model answers, or a summary is skipped. `data.error` says why.',
	'ai.tool.started': 'An agent called the tool in `data.tool`. `data.detail` has the arguments.',
	'ai.tool.completed': 'A tool answered, in `data.detail`.',
	'ai.tool.failed': 'A tool failed. `data.error` says why. The agent sees the error and may try again.',
	'ai.tool.waiting': 'A tool call waits for a person. `ai.tool.completed` or `ai.tool.failed` follows later.',
	'ai.tool.progress': 'An agent that runs as a tool started or ended a tool call of its own, in `nested`.',
	'ai.agent.completed': 'An agent gave its final answer.',
	'ai.agent.failed': 'An agent failed.',
	'execution.event': 'An event newer than this list. Its `type` has the real name.'
};

function renderEvents(schemas) {
	const missing = sseEvents.filter((event) => !(event.schema in schemas));
	if (missing.length > 0) {
		throw new Error(`api-reference: event schemas missing from the OpenAPI document: ${missing.map((event) => event.schema).join(', ')}`);
	}
	const sent = sseEvents.filter((event) => !event.unsent);
	for (const event of sent) {
		if (event.terminal !== Boolean(eventMeanings[event.name]?.endsWith('The stream closes.'))) throw new Error(`api-reference: eventMeanings must say whether ${event.name} closes the stream`);
	}
	const shape = schemas.ExecutionStartedEvent;
	return [
		...frontMatter('Events', 'The events of a run on its stream, and how to go on after a lost connection.', 11),
		generatedBy(),
		'',
		'`GET /api/v1/executions/{id}/events` sends what happens in a run as server-sent events. [Get the results](/guides/get-notified/#the-event-stream-of-a-run) has a client.',
		'',
		...table(['Event', 'Meaning'], sent.map((event) => [code(event.name), eventMeanings[event.name]])),
		'New names can come with any minor release. Ignore the ones you do not know.',
		'',
		'## Fields',
		'',
		'Every event has the same fields. Secrets are removed from `data` before it is sent.',
		'',
		...table(
			['Field', 'Type', 'Description'],
			Object.entries(shape.properties ?? {}).map(([name, field]) => [code(name), `${typeName(field, schemas)}${(shape.required ?? []).includes(name) ? '' : ', optional'}`, describe(oneLine(field.description))])
		),
		'## Reconnect',
		'',
		'Send the last `id` you got as the `Last-Event-ID` header, or as `?from=` where you cannot set a header. The stream goes on from there with the events the server still has. A comment every 20 seconds keeps an idle connection open.',
		'',
		'Stop reconnecting after an event that closes the stream. Events can be missed, and one with more than 1 KB of data can come without it, with `dataOmitted` set, so read the result from `GET /api/v1/executions/{id}`.',
		''
	].join('\n');
}

function collectOperations(document) {
	const byId = new Map();
	for (const [path, item] of Object.entries(document.paths ?? {})) {
		for (const [method, operation] of Object.entries(item ?? {})) {
			if (!operation || typeof operation !== 'object' || !operation.operationId) continue;
			if (byId.has(operation.operationId)) {
				throw new Error(`api-reference: duplicate operationId ${operation.operationId}`);
			}
			byId.set(operation.operationId, { path, method: method.toUpperCase(), operation });
		}
	}
	return byId;
}

async function main() {
	const check = process.argv.includes('--check');
	let serverDocument;
	try {
		serverDocument = await dumpOpenAPISpec(tmpSpecPath);
	} catch (error) {
		throw new Error(`api-reference: cannot produce the OpenAPI document from a real binary (docs contributors without Go see this when the drift check runs): ${error.message}`);
	}
	try {
		const version = serverDocument?.info?.version ?? 'unknown';
		const byId = collectOperations(serverDocument);
		const schemas = serverDocument.components?.schemas ?? {};
		const gone = Object.keys(requestBodies).filter((id) => !byId.has(id));
		if (gone.length > 0) throw new Error(`api-reference: requestBodies has bodies for unknown operations: ${gone.join(', ')}`);
		const known = new Set(groups.flatMap((group) => group.operations));
		const unmapped = [...byId.keys()].filter((id) => !known.has(id));
		if (unmapped.length > 0) {
			throw new Error(`api-reference: operations without a contract group: ${unmapped.sort().join(', ')}. Map them in scripts/generate-api-reference.mjs and update the contract page.`);
		}
		const permits = await loadPermitTable(byId);
		const outputs = new Map();
		for (const group of groups) {
			const operations = group.operations.map((id) => {
				const found = byId.get(id);
				if (!found) throw new Error(`api-reference: contract group ${group.slug} lists unknown operation ${id}`);
				return found;
			});
			outputs.set(join(generatedDir, `${group.slug}.md`), renderGroupPage(group, operations, schemas, permits));
		}
		assertRepeatsAreUsed();
		outputs.set(join(generatedDir, 'embed-permits.md'), renderEmbedPermits(permits));
		outputs.set(join(generatedDir, 'errors.md'), renderErrors(schemas));
		outputs.set(join(generatedDir, 'events.md'), renderEvents(schemas));
		outputs.set(join(docsDir, 'api.md'), renderOverview(version, byId.size, serverDocument));
		// The document the pages were rendered from, published beside them so a
		// reader without a running server has the same artifact to point a tool
		// at. Same bytes, same version, one run — the check compares it like
		// any other page.
		outputs.set(join(repoDir, 'docs', 'public', 'openapi.json'), `${JSON.stringify(serverDocument, null, 2)}\n`);
		const names = [...outputs.keys()].sort();
		if (!check) {
			await mkdir(generatedDir, { recursive: true });
			for (const name of names) {
				await writeFile(name, outputs.get(name));
			}
			console.log(`api-reference: wrote ${names.length} files (KilasFlow ${version}, ${byId.size} operations)`);
			return;
		}
		let failed = false;
		for (const name of names) {
			let got;
			try {
				got = await readFile(name, 'utf8');
			} catch {
				console.error(`api-reference: ${name} is missing. Run \`node scripts/generate-api-reference.mjs\` and commit the result.`);
				failed = true;
				continue;
			}
			if (got !== outputs.get(name)) {
				console.error(`api-reference: ${name} is stale. Run \`node scripts/generate-api-reference.mjs\` and commit the result.`);
				failed = true;
			}
		}
		if (failed) throw new Error('generated API reference is stale');
		console.log(`api-reference: ${names.length} files fresh (KilasFlow ${version}, ${byId.size} operations)`);
	} finally {
		await rm(tmpSpecPath, { force: true });
	}
}

try {
	await main();
} catch (error) {
	console.error(error.message);
	process.exit(1);
}
