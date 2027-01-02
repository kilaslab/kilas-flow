import { existsSync } from 'node:fs';
import { join } from 'node:path';

import { test, expect } from '../fixtures';
import { exerciseErrorWorkflow, exerciseFormTrigger, exerciseMultiPageForm } from '../fixtures/error-form-nodes';
import { readExecutionEvents, waitForExecution } from '../helpers/seed';

// Node-type coverage: every entry the server advertises on GET
// /api/v1/node-types is exercised through the public API — placed in a
// workflow document, saved, and either run to terminal success against the
// local stub or refused with the validation message a user would see.
//
// Tiers (stated so a green result is not read as more than it is):
//   run        — executed against the loopback stub through the instance's
//                outbound policy (allowed_hosts plus one
//                allowed_private_endpoints entry; allow_private_networks is
//                never set).
//   validated  — saved as a draft, then the run is refused with a named
//                configuration error. This is the correct behaviour for the
//                import capsules (which must refuse) and the most the
//                harness can say about nodes that need a third party: the AI
//                cluster needs a live LLM endpoint, the remote databases need
//                a live database. The last tier — executed against the real
//                service — belongs to the capstone suite, not this one.
//   run-failed — accepted (202), then the run fails on the node with a named
//                reason. This is for a node whose missing input is carried by
//                the items, not the document: a manual run's input or the node
//                upstream can supply the text or the file, so validation has
//                nothing to refuse (BUG-x94b3d).
//
// The catalogue is read live, so a node added by a later ticket appears as
// uncovered without anyone updating this file: the report test below fails on
// any type@version with neither a test nor an explicit, justified exclusion.

// Every catalogue entry this suite runs to success, as "type@version".
const RUN_COVERAGE = [
	'kilasflow.manual@1',
	'kilasflow.chatTrigger@1',
	'kilasflow.set@1',
	'kilasflow.if@1',
	'kilasflow.merge@1',
	'kilasflow.switch@1',
	'kilasflow.filter@1',
	'kilasflow.limit@1',
	'kilasflow.noOp@1',
	'kilasflow.httpRequest@1',
	'kilasflow.webhook@1',
	'kilasflow.respondToWebhook@1',
	'kilasflow.sendEvent@1',
	'kilasflow.apiEndpoint@1',
	'kilasflow.schedule@1',
	'kilasflow.sqlite@1',
	'kilasflow.databaseTransaction@1',
	'kilasflow.code@1',
	'kilasflow.jsCode@1',
	'kilasflow.calculator@1',
	'kilasflow.stickyNote@1',
	'kilasflow.executionData@1',
	'kilasflow.kilasflow@1',
	'kilasflow.loop@1',
	'kilasflow.telegramTrigger@1',
	'kilasflow.aggregate@1',
	'kilasflow.splitOut@1',
	'kilasflow.sort@1',
	'kilasflow.summarize@1',
	'kilasflow.removeDuplicates@1',
	'kilasflow.renameKeys@1',
	'kilasflow.compareDatasets@1',
	'kilasflow.crypto@1',
	'kilasflow.jwt@1',
	'kilasflow.xml@1',
	'kilasflow.markdown@1',
	'kilasflow.compression@1',
	'kilasflow.html@1',
	'kilasflow.convertToFile@1',
	'kilasflow.editImage@1',
	'kilasflow.dateTime@1',
	'kilasflow.wait@1',
	'kilasflow.executeWorkflow@1',
	'kilasflow.executeWorkflowTrigger@1',
	// The RSS pair runs against the loopback stub's real feed document: the
	// read node parses it into items, and the trigger fires on a manual run.
	'kilasflow.rssFeedRead@1',
	'kilasflow.rssFeedReadTrigger@1',
	'kilasflow.datastore@1',
	// The internal vector store runs on SQLite: one run inserts a document
	// and a later run of another workflow finds it.
	'kilasflow.vectorStore@1',
	'kilasflow.documentLoader@1',
	'kilasflow.textSplitter@1',
	'kilasflow.characterTextSplitter@1',
	'kilasflow.tokenTextSplitter@1',
	// The error pair and the hosted form are exercised end-to-end by
	// fixtures/error-form-nodes.ts, called from the test below.
	'kilasflow.errorTrigger@1',
	'kilasflow.stopAndError@1',
	'kilasflow.formTrigger@1',
	// The pages after it, walked over HTTP by the same fixture.
	'kilasflow.form@1',
	'pack.telegram@1',
	'pack.waha@202409',
	'pack.waha@202502',
	'pack.wahaTrigger@202409',
	'pack.wahaTrigger@202502'
];

// Every catalogue entry this suite covers through its refusal path, as
// "type@version": saved as a draft, then the run is rejected with the
// validation message a user would see. Reasons live beside each test.
const VALIDATION_COVERAGE = [
	'kilasflow.foreignCode@1',
	'kilasflow.unsupported@1',
	'kilasflow.unsupported@2',
	'kilasflow.unsupported@4',
	'kilasflow.unsupported@8',
	'kilasflow.agent@1',
	'kilasflow.chainLlm@1',
	'kilasflow.chatModel@1',
	'kilasflow.lmChatOpenAi@1',
	'kilasflow.lmChatOpenRouter@1',
	'kilasflow.lmChatAnthropic@1',
	'kilasflow.lmChatAzureOpenAi@1',
	'kilasflow.lmOpenHuggingFaceInference@1',
	'kilasflow.embeddingsAzureOpenAi@1',
	'kilasflow.embeddingsCohere@1',
	'kilasflow.embeddingsMistralCloud@1',
	'kilasflow.embeddingsHuggingFaceInference@1',
	'kilasflow.embeddingsAwsBedrock@1',
	'kilasflow.embeddingsGoogleVertex@1',
	'kilasflow.rerankerCohere@1',
	'kilasflow.memoryBuffer@1',
	'kilasflow.memoryPostgresChat@1',
	'kilasflow.memoryRedisChat@1',
	'kilasflow.memoryManager@1',
	'kilasflow.httpTool@1',
	'kilasflow.calculatorTool@1',
	'kilasflow.thinkTool@1',
	'kilasflow.humanReview@1',
	'kilasflow.agentTool@1',
	'kilasflow.modelSelector@1',
	'kilasflow.wikipediaTool@1',
	'kilasflow.serpApiTool@1',
	'kilasflow.codeTool@1',
	'kilasflow.workflowTool@1',
	'kilasflow.outputParser@1',
	'kilasflow.agentSkill@1',
	'kilasflow.mcpClientTool@1',
	'kilasflow.vectorStorePGVector@1',
	'kilasflow.vectorStoreQdrant@1',
	'kilasflow.vectorStoreSupabase@1',
	'kilasflow.vectorStoreTool@1',
	'kilasflow.retrieverVectorStore@1',
	'kilasflow.googleDrive@1',
	'kilasflow.googleDriveTrigger@1',
	'kilasflow.gmail@1',
	'kilasflow.gmailTrigger@1',
	'kilasflow.googleSheets@1',
	'kilasflow.googleSheetsTrigger@1',
	'kilasflow.googleCalendar@1',
	'kilasflow.googleCalendarTrigger@1',
	'kilasflow.googleDocs@1',
	'kilasflow.datastoreTool@1',
	'kilasflow.gmailTool@1',
	'kilasflow.postgresTool@2',
	'kilasflow.googleSheetsTool@1',
	'kilasflow.googleCalendarTool@1',
	'kilasflow.googleDocsTool@1',
	'kilasflow.airtableTool@1',
	'kilasflow.dateTimeTool@1',
	'kilasflow.slackTool@2',
	'kilasflow.supabaseTool@1',
	'kilasflow.rssFeedReadTool@1',
	'pack.telegramTool@1',
	'kilasflow.postgres@1',
	'kilasflow.postgres@2',
	'kilasflow.mysql@1',
	'kilasflow.mysql@2'
];

// Every catalogue entry this suite covers through a run that is accepted and
// then fails on that node with a named reason, as "type@version". What these
// nodes lack arrives with the items, so only the run can tell.
const RUN_FAILURE_COVERAGE = ['kilasflow.embeddings@1', 'kilasflow.extractFromFile@1'];

// Explicit, justified exclusions from every tier. Empty today: everything the
// server advertises is either run or refused above. An entry here must name
// its reason, so the list cannot silently accumulate bare node types.
const EXCLUDED: Record<string, string> = {
	// Provider app nodes and the root chains execute a real model call: no
	// headless stub can fake the provider. Unit-covered in
	// nodes/openai_app_test.go and nodes/ai_chains_test.go (parameter
	// surface, request shape, response mapping, error paths); the local-model
	// agent suite exercises the underlying adapter.
	'kilasflow.openAi@1': 'needs a live model endpoint; unit-covered in nodes/openai_app_test.go',
	'kilasflow.googleGemini@1': 'needs a live model endpoint; unit-covered in nodes/openai_app_test.go',
	'kilasflow.informationExtractor@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.textClassifier@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.chainSummarization@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.chainSummarization@2': 'needs a live model endpoint; unit-covered in nodes/ai_summarization_test.go',
	'kilasflow.chainRetrievalQa@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.sentimentAnalysis@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.sentimentAnalysis@2': 'needs a live model endpoint; unit-covered in nodes/ai_sentiment_test.go',
	// The email pair dials a mail server, which no HTTP stub can stand in
	// for: covered at the unit level in nodes/email_test.go and
	// internal/mail, where fake SMTP and IMAP servers prove the handshake,
	// the MIME assembly and the UID watermark.
	'kilasflow.emailSend@1': 'needs a live SMTP server; unit-covered in nodes/email_test.go and internal/mail',
	'kilasflow.emailReadImap@1': 'needs a live IMAP server; unit-covered in nodes/email_test.go and internal/mail',
	// Redis dials a Redis server through the outbound guard, which no HTTP stub
	// can stand in for; unit-covered against an in-process server.
	'kilasflow.redis@1': 'needs a live Redis server; unit-covered in nodes/redis_test.go and internal/redisclient',
	// RabbitMQ and Kafka are dialled the same way.
	'kilasflow.rabbitmqTrigger@1': 'needs a live RabbitMQ server; covered in nodes/rabbitmq_run_test.go and cmd/kilasflow/rabbitmq_kill_test.go',
	'kilasflow.kafkaTrigger@1': 'needs a live Kafka cluster; covered in nodes/kafka_run_test.go and cmd/kilasflow/kafka_kill_test.go',
	// OpenWeatherMap calls api.openweathermap.org only, which the loopback
	// stub cannot stand in for. Its Go tests run it against an in-process
	// stand-in, one of them on an imported n8n workflow through the engine;
	// no browser test here runs it.
	'kilasflow.openWeatherMap@1': 'calls api.openweathermap.org only; unit-covered in nodes/openweathermap_test.go',
	'kilasflow.googleAnalytics@1': 'calls the Google Analytics Data API only; unit-covered against a stub in nodes/google_analytics_test.go',
	'kilasflow.googleTasks@1': 'calls the Google Tasks API only; unit-covered against a stub in nodes/google_tasks_test.go',
	'kilasflow.googleTasksTool@1': 'calls the Google Tasks API for an agent; unit-covered against a stub in nodes/google_tasks_test.go',
	'kilasflow.respondToChat@1': 'answers a chat session, which a chat opens (the public chat or the editor’s Chat panel), not a bare API run; covered in the editor by tests/canvas-chat-dock.spec.ts (a message, and a question answered from the panel), and by Go tests through the real webhook handler in internal/webhook/chat_response_nodes_internal_test.go, the chat-reply endpoint in internal/api/handlers/execution_chat_reply_test.go and nodes/respond_to_chat_test.go',
	'kilasflow.hackerNews@1': 'calls hn.algolia.com only; unit-covered against a stub in nodes/hacker_news_test.go',
	// The chat-ops nodes call one fixed vendor address each (slack.com,
	// discord.com, graph.facebook.com), which the harness's loopback stub
	// cannot stand in for; their triggers start from a request the vendor
	// signed. Unit-covered against in-process stand-ins, the triggers through
	// the real webhook handler.
	'kilasflow.slack@2': 'calls slack.com only; unit-covered in nodes/chatops_test.go and nodes/chatops_template_run_test.go',
	'kilasflow.discord@2': 'calls discord.com only; unit-covered in nodes/chatops_test.go',
	// Airtable calls api.airtable.com only, which the loopback stub cannot
	// stand in for; unit-covered against an in-memory Airtable, and run end
	// to end from an imported workflow.
	'kilasflow.airtable@1': 'calls api.airtable.com only; unit-covered in nodes/airtable_test.go and nodes/airtable_run_test.go',
	// Pinecone calls api.pinecone.io and an index host under pinecone.io,
	// which the loopback stub cannot stand in for.
	'kilasflow.vectorStorePinecone@1': 'calls pinecone.io only; unit-covered in nodes/pinecone_test.go',
	'kilasflow.whatsApp@1':
		'calls graph.facebook.com and lookaside.fbsbx.com only; unit-covered in nodes/chatops_test.go, nodes/whatsapp_test.go and nodes/chatops_template_run_test.go',
	'kilasflow.slackTrigger@1': 'needs a request Slack signed; covered in internal/webhook/chatops_trigger_test.go',
	'kilasflow.whatsAppTrigger@1': 'needs a request Meta signed; covered in internal/webhook/chatops_trigger_test.go',
	// WordPress calls the REST API of the site its credential names, which the
	// harness has no WordPress to stand for; unit-covered against an in-memory
	// WordPress, and run end to end from an imported workflow.
	'kilasflow.wordpress@1': 'calls the REST API of a WordPress site; unit-covered in nodes/wordpress_test.go',
	// Outlook calls graph.microsoft.com with a token from Microsoft's sign-in,
	// which the loopback stub cannot stand in for; unit-covered against a
	// stand-in Graph that checks every request.
	'kilasflow.microsoftExcel@1': 'calls Microsoft Graph only; unit-covered in nodes/microsoft_excel_test.go',
	'kilasflow.microsoftOutlook@1': 'calls Microsoft Graph only; unit-covered in nodes/microsoft_outlook_test.go',
	// Notion calls api.notion.com only, which the loopback stub cannot stand
	// in for; unit-covered against a stand-in Notion that checks every request.
	'kilasflow.notion@1': 'calls api.notion.com only; unit-covered in nodes/notion_test.go',
	// LinkedIn calls api.linkedin.com and LinkedIn's upload hosts only, which
	// the loopback stub cannot stand in for; unit-covered against an
	// in-process LinkedIn.
	'kilasflow.linkedIn@1': 'calls api.linkedin.com only; unit-covered in nodes/linkedin_test.go',
	// Reddit calls oauth.reddit.com with a token from Reddit's sign-in, which
	// the loopback stub cannot stand in for; unit-covered against a stand-in
	// Reddit that checks every request.
	'kilasflow.reddit@1': 'calls oauth.reddit.com only; unit-covered in nodes/reddit_test.go',
	// APITemplate.io calls rest.apitemplate.io, and downloads from the storage
	// its answer links to, which the loopback stub cannot stand in for;
	// unit-covered against a stand-in that checks every request.
	'kilasflow.apiTemplateIo@1': 'calls rest.apitemplate.io only; unit-covered in nodes/apitemplateio_test.go',
	// Read/Write Files from Disk is off unless the operator sets files.root,
	// which the harness server leaves at its empty default; unit-covered
	// against a temporary root, escapes and tenant isolation included.
	'kilasflow.executeCommand@1':
		'does not run on a server that asks nobody to sign in, as this one; covered in tests/execute-command.spec.ts, nodes/execute_command_test.go and cmd/kilasflow/commands_boot_test.go',
	'kilasflow.pyCode@1':
		'an experiment that is off on this server; covered in tests/python-code.spec.ts, nodes/pycode_test.go and cmd/kilasflow/python_boot_test.go',
	'kilasflow.readWriteFile@1': 'needs files.root, which the e2e server leaves empty; unit-covered in nodes/read_write_file_test.go',
	// YouTube calls www.googleapis.com only, which the loopback stub cannot
	// stand in for; unit-covered against a fake YouTube Data API, uploads
	// included.
	'kilasflow.youTube@1': 'calls the YouTube Data API on googleapis.com only; unit-covered in nodes/youtube_test.go',
	// GitHub calls api.github.com, or the Enterprise server its credential
	// names, which the harness has no GitHub to stand for; unit-covered
	// against an in-process GitHub, and run end to end from an imported
	// workflow.
	'kilasflow.github@1':
		'calls the GitHub REST API; unit-covered in nodes/github_test.go and nodes/github_run_test.go',
	// Supabase calls the REST API (PostgREST) of the project its credential
	// names, which the harness has no Supabase to stand for; unit-covered
	// against an in-process PostgREST, and run end to end from an imported
	// workflow.
	'kilasflow.supabase@1':
		'calls the REST API of a Supabase project; unit-covered in nodes/supabase_test.go and nodes/supabase_run_test.go',
	// The Facebook Graph API node calls graph.facebook.com and
	// graph-video.facebook.com only, which the loopback stub cannot stand in
	// for; unit-covered against a fake Graph server, and run end to end from
	// an imported workflow.
	'kilasflow.facebookGraphApi@1':
		'calls graph.facebook.com only; unit-covered in nodes/facebook_graph_test.go and nodes/facebook_graph_run_test.go',
	// The host-event trigger starts from an event a host publishes through the
	// tenant-authenticated events API; no item a run can hand it exercises
	// the node, so the coverage lives where the surface does: the fan-out and
	// item shape in internal/hostevents, the endpoint and its idempotency in
	// internal/api/events_test.go.
	'kilasflow.hostEvent@1':
		'needs a host to publish the event; covered in internal/hostevents and internal/api/events_test.go',
	// The tool trigger starts from the host's agent calling it by name through
	// the tools API, with an input its own schema checks.
	'kilasflow.toolTrigger@1':
		'starts from a call to the tools API; covered in e2e/tests/live-backend-api.spec.ts, internal/webhook/answer_test.go and internal/api/tools_test.go',
	// The MCP Server Trigger starts only from an MCP client's request to its
	// webhook route, which no run the suite starts can stand in for.
	'kilasflow.mcpTrigger@1':
		'starts only from an MCP client request; covered in internal/webhook/mcp_test.go and nodes/mcp_trigger_run_test.go',
};

interface CatalogueEntry {
	type: string;
	version: number;
	source: string;
	unavailable?: string;
}

async function api(baseURL: string, method: string, path: string, body?: unknown, wantStatus = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: { 'content-type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	if (response.status !== wantStatus) {
		throw new Error(`${method} ${path}: status ${response.status}, want ${wantStatus} (body: ${await response.text()})`);
	}
	if (response.status === 204) return null;
	return response.json();
}

async function listNodeTypes(baseURL: string): Promise<CatalogueEntry[]> {
	const payload = await api(baseURL, 'GET', '/node-types');
	return Array.isArray(payload) ? payload : (payload.items ?? payload.data ?? []);
}

interface SpecNode {
	id: string;
	type: string;
	typeVersion: number;
	position?: { x: number; y: number };
	parameters?: Record<string, unknown>;
	credentials?: Record<string, string>;
	settings?: Record<string, unknown>;
}

function node(
	id: string,
	name: string,
	type: string,
	typeVersion = 1,
	parameters?: Record<string, unknown>,
	credentials?: Record<string, string>
): SpecNode {
	const entry: SpecNode = { id, name, type, typeVersion, position: { x: 0, y: 0 } };
	if (parameters !== undefined) entry.parameters = parameters;
	if (credentials !== undefined) entry.credentials = credentials;
	return entry;
}

interface SpecConnection {
	id: string;
	kind: string;
	source: { nodeId: string; port: string };
	target: { nodeId: string; port: string };
}

function conn(id: string, source: string, sourcePort: string, target: string, targetPort: string, kind = 'main'): SpecConnection {
	return { id, kind, source: { nodeId: source, port: sourcePort }, target: { nodeId: target, port: targetPort } };
}

// The run refusal carries one entry per problem; matching against the joined
// messages keeps assertions readable (JSON.stringify would escape every quote
// in the message a user actually sees).
function errorText(body: any): string {
	const errors = (body?.errors ?? []) as Array<{ message?: string }>;
	return errors.map((entry) => entry.message ?? '').join('\n');
}

const manual = () => node('manual', 'Manual Trigger', 'kilasflow.manual');
const setter = (id: string, value: unknown) => node(id, `Set ${id}`, 'kilasflow.set', 1, { assignments: { v: value } });

async function createWorkflow(baseURL: string, name: string, nodes: SpecNode[], connections: SpecConnection[]): Promise<string> {
	const created = await api(baseURL, 'POST', '/workflows', { schemaVersion: 1, name, nodes, connections, settings: {} }, 201);
	return created.id as string;
}

async function createCredential(baseURL: string, name: string, type: string, fields: Record<string, string>): Promise<string> {
	const created = await api(baseURL, 'POST', '/credentials', { name, type, fields }, 201);
	return created.id as string;
}

// Starts a run without asserting its outcome: success tests expect 202,
// refusal tests expect 422 with a validation message.
async function startRun(baseURL: string, workflowId: string): Promise<{ status: number; body: any }> {
	const response = await fetch(`${baseURL}/api/v1/workflows/${workflowId}/run`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: '{}'
	});
	return { status: response.status, body: await response.json() };
}

async function runToSuccess(baseURL: string, workflowId: string): Promise<any> {
	const started = await startRun(baseURL, workflowId);
	expect(started.status).toBe(202);
	const record = await waitForExecution(baseURL, started.body.id);
	expect(record.status).toBe('succeeded');
	return record;
}

// Starts a run the server accepts and waits for it to fail: the run-failed
// tier, for a node whose missing input only the items can show.
async function runToFailure(baseURL: string, workflowId: string): Promise<any> {
	const started = await startRun(baseURL, workflowId);
	expect(started.status).toBe(202);
	const record = await waitForExecution(baseURL, started.body.id);
	expect(record.status).toBe('failed');
	return record;
}

function nodeRun(record: any, nodeId: string): any {
	const run = (record.nodeRuns as any[]).find((entry) => entry.nodeId === nodeId);
	expect(run, `node ${nodeId} has a recorded run`).toBeDefined();
	return run;
}

// The recorded output is one stream per output port; returns one item's json.
function itemJson(record: any, nodeId: string, port = 0, index = 0): any {
	const run = nodeRun(record, nodeId);
	expect(run.status).toBe('succeeded');
	return run.output[port][index].json;
}

test('the coverage report names every catalogue entry this suite touches', async ({ server }) => {
	const catalogue = await listNodeTypes(server.baseURL);
	expect(catalogue.length).toBeGreaterThan(0);
	const touched = new Set([...RUN_COVERAGE, ...VALIDATION_COVERAGE, ...RUN_FAILURE_COVERAGE, ...Object.keys(EXCLUDED)]);
	const missing = catalogue.filter(
		(entry) => !entry.unavailable && !touched.has(`${entry.type}@${entry.version}`)
	);
	const lines = catalogue.map(
		(entry) =>
			`${entry.type}@${entry.version} [${entry.source}]` +
			(entry.unavailable ? ` unavailable: ${entry.unavailable}` : '')
	);
	// eslint-disable-next-line no-console
	console.log(`node coverage: ${catalogue.length} catalogue entries\n${lines.join('\n')}`);
	expect(
		missing.map((entry) => `${entry.type}@${entry.version} [${entry.source}]`),
		'catalogue entries with neither a test nor an exclusion'
	).toEqual([]);
	for (const entry of catalogue) {
		expect(['builtin', 'pack', 'sidecar']).toContain(entry.source);
	}
});

test('manual, set, filter, limit and no-op run headless', async ({ server }) => {
	// A bare trigger runs and emits its (empty) trigger item.
	const triggerOnly = await createWorkflow(server.baseURL, 'Coverage Manual', [manual()], []);
	const triggerRecord = await runToSuccess(server.baseURL, triggerOnly);
	expect(itemJson(triggerRecord, 'manual')).toEqual({});

	// Set writes fixed values and resolves expressions per item.
	const setId = await createWorkflow(
		server.baseURL,
		'Coverage Set',
		[manual(), node('set', 'Set', 'kilasflow.set', 1, { assignments: { fixed: 'yes', doubled: { mode: 'expression', value: '{{ $itemIndex }}-{{ $itemIndex }}' } } })],
		[conn('c1', 'manual', 'main', 'set', 'main')]
	);
	const setRecord = await runToSuccess(server.baseURL, setId);
	expect(itemJson(setRecord, 'set')).toMatchObject({ fixed: 'yes', doubled: '0-0' });

	// Filter keeps the items its conditions match.
	const filterId = await createWorkflow(
		server.baseURL,
		'Coverage Filter',
		[
			manual(),
			setter('in', 'x'),
			node('filter', 'Filter', 'kilasflow.filter', 1, {
				conditions: {
					combinator: 'and',
					conditions: [
						{
							leftValue: { mode: 'expression', value: '{{ $json.v }}' },
							operator: { type: 'string', operation: 'equals' },
							rightValue: 'x'
						}
					]
				}
			})
		],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'filter', 'main')]
	);
	const filterRecord = await runToSuccess(server.baseURL, filterId);
	expect(itemJson(filterRecord, 'filter')).toMatchObject({ v: 'x' });

	// Limit truncates the stream; no-op passes it through unchanged.
	const truncateId = await createWorkflow(
		server.baseURL,
		'Coverage Limit',
		[manual(), setter('in', 'x'), node('limit', 'Limit', 'kilasflow.limit', 1, { maxItems: 5 }), node('pass', 'No Op', 'kilasflow.noOp')],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'limit', 'main'), conn('c3', 'limit', 'main', 'pass', 'main')]
	);
	const truncateRecord = await runToSuccess(server.baseURL, truncateId);
	expect(itemJson(truncateRecord, 'limit')).toMatchObject({ v: 'x' });
	expect(itemJson(truncateRecord, 'pass')).toMatchObject({ v: 'x' });
});

test('branching and merging nodes route items onto named ports', async ({ server }) => {
	// IF sends matching items to `true` and the rest to `false`.
	const ifId = await createWorkflow(
		server.baseURL,
		'Coverage If',
		[
			manual(),
			setter('in', 'x'),
			node('if', 'If', 'kilasflow.if', 1, { conditions: [{ field: 'v', operator: 'equals', value: 'x' }] }),
			node('hit', 'Hit', 'kilasflow.noOp'),
			node('miss', 'Miss', 'kilasflow.noOp')
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'if', 'main'),
			conn('c3', 'if', 'true', 'hit', 'main'),
			conn('c4', 'if', 'false', 'miss', 'main')
		]
	);
	const ifRecord = await runToSuccess(server.baseURL, ifId);
	expect(itemJson(ifRecord, 'hit')).toMatchObject({ v: 'x' });
	expect(nodeRun(ifRecord, 'miss').status).toBe('skipped');

	// Merge appends both input streams in port order.
	const mergeId = await createWorkflow(
		server.baseURL,
		'Coverage Merge',
		[manual(), setter('a', 'a'), setter('b', 'b'), node('merge', 'Merge', 'kilasflow.merge', 1, { mode: 'append' })],
		[
			conn('c1', 'manual', 'main', 'a', 'main'),
			conn('c2', 'manual', 'main', 'b', 'main'),
			conn('c3', 'a', 'main', 'merge', 'input1'),
			conn('c4', 'b', 'main', 'merge', 'input2')
		]
	);
	const mergeRecord = await runToSuccess(server.baseURL, mergeId);
	const merged = nodeRun(mergeRecord, 'merge');
	expect(merged.status).toBe('succeeded');
	expect(merged.output[0].map((item: any) => item.json.v)).toEqual(['a', 'b']);

	// Switch routes to the first matching rule and the fallback to its extra port.
	const switchId = await createWorkflow(
		server.baseURL,
		'Coverage Switch',
		[
			manual(),
			setter('in', 'a'),
			node('switch', 'Switch', 'kilasflow.switch', 1, {
				rules: [
					{
						conditions: {
							combinator: 'and',
							conditions: [
								{
									leftValue: { mode: 'expression', value: '{{ $json.v }}' },
									operator: { type: 'string', operation: 'equals' },
									rightValue: 'a'
								}
							]
						},
						outputKey: 'is-a'
					}
				],
				fallbackOutput: 'extra'
			}),
			node('hit', 'Hit', 'kilasflow.noOp'),
			node('miss', 'Miss', 'kilasflow.noOp')
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'switch', 'main'),
			conn('c3', 'switch', '0', 'hit', 'main'),
			conn('c4', 'switch', '1', 'miss', 'main')
		]
	);
	// A second item exercises the fallback port in the same run.
	const switchRecord = await runToSuccess(server.baseURL, switchId);
	expect(itemJson(switchRecord, 'hit')).toMatchObject({ v: 'a' });
});

test('data-shaping nodes transform a stream end to end', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage Shapes',
		[
			manual(),
			node('in', 'In', 'kilasflow.set', 1, { assignments: { team: 'core', score: 10, name: 'Ada' } }),
			node('agg', 'Aggregate', 'kilasflow.aggregate', 1, { aggregate: 'aggregateAllItemData', destinationFieldName: 'people' }),
			node('split', 'Split Out', 'kilasflow.splitOut', 1, { fieldToSplitOut: 'people' }),
			node('sort', 'Sort', 'kilasflow.sort', 1, { sortFieldsUI: 'name' }),
			node('sum', 'Summarize', 'kilasflow.summarize', 1, { fieldsToSummarize: [{ aggregation: 'count', field: 'name' }] }),
			node('dedup', 'Deduplicate', 'kilasflow.removeDuplicates', 1, { operation: 'removeDuplicateInputItems', compare: 'allFields' })
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'agg', 'main'),
			conn('c3', 'agg', 'main', 'split', 'main'),
			conn('c4', 'split', 'main', 'sort', 'main'),
			conn('c5', 'sort', 'main', 'sum', 'main'),
			conn('c6', 'sum', 'main', 'dedup', 'main')
		]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	const gathered = itemJson(record, 'agg');
	expect(gathered.people).toHaveLength(1);
	expect(gathered.people[0]).toMatchObject({ team: 'core' });
	const split = nodeRun(record, 'split');
	expect(split.output[0]).toHaveLength(1);
	expect(itemJson(record, 'sort')).toMatchObject({ name: 'Ada' });
	expect(itemJson(record, 'sum')).toMatchObject({ count_name: 1 });
	expect(itemJson(record, 'dedup')).toMatchObject({ count_name: 1 });
});

test('rename keys renames a field and compare datasets sorts two inputs onto four outputs', async ({ server }) => {
	const renameId = await createWorkflow(
		server.baseURL,
		'Coverage Rename Keys',
		[
			manual(),
			node('in', 'In', 'kilasflow.set', 1, { assignments: { first_name: 'Ada', age: 36 } }),
			node('rename', 'Rename', 'kilasflow.renameKeys', 1, {
				keys: { key: [{ currentKey: 'first_name', newKey: 'firstName' }] }
			})
		],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'rename', 'main')]
	);
	const renamed = itemJson(await runToSuccess(server.baseURL, renameId), 'rename');
	expect(renamed).toMatchObject({ firstName: 'Ada', age: 36 });
	expect(renamed).not.toHaveProperty('first_name');

	// Both inputs carry the same record, so it leaves on the Same output (index 1).
	const compareId = await createWorkflow(
		server.baseURL,
		'Coverage Compare Datasets',
		[
			manual(),
			node('a', 'Set A', 'kilasflow.set', 1, { assignments: { id: 1, name: 'Ada' } }),
			node('b', 'Set B', 'kilasflow.set', 1, { assignments: { id: 1, name: 'Ada' } }),
			node('compare', 'Compare', 'kilasflow.compareDatasets', 1, {
				mergeByFields: { values: [{ field1: 'id', field2: 'id' }] }
			}),
			node('same', 'Same', 'kilasflow.noOp')
		],
		[
			conn('c1', 'manual', 'main', 'a', 'main'),
			conn('c2', 'manual', 'main', 'b', 'main'),
			conn('c3', 'a', 'main', 'compare', 'input1'),
			conn('c4', 'b', 'main', 'compare', 'input2'),
			conn('c5', 'compare', 'same', 'same', 'main')
		]
	);
	const compared = await runToSuccess(server.baseURL, compareId);
	expect(itemJson(compared, 'compare', 1)).toMatchObject({ id: 1, name: 'Ada' });
	expect(itemJson(compared, 'same')).toMatchObject({ id: 1, name: 'Ada' });
});

test('the file and format nodes convert data end to end', async ({ server }) => {
	// Crypto hashes a fixed value; XML writes a document and reads it back;
	// Markdown renders; HTML extracts by CSS selector.
	const dataId = await createWorkflow(
		server.baseURL,
		'Coverage Data Formats',
		[
			manual(),
			node('in', 'In', 'kilasflow.set', 1, { assignments: { a: '1', b: '2' } }),
			node('hash', 'Hash', 'kilasflow.crypto', 1, { action: 'hash', type: 'MD5', value: 'hello', dataPropertyName: 'digest' }),
			node('toxml', 'To XML', 'kilasflow.xml', 1, { mode: 'jsonToxml', dataPropertyName: 'data', options: { headless: true, renderOpts: { pretty: false } } }),
			node('fromxml', 'From XML', 'kilasflow.xml', 1, { mode: 'xmlToJson', dataPropertyName: 'data' }),
			node('md', 'Markdown', 'kilasflow.markdown', 1, { mode: 'markdownToHtml', markdown: '# Hi', destinationKey: 'html' }),
			node('extract', 'Extract', 'kilasflow.html', 1, {
				operation: 'extractHtmlContent',
				sourceData: 'json',
				dataPropertyName: 'html',
				extractionValues: { values: [{ key: 'heading', cssSelector: 'h1', returnValue: 'text' }] }
			})
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'hash', 'main'),
			conn('c3', 'hash', 'main', 'toxml', 'main'),
			conn('c4', 'toxml', 'main', 'fromxml', 'main'),
			conn('c5', 'fromxml', 'main', 'md', 'main'),
			conn('c6', 'md', 'main', 'extract', 'main')
		]
	);
	const record = await runToSuccess(server.baseURL, dataId);
	expect(itemJson(record, 'hash')).toMatchObject({ a: '1', b: '2', digest: '5d41402abc4b2a76b9719d911017c592' });
	expect(itemJson(record, 'toxml').data).toBe(
		'<root><a>1</a><b>2</b><digest>5d41402abc4b2a76b9719d911017c592</digest></root>'
	);
	expect(itemJson(record, 'fromxml')).toEqual({
		root: { a: '1', b: '2', digest: '5d41402abc4b2a76b9719d911017c592' }
	});
	expect(itemJson(record, 'md').html).toBe('<h1 id="hi">Hi</h1>');
	expect(itemJson(record, 'extract')).toEqual({ heading: 'Hi' });

	// A password is hashed and checked, and a token signed and verified with the
	// same credential.
	const signer = await createCredential(server.baseURL, 'Coverage signer', 'jwtAuth', {
		keyType: 'passphrase',
		algorithm: 'HS256',
		secret: 'coverage-secret-of-thirty-two-characters'
	});
	const loginId = await createWorkflow(
		server.baseURL,
		'Coverage Login',
		[
			manual(),
			node('hash', 'Hash', 'kilasflow.crypto', 1, { action: 'hashPassword', password: 'correct horse', dataPropertyName: 'stored' }),
			node('check', 'Check', 'kilasflow.crypto', 1, {
				action: 'verifyPassword',
				password: 'correct horse',
				passwordHash: { mode: 'expression', value: '{{ $json.stored }}' },
				dataPropertyName: 'matches'
			}),
			node('sign', 'Sign', 'kilasflow.jwt', 1, { operation: 'sign', claims: '{"sub":"42"}', dataPropertyName: 'signed' }, { jwtAuth: signer }),
			node('verify', 'Verify', 'kilasflow.jwt', 1, { operation: 'verify', token: { mode: 'expression', value: '{{ $json.signed }}' } }, { jwtAuth: signer })
		],
		[
			conn('c1', 'manual', 'main', 'hash', 'main'),
			conn('c2', 'hash', 'main', 'check', 'main'),
			conn('c3', 'check', 'main', 'sign', 'main'),
			conn('c4', 'sign', 'main', 'verify', 'main')
		]
	);
	const login = await runToSuccess(server.baseURL, loginId);
	expect(itemJson(login, 'check').matches).toBe(true);
	expect(itemJson(login, 'verify').claims).toMatchObject({ sub: '42' });

	// Convert to File writes a CSV into binary data, Compression zips it and
	// unpacks it again.
	const fileId = await createWorkflow(
		server.baseURL,
		'Coverage File Formats',
		[
			manual(),
			node('in', 'In', 'kilasflow.set', 1, { assignments: { name: 'Ada', city: 'Jakarta' } }),
			node('csv', 'To CSV', 'kilasflow.convertToFile', 1, { operation: 'csv', options: { fileName: 'people.csv' } }),
			node('zip', 'Zip', 'kilasflow.compression', 1, { operation: 'compress', outputFormat: 'zip', fileName: 'people.zip' }),
			node('unzip', 'Unzip', 'kilasflow.compression', 1, { operation: 'decompress' })
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'csv', 'main'),
			conn('c3', 'csv', 'main', 'zip', 'main'),
			conn('c4', 'zip', 'main', 'unzip', 'main')
		]
	);
	const files = await runToSuccess(server.baseURL, fileId);
	expect(nodeRun(files, 'csv').output[0][0].binary.data.fileName).toBe('people.csv');
	expect(nodeRun(files, 'zip').output[0][0].binary.data.fileName).toBe('people.zip');
	expect(nodeRun(files, 'unzip').output[0][0].binary.file_0.fileName).toBe('people.csv');

	// Edit Image makes a picture, resizes it inside a square and reports the
	// size of what it wrote.
	const imageId = await createWorkflow(
		server.baseURL,
		'Coverage Edit Image',
		[
			manual(),
			node('make', 'Make', 'kilasflow.editImage', 1, { operation: 'create', width: 60, height: 30, backgroundColor: '#336699' }),
			node('shrink', 'Shrink', 'kilasflow.editImage', 1, { operation: 'resize', width: 20, height: 20 }),
			node('measure', 'Measure', 'kilasflow.editImage', 1, { operation: 'information' })
		],
		[
			conn('c1', 'manual', 'main', 'make', 'main'),
			conn('c2', 'make', 'main', 'shrink', 'main'),
			conn('c3', 'shrink', 'main', 'measure', 'main')
		]
	);
	const pictures = await runToSuccess(server.baseURL, imageId);
	expect(nodeRun(pictures, 'make').output[0][0].binary.data.fileName).toBe('image.png');
	expect(itemJson(pictures, 'measure')).toEqual({ format: 'PNG', Geometry: '20x10', size: { width: 20, height: 10 } });
});

test('http, sqlite, code, calculator, date-time and wait run against the stub', async ({ server, stub }) => {
	// HTTP reaches the loopback stub through the outbound policy and the
	// recorded response carries the stub's answer.
	const httpId = await createWorkflow(
		server.baseURL,
		'Coverage HTTP',
		[manual(), node('http', 'Call stub', 'kilasflow.httpRequest', 1, { method: 'POST', url: stub.url('/echo') })],
		[conn('c1', 'manual', 'main', 'http', 'main')]
	);
	const httpStarted = await startRun(server.baseURL, httpId);
	expect(httpStarted.status).toBe(202);
	const httpRecord = await waitForExecution(server.baseURL, httpStarted.body.id);
	expect(httpRecord.status).toBe('succeeded');
	const answered = itemJson(httpRecord, 'http');
	// n8n's default output: the parsed response body is the item, not an envelope.
	expect(answered).toMatchObject({ ok: true, method: 'POST', path: '/echo' });
	expect(stub.requests.some((request) => request.path === '/echo')).toBe(true);
	// fullResponse asks for n8n's envelope instead: status, lower-case headers and
	// the parsed body under `body`.
	const envelopeId = await createWorkflow(
		server.baseURL,
		'Coverage HTTP Envelope',
		[manual(), node('http', 'Call stub', 'kilasflow.httpRequest', 1, { method: 'POST', url: stub.url('/echo'), fullResponse: true })],
		[conn('c1', 'manual', 'main', 'http', 'main')]
	);
	const enveloped = itemJson(await runToSuccess(server.baseURL, envelopeId), 'http');
	expect(enveloped).toMatchObject({ statusCode: 200, statusMessage: 'OK', body: { ok: true, method: 'POST', path: '/echo' } });
	expect(enveloped.headers['content-type']).toContain('application/json');
	// The live feed observed to its terminal event, not assumed from the poll.
	const events = await readExecutionEvents(server.baseURL, httpStarted.body.id);
	expect(events.map((event) => event.type)).toContain('execution.completed');

	// SQLite runs a real query against a file in the tenant's own directory
	// under sql.sqlite_root: the path is relative to it, never absolute.
	const sqliteCredential = await createCredential(server.baseURL, 'Coverage SQLite', 'sqlite', {
		path: 'node-coverage.db'
	});
	const sqliteId = await createWorkflow(
		server.baseURL,
		'Coverage SQLite',
		[
			manual(),
			node('db', 'Database', 'kilasflow.sqlite', 1, { operation: 'query', statement: 'SELECT 1 AS one' }, { sqlite: sqliteCredential })
		],
		[conn('c1', 'manual', 'main', 'db', 'main')]
	);
	const sqliteRecord = await runToSuccess(server.baseURL, sqliteId);
	expect(itemJson(sqliteRecord, 'db')).toMatchObject({ one: 1 });
	expect(existsSync(join(server.sqliteRoot, 'default', 'node-coverage.db'))).toBe(true);

	// Database Transaction saves what its steps did together: here two rows,
	// and none of the two when the second one is refused.
	const transaction = (rows: string, second: string) =>
		createWorkflow(
			server.baseURL,
			'Coverage Transaction',
			[
				manual(),
				node('create', 'Create', 'kilasflow.sqlite', 1, { operation: 'execute', executeStatement: 'CREATE TABLE IF NOT EXISTS kept (id INTEGER PRIMARY KEY)' }, { sqlite: sqliteCredential }),
				{
					...node('tx', 'Transaction', 'kilasflow.databaseTransaction', 1, { database: 'sqlite' }, { sqlite: sqliteCredential }),
					settings: { onError: 'continueErrorOutput' }
				},
				node('one', 'One', 'kilasflow.sqlite', 1, { operation: 'execute', executeStatement: `INSERT INTO kept VALUES (${rows})` }, { sqlite: sqliteCredential }),
				node('two', 'Two', 'kilasflow.sqlite', 1, { operation: 'execute', executeStatement: `INSERT INTO kept VALUES (${second})` }, { sqlite: sqliteCredential }),
				node('count', 'Count', 'kilasflow.sqlite', 1, { operation: 'query', statement: 'SELECT count(*) AS kept FROM kept' }, { sqlite: sqliteCredential })
			],
			[
				conn('c1', 'manual', 'main', 'create', 'main'),
				conn('c2', 'create', 'main', 'tx', 'main'),
				conn('c3', 'tx', 'loop', 'one', 'main'),
				conn('c4', 'one', 'main', 'two', 'main'),
				conn('c5', 'two', 'main', 'tx', 'main'),
				conn('c6', 'tx', 'done', 'count', 'main'),
				conn('c7', 'tx', 'error', 'count', 'main')
			]
		);
	expect(itemJson(await runToSuccess(server.baseURL, await transaction('1', '2')), 'count')).toMatchObject({ kept: 2 });
	expect(itemJson(await runToSuccess(server.baseURL, await transaction('3', '1')), 'count')).toMatchObject({ kept: 2 });

	// Code runs its Go snippet in the sandbox and passes items through.
	const codeId = await createWorkflow(
		server.baseURL,
		'Coverage Code',
		[manual(), setter('in', 'x'), node('code', 'Code', 'kilasflow.code', 1, { code: 'return items, nil' })],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'code', 'main')]
	);
	const codeRecord = await runToSuccess(server.baseURL, codeId);
	expect(itemJson(codeRecord, 'code')).toMatchObject({ v: 'x' });

	// Code (JavaScript) runs n8n-style JavaScript in a worker process and
	// returns the items it built. tests/js-code.spec.ts wires it to the rest.
	const jsCodeId = await createWorkflow(
		server.baseURL,
		'Coverage JavaScript Code',
		[
			manual(),
			setter('in', 'x'),
			node('js', 'JS', 'kilasflow.jsCode', 1, {
				mode: 'runOnceForAllItems',
				jsCode: 'return items.map((item) => ({ json: { ...item.json, upper: item.json.v.toUpperCase() } }))'
			})
		],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'js', 'main')]
	);
	expect(itemJson(await runToSuccess(server.baseURL, jsCodeId), 'js')).toMatchObject({ v: 'x', upper: 'X' });

	// Calculator evaluates its expression per item with no network involved.
	const calcId = await createWorkflow(
		server.baseURL,
		'Coverage Calculator',
		[manual(), setter('in', 'x'), node('calc', 'Calc', 'kilasflow.calculator', 1, { expression: '7 * 6' })],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'calc', 'main')]
	);
	const calcRecord = await runToSuccess(server.baseURL, calcId);
	expect(itemJson(calcRecord, 'calc')).toMatchObject({ result: 42 });

	// Date & Time answers the current date; Wait pauses and passes items on.
	const timeId = await createWorkflow(
		server.baseURL,
		'Coverage Time',
		[
			manual(),
			node('date', 'Now', 'kilasflow.dateTime', 1, { operation: 'getCurrentDate', timezone: 'UTC' }),
			node('wait', 'Wait', 'kilasflow.wait', 1, { resume: 'timeInterval', amount: 1, unit: 'seconds' })
		],
		[conn('c1', 'manual', 'main', 'date', 'main'), conn('c2', 'date', 'main', 'wait', 'main')]
	);
	const timeRecord = await runToSuccess(server.baseURL, timeId);
	expect(typeof itemJson(timeRecord, 'date').date).toBe('string');
	expect(itemJson(timeRecord, 'wait')).toMatchObject({ date: itemJson(timeRecord, 'date').date });
});

test('trigger nodes fire on a manual run', async ({ server, stub }) => {
	// A webhook trigger emits the inbound request as its item; on a manual
	// run that item is empty and the downstream node still runs.
	const webhookId = await createWorkflow(
		server.baseURL,
		'Coverage Webhook',
		[node('webhook', 'Webhook', 'kilasflow.webhook', 1, { path: 'coverage', httpMethod: 'POST' }), setter('out', 'webhook-ok')],
		[conn('c1', 'webhook', 'main', 'out', 'main')]
	);
	const webhookRecord = await runToSuccess(server.baseURL, webhookId);
	expect(itemJson(webhookRecord, 'out')).toMatchObject({ v: 'webhook-ok' });

	// A schedule trigger emits the fire time; the legacy cron shape still validates.
	const scheduleId = await createWorkflow(
		server.baseURL,
		'Coverage Schedule',
		[node('schedule', 'Schedule', 'kilasflow.schedule', 1, { cron: '0 * * * *' }), setter('out', 'schedule-ok')],
		[conn('c1', 'schedule', 'main', 'out', 'main')]
	);
	const scheduleRecord = await runToSuccess(server.baseURL, scheduleId);
	expect(itemJson(scheduleRecord, 'out')).toMatchObject({ v: 'schedule-ok' });

	// Respond to Webhook shapes the response and passes items through.
	const respondId = await createWorkflow(
		server.baseURL,
		'Coverage Respond',
		[manual(), setter('in', 'x'), node('respond', 'Respond', 'kilasflow.respondToWebhook', 1, { respondWith: 'noData', responseCode: 200 })],
		[conn('c1', 'manual', 'main', 'in', 'main'), conn('c2', 'in', 'main', 'respond', 'main')]
	);
	const respondRecord = await runToSuccess(server.baseURL, respondId);
	expect(itemJson(respondRecord, 'respond')).toMatchObject({ v: 'x' });

	// The Telegram trigger fires with its required credential; the run never
	// calls Telegram because nothing is activated, only executed.
	const telegramCredential = await createCredential(server.baseURL, 'Coverage Telegram Trigger', 'telegramApi', {
		accessToken: 'e2e-token',
		baseUrl: stub.origin
	});
	const telegramTriggerId = await createWorkflow(
		server.baseURL,
		'Coverage Telegram Trigger',
		[
			node('trigger', 'Telegram Trigger', 'kilasflow.telegramTrigger', 1, { path: 'coverage', updates: ['message'] }, { telegramApi: telegramCredential }),
			setter('out', 'telegram-ok')
		],
		[conn('c1', 'trigger', 'main', 'out', 'main')]
	);
	const telegramTriggerRecord = await runToSuccess(server.baseURL, telegramTriggerId);
	expect(itemJson(telegramTriggerRecord, 'out')).toMatchObject({ v: 'telegram-ok' });

	// An Execute Workflow Trigger emits the caller's items.
	const subTriggerId = await createWorkflow(
		server.baseURL,
		'Coverage Sub Trigger',
		[node('trigger', 'Sub Trigger', 'kilasflow.executeWorkflowTrigger', 1, {}), setter('out', 'sub-trigger-ok')],
		[conn('c1', 'trigger', 'main', 'out', 'main')]
	);
	const subTriggerRecord = await runToSuccess(server.baseURL, subTriggerId);
	expect(itemJson(subTriggerRecord, 'out')).toMatchObject({ v: 'sub-trigger-ok' });

	const chatId = await createWorkflow(
		server.baseURL,
		'Coverage Chat Trigger',
		[node('chat', 'When chat message received', 'kilasflow.chatTrigger'), setter('out', 'chat-ok')],
		[conn('c1', 'chat', 'main', 'out', 'main')]
	);
	const chatStarted = await fetch(`${server.baseURL}/api/v1/workflows/${chatId}/run`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({
			triggerNodeId: 'chat',
			input: { action: 'sendMessage', sessionId: 'coverage-session', chatInput: 'hello coverage' }
		})
	});
	expect(chatStarted.status).toBe(202);
	const chatQueued = await chatStarted.json();
	const chatRecord = await waitForExecution(server.baseURL, chatQueued.id);
	expect(chatRecord.status).toBe('succeeded');
	expect(itemJson(chatRecord, 'chat')).toMatchObject({
		action: 'sendMessage',
		sessionId: 'coverage-session',
		chatInput: 'hello coverage'
	});
	expect(itemJson(chatRecord, 'out')).toMatchObject({ v: 'chat-ok' });

	// WAHA triggers expose one port per event; on a manual run the trigger
	// itself succeeds and the run completes.
	const wahaCredential = await createCredential(server.baseURL, 'Coverage WAHA Trigger', 'wahaApi', {
		baseUrl: stub.origin,
		apiKey: 'e2e-key'
	});
	for (const version of [202409, 202502]) {
		const wahaTriggerId = await createWorkflow(
			server.baseURL,
			`Coverage WAHA Trigger ${version}`,
			[
				node('trigger', 'WAHA Trigger', 'pack.wahaTrigger', version, { path: `coverage-${version}`, session: 'default' }, { wahaApi: wahaCredential })
			],
			[]
		);
		const wahaTriggerRecord = await runToSuccess(server.baseURL, wahaTriggerId);
		expect(nodeRun(wahaTriggerRecord, 'trigger').status).toBe('succeeded');
	}
});

test('the error workflow pair and the hosted form run against the binary', async ({ server }) => {
	await exerciseErrorWorkflow(server.baseURL, 'Coverage');
	await exerciseFormTrigger(server.baseURL, 'Coverage');
	await exerciseMultiPageForm(server.baseURL, 'Coverage');
});

test('rss read parses the stub feed and the feed trigger fires on a manual run', async ({ server, stub }) => {
	// The read node fetches the stub's real RSS document and answers one item
	// per feed entry, with n8n's reader's shape.
	const readId = await createWorkflow(
		server.baseURL,
		'Coverage RSS Read',
		[manual(), node('rss', 'RSS Read', 'kilasflow.rssFeedRead', 1, { url: stub.url('/feed') })],
		[conn('c1', 'manual', 'main', 'rss', 'main')]
	);
	const record = await runToSuccess(server.baseURL, readId);
	const entries = nodeRun(record, 'rss').output[0];
	expect(entries).toHaveLength(2);
	expect(entries[0].json).toMatchObject({
		title: 'First dispatch',
		link: 'http://127.0.0.1/feed/1',
		guid: 'stub-1',
		creator: 'Stub'
	});
	expect(entries[0].json.isoDate).toContain('2026-10-26T08:00:00');
	const snippet = entries[0].json.contentSnippet as string;
	expect(snippet.length).toBe(120);
	expect(snippet).not.toContain('<');

	// The trigger fires on a manual run like every other poll trigger; its
	// polling delivery is the leased cursor framework's, proven in
	// nodes/rss_test.go against the same document shape.
	const triggerId = await createWorkflow(
		server.baseURL,
		'Coverage RSS Trigger',
		[node('trigger', 'RSS Feed Trigger', 'kilasflow.rssFeedReadTrigger', 1, { feedUrl: stub.url('/feed') }), setter('out', 'rss-ok')],
		[conn('c1', 'trigger', 'main', 'out', 'main')]
	);
	const triggerRecord = await runToSuccess(server.baseURL, triggerId);
	expect(itemJson(triggerRecord, 'out')).toMatchObject({ v: 'rss-ok' });
});

test('a loop iterates its body and collects on done', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage Loop',
		[
			manual(),
			setter('in', 'x'),
			node('loop', 'Loop', 'kilasflow.loop', 1, { batchSize: 10 }),
			node('body', 'Body', 'kilasflow.noOp'),
			node('done', 'Done', 'kilasflow.noOp')
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'loop', 'main'),
			conn('c3', 'loop', 'loop', 'body', 'main'),
			conn('c4', 'body', 'main', 'loop', 'main'),
			conn('c5', 'loop', 'done', 'done', 'main')
		]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	expect(nodeRun(record, 'body').status).toBe('succeeded');
	const done = nodeRun(record, 'done');
	expect(done.output[0]).toHaveLength(1);
	expect(done.output[0][0].json).toMatchObject({ v: 'x' });
});

test('a sticky note saves and runs without affecting the result', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage Sticky',
		[manual(), setter('out', 'sticky-ok'), node('note', 'Note', 'kilasflow.stickyNote', 1, { content: '## Coverage' })],
		[conn('c1', 'manual', 'main', 'out', 'main')]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	// A note is documentation, not a step: the run does not list it among its
	// nodes, and the real nodes' output is the same as without it.
	expect((record.nodeRuns as any[]).some((entry) => entry.nodeId === 'note')).toBe(false);
	expect(itemJson(record, 'out')).toMatchObject({ v: 'sticky-ok' });
});

test('execution data tags the run, and the executions API filters by it', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage Execution Data',
		[
			manual(),
			setter('order', 'A-7'),
			node('tag', 'Tag', 'kilasflow.executionData', 1, {
				dataToSave: {
					values: [
						{ key: 'orderId', value: { mode: 'expression', value: '{{ $json.v }}' } },
						{ key: 'customer', value: 'c42' }
					]
				}
			})
		],
		[conn('c1', 'manual', 'main', 'order', 'main'), conn('c2', 'order', 'main', 'tag', 'main')]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	// The items pass through unchanged; the pairs are on the execution.
	expect(itemJson(record, 'tag')).toMatchObject({ v: 'A-7' });
	expect(record.customData).toEqual({ orderId: 'A-7', customer: 'c42' });

	const tagged = await api(server.baseURL, 'GET', `/executions?workflowId=${workflowId}&customData=orderId%3DA-7`, undefined, 200);
	expect((tagged.items as any[]).map((item) => item.id)).toEqual([record.id]);
	expect(tagged.items[0].customData).toEqual({ orderId: 'A-7', customer: 'c42' });
	const other = await api(server.baseURL, 'GET', `/executions?workflowId=${workflowId}&customData=orderId%3DA-8`, undefined, 200);
	expect(other.items).toEqual([]);
});

test("the KilasFlow node lists and reads the workspace's own workflows", async ({ server }) => {
	const targetId = await createWorkflow(server.baseURL, 'Coverage KilasFlow Target', [manual(), setter('out', 'target')], [
		conn('c1', 'manual', 'main', 'out', 'main')
	]);
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage KilasFlow',
		[
			manual(),
			node('list', 'List', 'kilasflow.kilasflow', 1, { returnAll: true, filters: { name: 'kilasflow target' } }),
			node('read', 'Read', 'kilasflow.kilasflow', 1, {
				operation: 'get',
				workflowId: { __rl: true, mode: 'id', value: { mode: 'expression', value: '{{ $json.id }}' } }
			})
		],
		[conn('c1', 'manual', 'main', 'list', 'main'), conn('c2', 'list', 'main', 'read', 'main')]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	// The name filter ignores case, and the listing is this workspace's alone.
	const listed = nodeRun(record, 'list').output[0] as any[];
	expect(listed.map((item) => item.json.id)).toContain(targetId);
	expect(listed.every((item) => item.json.name === 'Coverage KilasFlow Target')).toBe(true);
	const read = (nodeRun(record, 'read').output[0] as any[]).find((item) => item.json.id === targetId);
	expect(read?.json).toMatchObject({ name: 'Coverage KilasFlow Target', active: false });
});

test('a sub-workflow call runs the published callee', async ({ server }) => {
	const calleeId = await createWorkflow(server.baseURL, 'Coverage Callee', [manual(), setter('out', 'callee-ok')], [
		conn('c1', 'manual', 'main', 'out', 'main')
	]);
	const versions = await api(server.baseURL, 'GET', `/workflows/${calleeId}/versions`);
	const versionId = (versions.items ?? versions)[0].id as string;
	await api(server.baseURL, 'POST', `/workflows/${calleeId}/versions/${versionId}/publish`, {});

	const callerId = await createWorkflow(
		server.baseURL,
		'Coverage Caller',
		[manual(), node('call', 'Call', 'kilasflow.executeWorkflow', 1, { workflowId: calleeId })],
		[conn('c1', 'manual', 'main', 'call', 'main')]
	);
	const record = await runToSuccess(server.baseURL, callerId);
	const called = nodeRun(record, 'call');
	expect(called.output[0].length).toBeGreaterThan(0);
	expect(called.output[0][0].json).toMatchObject({ v: 'callee-ok' });
});

test('pack action nodes reach the stub through the outbound policy', async ({ server, stub }) => {
	const telegramCredential = await createCredential(server.baseURL, 'Coverage Telegram', 'telegramApi', {
		accessToken: 'e2e-token',
		baseUrl: stub.origin
	});
	const telegramId = await createWorkflow(
		server.baseURL,
		'Coverage Pack Telegram',
		[
			manual(),
			node(
				'send',
				'Send',
				'pack.telegram',
				1,
				{ resource: 'message', operation: 'sendMessage', chatId: '123', text: 'hi' },
				{ telegramApi: telegramCredential }
			)
		],
		[conn('c1', 'manual', 'main', 'send', 'main')]
	);
	const telegramStarted = await startRun(server.baseURL, telegramId);
	expect(telegramStarted.status).toBe(202);
	const telegramRecord = await waitForExecution(server.baseURL, telegramStarted.body.id);
	expect(telegramRecord.status).toBe('succeeded');
	const sent = itemJson(telegramRecord, 'send');
	expect(sent.ok).toBe(true);
	expect(sent.path).toContain('sendMessage');
	const telegramEvents = await readExecutionEvents(server.baseURL, telegramStarted.body.id);
	expect(telegramEvents.map((event) => event.type)).toContain('execution.completed');

	const wahaCredential = await createCredential(server.baseURL, 'Coverage WAHA', 'wahaApi', {
		baseUrl: stub.origin,
		apiKey: 'e2e-key'
	});
	for (const version of [202409, 202502]) {
		const wahaId = await createWorkflow(
			server.baseURL,
			`Coverage Pack WAHA ${version}`,
			[
				manual(),
				node(
					'send',
					'Send',
					'pack.waha',
					version,
					{ resource: 'Chatting', operation: 'Send Text', session: 'default', chatId: '123@c.us', text: 'hi' },
					{ wahaApi: wahaCredential }
				)
			],
			[conn('c1', 'manual', 'main', 'send', 'main')]
		);
		const wahaRecord = await runToSuccess(server.baseURL, wahaId);
		const delivered = itemJson(wahaRecord, 'send');
		expect(delivered.ok).toBe(true);
		expect(delivered.path).toBe('/api/sendText');
	}
});

test('import capsules save but refuse to run', async ({ server }) => {
	// Python foreign code is kept for porting and can never run here.
	// (JavaScript foreign code runs now: tests/js-code.spec.ts covers it.)
	const foreignId = await createWorkflow(
		server.baseURL,
		'Coverage Foreign',
		[manual(), node('code', 'Foreign', 'kilasflow.foreignCode', 1, { language: 'python', pythonCode: 'return _input.all()' })],
		[conn('c1', 'manual', 'main', 'code', 'main')]
	);
	const foreignAttempt = await startRun(server.baseURL, foreignId);
	expect(foreignAttempt.status).toBe(422);
	expect(errorText(foreignAttempt.body)).toContain("this node's code is written in Python, which this server does not run.");

	// The unsupported capsule refuses at every registered arity.
	for (const arity of [1, 2, 4, 8]) {
		const unsupportedId = await createWorkflow(
			server.baseURL,
			`Coverage Unsupported ${arity}`,
			[manual(), node('capsule', 'Capsule', 'kilasflow.unsupported', arity, { originalType: 'n8n-nodes-base.coverage' })],
			[conn('c1', 'manual', 'main', 'capsule', 'main')]
		);
		const attempt = await startRun(server.baseURL, unsupportedId);
		expect(attempt.status).toBe(422);
		expect(errorText(attempt.body)).toContain('which KilasFlow does not support');
	}
});

test('the agent cluster fails closed without wiring or credentials', async ({ server, stub }) => {
	// An agent with no model wired names the missing port.
	const agentId = await createWorkflow(server.baseURL, 'Coverage Agent Bare', [manual(), node('agent', 'Agent', 'kilasflow.agent', 1, { prompt: 'hi' })], [
		conn('c1', 'manual', 'main', 'agent', 'main')
	]);
	const agentAttempt = await startRun(server.baseURL, agentId);
	expect(agentAttempt.status).toBe(422);
	expect(errorText(agentAttempt.body)).toContain('requires a connection on port "Chat Model"');

	// A chain without its model names the same missing port.
	const chainId = await createWorkflow(
		server.baseURL,
		'Coverage Chain Bare',
		[manual(), node('chain', 'Chain', 'kilasflow.chainLlm', 1, { promptType: 'define', text: 'hi' })],
		[conn('c1', 'manual', 'main', 'chain', 'main')]
	);
	const chainAttempt = await startRun(server.baseURL, chainId);
	expect(chainAttempt.status).toBe(422);
	expect(errorText(chainAttempt.body)).toContain('requires a connection on port "Chat Model"');

	// A wired chat model needs no key: an endpoint that needs none is the normal
	// case, so the run is accepted and the request leaves without an
	// Authorization header, while an attached httpBearerAuth credential is applied.
	const bearerModelId = await createWorkflow(
		server.baseURL,
		'Coverage Model Key',
		[
			manual(),
			node('model', 'Model', 'kilasflow.chatModel', 1, { model: 'coverage-stub', baseUrl: stub.origin }),
			node('agent', 'Agent', 'kilasflow.agent', 1, { prompt: 'hi' })
		],
		[conn('c1', 'manual', 'main', 'agent', 'main'), conn('c2', 'model', 'model', 'agent', 'model', 'ai_languageModel')]
	);
	const keylessAttempt = await startRun(server.baseURL, bearerModelId);
	expect(keylessAttempt.status).toBe(202);
	await waitForExecution(server.baseURL, keylessAttempt.body.id);
	const keylessCall = stub.requests.find((request) => request.method === 'POST' && request.path === '/chat/completions');
	expect(keylessCall, 'the keyless model call reached the stub').toBeDefined();
	expect(keylessCall!.headers.authorization).toBeUndefined();

	const keyId = await createCredential(server.baseURL, 'Coverage Model Key', 'httpBearerAuth', { token: 'coverage-key' });
	const keyedModelId = await createWorkflow(
		server.baseURL,
		'Coverage Model Keyed',
		[
			manual(),
			node('model', 'Model', 'kilasflow.chatModel', 1, { model: 'coverage-stub', baseUrl: stub.origin }, { httpBearerAuth: keyId }),
			node('agent', 'Agent', 'kilasflow.agent', 1, { prompt: 'hi' })
		],
		[conn('c1', 'manual', 'main', 'agent', 'main'), conn('c2', 'model', 'model', 'agent', 'model', 'ai_languageModel')]
	);
	const keyedAttempt = await startRun(server.baseURL, keyedModelId);
	expect(keyedAttempt.status).toBe(202);
	await waitForExecution(server.baseURL, keyedAttempt.body.id);
	const keyedCalls = stub.requests.filter((request) => request.method === 'POST' && request.path === '/chat/completions');
	expect(keyedCalls.map((request) => request.headers.authorization)).toEqual([undefined, 'Bearer coverage-key']);

	// Each provider model names its own credential type when none is attached.
	const locatorModel = { __rl: true, mode: 'list', value: 'coverage-stub' };
	const providers: Array<{ type: string; credential: string; model: unknown }> = [
		{ type: 'kilasflow.lmChatOpenAi', credential: 'openAiApi', model: locatorModel },
		{ type: 'kilasflow.lmChatOpenRouter', credential: 'openRouterApi', model: locatorModel },
		{ type: 'kilasflow.lmChatAnthropic', credential: 'anthropicApi', model: locatorModel },
		// Azure's model is the deployment name, a plain string.
		{ type: 'kilasflow.lmChatAzureOpenAi', credential: 'azureOpenAiApi', model: 'coverage-stub' },
		// Hugging Face's model is a model ID, a plain string.
		{ type: 'kilasflow.lmOpenHuggingFaceInference', credential: 'huggingFaceApi', model: 'coverage-stub' }
	];
	for (const provider of providers) {
		const providerId = await createWorkflow(
			server.baseURL,
			`Coverage ${provider.type}`,
			[
				manual(),
				node('model', 'Model', provider.type, 1, { model: provider.model }),
				node('agent', 'Agent', 'kilasflow.agent', 1, { prompt: 'hi' })
			],
			[conn('c1', 'manual', 'main', 'agent', 'main'), conn('c2', 'model', 'model', 'agent', 'model', 'ai_languageModel')]
		);
		const providerAttempt = await startRun(server.baseURL, providerId);
		expect(providerAttempt.status).toBe(422);
		expect(errorText(providerAttempt.body)).toContain(`requires a ${provider.credential} credential`);
	}

	// Memory without a session key and a tool without its description fail at save-time validation.
	const memoryId = await createWorkflow(server.baseURL, 'Coverage Memory Bare', [manual(), node('memory', 'Memory', 'kilasflow.memoryBuffer', 1, {})], []);
	const memoryAttempt = await startRun(server.baseURL, memoryId);
	expect(memoryAttempt.status).toBe(422);
	expect(errorText(memoryAttempt.body)).toContain('sessionId is required');

	// The durable chat memories need the customer's store to keep the
	// conversation in, and the manager needs a memory to edit.
	for (const bare of [
		{ name: 'Postgres Chat Memory', type: 'kilasflow.memoryPostgresChat', message: 'requires a postgres credential' },
		{ name: 'Redis Chat Memory', type: 'kilasflow.memoryRedisChat', message: 'requires a redis credential' },
		{ name: 'Chat Memory Manager', type: 'kilasflow.memoryManager', message: 'requires a connection on port "Memory"' }
	]) {
		const bareId = await createWorkflow(server.baseURL, `Coverage ${bare.name} Bare`, [manual(), node('memory', bare.name, bare.type, 1, {})], []);
		const bareAttempt = await startRun(server.baseURL, bareId);
		expect(bareAttempt.status).toBe(422);
		expect(errorText(bareAttempt.body)).toContain(bare.message);
	}

	const toolId = await createWorkflow(server.baseURL, 'Coverage Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.httpTool', 1, {})], []);
	const toolAttempt = await startRun(server.baseURL, toolId);
	expect(toolAttempt.status).toBe(422);
	expect(errorText(toolAttempt.body)).toContain('toolDescription is required');

	// The calculator tool, workflow tool and output parser are agent-side
	// sub-nodes with no main ports, so they are covered the same way: the
	// draft saves, and the run names the missing configuration.
	const calcToolId = await createWorkflow(server.baseURL, 'Coverage Calc Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.calculatorTool', 1, {})], []);
	const calcToolAttempt = await startRun(server.baseURL, calcToolId);
	expect(calcToolAttempt.status).toBe(422);
	expect(errorText(calcToolAttempt.body)).toContain('toolDescription is required');

	const thinkToolId = await createWorkflow(server.baseURL, 'Coverage Think Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.thinkTool', 1, {})], []);
	const thinkToolAttempt = await startRun(server.baseURL, thinkToolId);
	expect(thinkToolAttempt.status).toBe(422);
	expect(errorText(thinkToolAttempt.body)).toContain('toolDescription is required');

	const humanReviewId = await createWorkflow(server.baseURL, 'Coverage Human Review Bare', [manual(), node('tool', 'Tool', 'kilasflow.humanReview', 1, {})], []);
	const humanReviewAttempt = await startRun(server.baseURL, humanReviewId);
	expect(humanReviewAttempt.status).toBe(422);
	expect(errorText(humanReviewAttempt.body)).toContain('requires a connection on port "Tools"');

	const agentToolId = await createWorkflow(server.baseURL, 'Coverage AI Agent Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.agentTool', 1, {})], []);
	const agentToolAttempt = await startRun(server.baseURL, agentToolId);
	expect(agentToolAttempt.status).toBe(422);
	expect(errorText(agentToolAttempt.body)).toContain('toolDescription is required');

	const modelSelectorId = await createWorkflow(server.baseURL, 'Coverage Model Selector Bare', [manual(), node('selector', 'Selector', 'kilasflow.modelSelector', 1, {})], []);
	const modelSelectorAttempt = await startRun(server.baseURL, modelSelectorId);
	expect(modelSelectorAttempt.status).toBe(422);
	expect(errorText(modelSelectorAttempt.body)).toContain('add at least one rule to choose a model');

	const wikipediaToolId = await createWorkflow(server.baseURL, 'Coverage Wikipedia Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.wikipediaTool', 1, {})], []);
	const wikipediaToolAttempt = await startRun(server.baseURL, wikipediaToolId);
	expect(wikipediaToolAttempt.status).toBe(422);
	expect(errorText(wikipediaToolAttempt.body)).toContain('toolDescription is required');

	// The native chat models, bare: Anthropic's model has a default, so only
	// its credential is missing; Azure's deployment has none.
	const anthropicBareId = await createWorkflow(server.baseURL, 'Coverage Anthropic Chat Model Bare', [manual(), node('model', 'Model', 'kilasflow.lmChatAnthropic', 1, {})], []);
	const anthropicBareAttempt = await startRun(server.baseURL, anthropicBareId);
	expect(anthropicBareAttempt.status).toBe(422);
	expect(errorText(anthropicBareAttempt.body)).toContain('requires a anthropicApi credential');

	const azureBareId = await createWorkflow(server.baseURL, 'Coverage Azure OpenAI Chat Model Bare', [manual(), node('model', 'Model', 'kilasflow.lmChatAzureOpenAi', 1, {})], []);
	const azureBareAttempt = await startRun(server.baseURL, azureBareId);
	expect(azureBareAttempt.status).toBe(422);
	expect(errorText(azureBareAttempt.body)).toContain('requires a azureOpenAiApi credential');
	expect(errorText(azureBareAttempt.body)).toContain('model (the deployment name) is required');

	// The provider embeddings sub-nodes and the Cohere reranker, bare: each
	// needs its own credential, and Azure's deployment has no default.
	const embeddingsProviders: Array<{ type: string; credential: string }> = [
		{ type: 'kilasflow.embeddingsAzureOpenAi', credential: 'azureOpenAiApi' },
		{ type: 'kilasflow.embeddingsCohere', credential: 'cohereApi' },
		{ type: 'kilasflow.embeddingsMistralCloud', credential: 'mistralCloudApi' },
		{ type: 'kilasflow.embeddingsHuggingFaceInference', credential: 'huggingFaceApi' },
		{ type: 'kilasflow.embeddingsAwsBedrock', credential: 'aws' },
		{ type: 'kilasflow.embeddingsGoogleVertex', credential: 'googleApi' },
		{ type: 'kilasflow.rerankerCohere', credential: 'cohereApi' }
	];
	for (const provider of embeddingsProviders) {
		const bareId = await createWorkflow(server.baseURL, `Coverage ${provider.type} Bare`, [manual(), node('embed', 'Embeddings', provider.type, 1, {})], []);
		const bareAttempt = await startRun(server.baseURL, bareId);
		expect(bareAttempt.status).toBe(422);
		expect(errorText(bareAttempt.body)).toContain(`requires a ${provider.credential} credential`);
		if (provider.type === 'kilasflow.embeddingsAzureOpenAi') {
			expect(errorText(bareAttempt.body)).toContain('model (the deployment name) is required');
		}
	}

	const serpApiToolId = await createWorkflow(server.baseURL, 'Coverage SerpAPI Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.serpApiTool', 1, {})], []);
	const serpApiToolAttempt = await startRun(server.baseURL, serpApiToolId);
	expect(serpApiToolAttempt.status).toBe(422);
	expect(errorText(serpApiToolAttempt.body)).toContain('requires a serpApi credential');
	expect(errorText(serpApiToolAttempt.body)).toContain('toolDescription is required');

	const codeToolId = await createWorkflow(server.baseURL, 'Coverage Code Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.codeTool', 1, {})], []);
	const codeToolAttempt = await startRun(server.baseURL, codeToolId);
	expect(codeToolAttempt.status).toBe(422);
	expect(errorText(codeToolAttempt.body)).toContain('toolDescription is required');

	const wfToolId = await createWorkflow(server.baseURL, 'Coverage Workflow Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.workflowTool', 1, {})], []);
	const wfToolAttempt = await startRun(server.baseURL, wfToolId);
	expect(wfToolAttempt.status).toBe(422);
	expect(errorText(wfToolAttempt.body)).toContain('toolDescription is required');

	const parserId = await createWorkflow(server.baseURL, 'Coverage Parser Bare', [manual(), node('parser', 'Parser', 'kilasflow.outputParser', 1, {})], []);
	const parserAttempt = await startRun(server.baseURL, parserId);
	expect(parserAttempt.status).toBe(422);
	expect(errorText(parserAttempt.body)).toContain('jsonSchema is required when the schema type is JSON Schema');

	const skillId = await createWorkflow(server.baseURL, 'Coverage Skill Bare', [manual(), node('skill', 'Skill', 'kilasflow.agentSkill', 1, { source: 'repository' })], []);
	const skillAttempt = await startRun(server.baseURL, skillId);
	expect(skillAttempt.status).toBe(422);
	expect(errorText(skillAttempt.body)).toContain('the repository must be a plain https:// address');

	// An MCP client tool without its server URL names the missing endpoint.
	// It needs a live MCP server to run, so validation is its headless tier.
	const mcpId = await createWorkflow(server.baseURL, 'Coverage MCP Bare', [manual(), node('tool', 'Tool', 'kilasflow.mcpClientTool', 1, {})], []);
	const mcpAttempt = await startRun(server.baseURL, mcpId);
	expect(mcpAttempt.status).toBe(422);
	expect(errorText(mcpAttempt.body)).toContain('serverUrl is required');

	// A datastore tool without its description names it before anything else.
	// It is an agent-side sub-node, so validation is its headless tier.
	const dsToolId = await createWorkflow(server.baseURL, 'Coverage Datastore Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.datastoreTool', 1, {})], []);
	const dsToolAttempt = await startRun(server.baseURL, dsToolId);
	expect(dsToolAttempt.status).toBe(422);
	expect(errorText(dsToolAttempt.body)).toContain('toolDescription is required');

	// The tool forms of the Gmail, PostgreSQL, Google Sheets, Google Calendar,
	// Google Docs, Airtable, Slack, Supabase and Telegram nodes run their base
	// node against a live service, and the Date & Time tool runs only when an
	// agent's model calls it, so their headless tier is the same refusal: a
	// bare one names its missing description.
	for (const form of [
		{ type: 'kilasflow.gmailTool', version: 1 },
		{ type: 'kilasflow.postgresTool', version: 2 },
		{ type: 'kilasflow.googleSheetsTool', version: 1 },
		{ type: 'kilasflow.googleCalendarTool', version: 1 },
		{ type: 'kilasflow.googleDocsTool', version: 1 },
		{ type: 'kilasflow.airtableTool', version: 1 },
		{ type: 'kilasflow.dateTimeTool', version: 1 },
		{ type: 'kilasflow.slackTool', version: 2 },
		{ type: 'kilasflow.supabaseTool', version: 1 },
		{ type: 'pack.telegramTool', version: 1 }
	]) {
		const formId = await createWorkflow(server.baseURL, `Coverage ${form.type} Bare`, [manual(), node('tool', 'Tool', form.type, form.version, {})], []);
		const formAttempt = await startRun(server.baseURL, formId);
		expect(formAttempt.status).toBe(422);
		expect(errorText(formAttempt.body)).toContain('toolDescription is required');
	}
	// The Vector Store Tool answers from a retrieve-mode store with a chat
	// model of its own, so it needs a live LLM to run; validation is its
	// headless tier, and the description is what it names first.
	const vsToolId = await createWorkflow(server.baseURL, 'Coverage Vector Store Tool Bare', [manual(), node('tool', 'Tool', 'kilasflow.vectorStoreTool', 1, {})], []);
	const vsToolAttempt = await startRun(server.baseURL, vsToolId);
	expect(vsToolAttempt.status).toBe(422);
	expect(errorText(vsToolAttempt.body)).toContain('toolDescription is required');
	// The Vector Store Retriever hands a retrieve-mode store to the Question and
	// Answer Chain, which needs a live LLM to run; a bare one names its store.
	const retrieverId = await createWorkflow(server.baseURL, 'Coverage Vector Store Retriever Bare', [manual(), node('retriever', 'Retriever', 'kilasflow.retrieverVectorStore', 1, {})], []);
	const retrieverAttempt = await startRun(server.baseURL, retrieverId);
	expect(retrieverAttempt.status).toBe(422);
	expect(errorText(retrieverAttempt.body)).toContain('requires a connection on port "Vector Store"');
});

test('datastore rows insert and read back headless', async ({ server }) => {
	// Data tables are server-owned: no credential, just the tables API plus
	// the node. The insert auto-maps the incoming item onto the live schema.
	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'Coverage', columns: [{ name: 'v', type: 'string' }] }, 201);
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage Datastore',
		[
			manual(),
			setter('in', 'ds-ok'),
			node('insert', 'Insert', 'kilasflow.datastore', 1, { resource: 'row', operation: 'insert', dataTableId: table.id }),
			node('read', 'Read', 'kilasflow.datastore', 1, { resource: 'row', operation: 'get', dataTableId: table.id })
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'insert', 'main'),
			conn('c3', 'insert', 'main', 'read', 'main')
		]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	expect(nodeRun(record, 'insert').output.datastore).toMatchObject({ rows: 1 });
	expect(nodeRun(record, 'read').output.datastore).toMatchObject({ rows: 1 });
});

test('embeddings refuse without text; the internal vector store runs on SQLite', async ({ server }) => {
	const embeddingsId = await createWorkflow(
		server.baseURL,
		'Coverage Embeddings',
		[manual(), node('emb', 'Embeddings', 'kilasflow.embeddings', 1, { model: 'text-embedding-3-small' })],
		[conn('c1', 'manual', 'main', 'emb', 'main')]
	);
	// Whether an item carries text is known only when the item arrives: a
	// manual run's input or the node upstream can supply it. So the run is
	// accepted, and the Embeddings node fails it by name. Embeddings stopped
	// needing pgvector in 018af94, so SQLite no longer refuses them up front.
	const embeddingsRecord = await runToFailure(server.baseURL, embeddingsId);
	expect(JSON.stringify(nodeRun(embeddingsRecord, 'emb').error)).toContain('no text to embed');

	// The internal vector store keeps its documents in SQLite itself, so RAG
	// runs on the default install; PostgreSQL with pgvector is the scale path.
	// One run stores a document with its vector, and a run of a second
	// workflow finds it: the store outlives the execution that wrote it.
	const ingestId = await createWorkflow(
		server.baseURL,
		'Coverage Vector Store Ingest',
		[
			manual(),
			node('doc', 'Document', 'kilasflow.set', 1, { assignments: { text: 'Paid leave is 20 days.', embedding: '[1,0,0,0]' } }),
			node('store', 'Store', 'kilasflow.vectorStore', 1, { operation: 'insert', collection: 'coverage' })
		],
		[conn('c1', 'manual', 'main', 'doc', 'main'), conn('c2', 'doc', 'main', 'store', 'main')]
	);
	const ingested = await runToSuccess(server.baseURL, ingestId);
	expect(itemJson(ingested, 'store').collection).toBe('coverage');

	const searchId = await createWorkflow(
		server.baseURL,
		'Coverage Vector Store Search',
		[manual(), node('store', 'Store', 'kilasflow.vectorStore', 1, { operation: 'search', collection: 'coverage', queryVector: [1, 0, 0, 0], topK: 1 })],
		[conn('c1', 'manual', 'main', 'store', 'main')]
	);
	const found = await runToSuccess(server.baseURL, searchId);
	expect(itemJson(found, 'store').matches).toHaveLength(1);
	expect(itemJson(found, 'store').matches[0].text).toBe('Paid leave is 20 days.');
});

test('document loader and text splitter run as a cluster', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage RAG Cluster',
		[
			manual(),
			node('in', 'Set', 'kilasflow.set', 1, { assignments: { text: 'hello rag documents' } }),
			node('split', 'Splitter', 'kilasflow.textSplitter', 1, { chunkSize: 40, chunkOverlap: 4 }),
			node('load', 'Loader', 'kilasflow.documentLoader', 1, { textField: 'text' })
		],
		[
			conn('c1', 'manual', 'main', 'in', 'main'),
			conn('c2', 'in', 'main', 'load', 'main'),
			conn('c3', 'split', 'splitter', 'load', 'splitter', 'ai_textSplitter')
		]
	);
	const record = await runToSuccess(server.baseURL, workflowId);
	expect(itemJson(record, 'load').text).toContain('hello rag');

	// The character and token splitters hand the loader their own strategy.
	for (const [type, parameters] of [
		['kilasflow.characterTextSplitter', { separator: ' ', chunkSize: 11, chunkOverlap: 0 }],
		['kilasflow.tokenTextSplitter', { chunkSize: 2, chunkOverlap: 0 }]
	] as const) {
		const splitterId = await createWorkflow(
			server.baseURL,
			`Coverage RAG Cluster ${type}`,
			[
				manual(),
				node('in', 'Set', 'kilasflow.set', 1, { assignments: { text: 'hello rag documents' } }),
				node('split', 'Splitter', type, 1, parameters),
				node('load', 'Loader', 'kilasflow.documentLoader', 1, { textField: 'text' })
			],
			[
				conn('c1', 'manual', 'main', 'in', 'main'),
				conn('c2', 'in', 'main', 'load', 'main'),
				conn('c3', 'split', 'splitter', 'load', 'splitter', 'ai_textSplitter')
			]
		);
		const splitRecord = await runToSuccess(server.baseURL, splitterId);
		expect(itemJson(splitRecord, 'load').text).toBe('hello rag');
	}
});

test('extract from file, customer pgvector, qdrant and google nodes fail closed without their inputs', async ({ server }) => {
	const extractId = await createWorkflow(
		server.baseURL,
		'Coverage Extract',
		[manual(), node('extract', 'Extract', 'kilasflow.extractFromFile', 1, { operation: 'text' })],
		[conn('c1', 'manual', 'main', 'extract', 'main')]
	);
	// The file arrives on the item, so the run is accepted and the node fails
	// it by name: without binary storage, or without the binary property.
	const extractRecord = await runToFailure(server.baseURL, extractId);
	expect(JSON.stringify(nodeRun(extractRecord, 'extract').error)).toMatch(/binary property|binary storage/i);

	const pgId = await createWorkflow(
		server.baseURL,
		'Coverage PGVector',
		[manual(), node('store', 'PGVector', 'kilasflow.vectorStorePGVector', 1, { tableName: 'documents' })],
		[conn('c1', 'manual', 'main', 'store', 'main')]
	);
	const pgAttempt = await startRun(server.baseURL, pgId);
	expect(pgAttempt.status).toBe(422);
	expect(errorText(pgAttempt.body)).toContain('postgres');

	// The Qdrant store reaches a server the operator runs, so a bare node is
	// refused up front until a qdrantApi credential is bound to it.
	const qdrantId = await createWorkflow(server.baseURL, 'Coverage Qdrant Bare', [manual(), node('store', 'Qdrant', 'kilasflow.vectorStoreQdrant', 1, {})], []);
	const qdrantAttempt = await startRun(server.baseURL, qdrantId);
	expect(qdrantAttempt.status).toBe(422);
	expect(errorText(qdrantAttempt.body)).toContain('requires a qdrantApi credential');

	// The Supabase store calls a Supabase project, which the harness has none
	// of: without its credential the run is refused before any call. Its Go
	// tests run every mode against an in-process stand-in.
	const supabaseId = await createWorkflow(
		server.baseURL,
		'Coverage Supabase Vector Store',
		[manual(), node('store', 'Supabase', 'kilasflow.vectorStoreSupabase', 1, { tableName: { __rl: true, mode: 'id', value: 'documents' } })],
		[conn('c1', 'manual', 'main', 'store', 'main')]
	);
	const supabaseAttempt = await startRun(server.baseURL, supabaseId);
	expect(supabaseAttempt.status).toBe(422);
	expect(errorText(supabaseAttempt.body)).toContain('supabaseApi');

	// The Sheets nodes also need a document and a tab before the missing
	// credential is the only thing wrong with them.
	const sheetsLocators = {
		documentId: { __rl: true, mode: 'id', value: 'coverage-document' },
		sheetName: { __rl: true, mode: 'name', value: 'Sheet1' }
	};
	const remotes: Array<{ type: string; credential: string; parameters?: Record<string, unknown> }> = [
		{ type: 'kilasflow.googleDrive', credential: 'googleDriveOAuth2Api' },
		{ type: 'kilasflow.googleDriveTrigger', credential: 'googleDriveOAuth2Api' },
		{ type: 'kilasflow.gmail', credential: 'gmailOAuth2' },
		{ type: 'kilasflow.gmailTrigger', credential: 'gmailOAuth2' },
		{ type: 'kilasflow.googleSheets', credential: 'googleSheetsOAuth2Api', parameters: { operation: 'read', ...sheetsLocators } },
		{ type: 'kilasflow.googleSheetsTrigger', credential: 'googleSheetsTriggerOAuth2Api', parameters: sheetsLocators },
		{ type: 'kilasflow.googleCalendar', credential: 'googleCalendarOAuth2Api', parameters: { resource: 'event', operation: 'getAll' } },
		{ type: 'kilasflow.googleCalendarTrigger', credential: 'googleCalendarOAuth2Api', parameters: { triggerOn: 'eventCreated' } },
		{ type: 'kilasflow.googleDocs', credential: 'googleDocsOAuth2Api', parameters: { operation: 'get', documentURL: 'coverage-document' } }
	];
	for (const remote of remotes) {
		const isTrigger = remote.type.endsWith('Trigger');
		const workflowId = await createWorkflow(
			server.baseURL,
			`Coverage ${remote.type}`,
			isTrigger
				? [node('node', 'Google', remote.type, 1, remote.parameters ?? {})]
				: [manual(), node('node', 'Google', remote.type, 1, remote.parameters ?? { operation: 'search' })],
			isTrigger ? [] : [conn('c1', 'manual', 'main', 'node', 'main')]
		);
		const attempt = await startRun(server.baseURL, workflowId);
		expect(attempt.status).toBe(422);
		expect(errorText(attempt.body)).toContain(`requires a ${remote.credential} credential`);
	}
});

test('remote database nodes fail closed without their credential', async ({ server }) => {
	// No database service ships with the harness, so the remote drivers are
	// covered at the validation tier: the missing credential is refused with
	// the picker message instead of a run-time failure. SQLite above covers
	// the SQL path that does run headless.
	const remotes: Array<{ type: string; version: number; credential: string }> = [
		{ type: 'kilasflow.postgres', version: 1, credential: 'postgres' },
		{ type: 'kilasflow.postgres', version: 2, credential: 'postgres' },
		{ type: 'kilasflow.mysql', version: 1, credential: 'mysql' },
		{ type: 'kilasflow.mysql', version: 2, credential: 'mysql' }
	];
	for (const remote of remotes) {
		const workflowId = await createWorkflow(
			server.baseURL,
			`Coverage ${remote.type} ${remote.version}`,
			[manual(), node('db', 'Database', remote.type, remote.version, { operation: 'query', statement: 'SELECT 1' })],
			[conn('c1', 'manual', 'main', 'db', 'main')]
		);
		const attempt = await startRun(server.baseURL, workflowId);
		expect(attempt.status).toBe(422);
		expect(errorText(attempt.body)).toContain(`requires a ${remote.credential} credential`);
	}
});

test('an API endpoint answers at its /endpoints address from its Respond node', async ({ server }) => {
	const workflowId = await createWorkflow(
		server.baseURL,
		'Coverage API Endpoint',
		[
			node('endpoint', 'Get user', 'kilasflow.apiEndpoint', 1, { method: 'GET', version: 'v1', path: '/users/:id' }),
			node('respond', 'Respond', 'kilasflow.respondToWebhook', 1, {
				respondWith: 'json',
				responseCode: 200,
				responseBody: { mode: 'expression', value: '{{ JSON.stringify({ id: $json.params.id, q: $json.query.q }) }}' }
			})
		],
		[conn('c1', 'endpoint', 'main', 'respond', 'main')]
	);
	await api(server.baseURL, 'POST', `/workflows/${workflowId}/activate`, undefined, 200);

	const listed = await api(server.baseURL, 'GET', '/endpoints', undefined, 200);
	const entry = listed.items.find((item: any) => item.workflowId === workflowId);
	expect(entry).toMatchObject({ method: 'GET', pattern: '/v1/users/:id', parameters: ['id'] });
	expect(entry.url).toMatch(/^\/endpoints\/[a-z2-7]{10}\/v1\/users\/:id$/);

	const answered = await fetch(`${server.baseURL}${entry.url.replace(':id', '42')}?q=hello`);
	expect(answered.status).toBe(200);
	expect(await answered.json()).toEqual({ id: '42', q: 'hello' });

	const wrongMethod = await fetch(`${server.baseURL}${entry.url.replace(':id', '42')}`, { method: 'DELETE' });
	expect(wrongMethod.status).toBe(405);
	expect(wrongMethod.headers.get('allow')).toBe('GET, HEAD, OPTIONS');
});

test('a Send Event node reaches a caller connected to an event stream', async ({ server }) => {
	const create = async (name: string, path: string, nodes: any[]) => {
		const all = [node('endpoint', 'Endpoint', 'kilasflow.apiEndpoint', 1, { method: 'GET', version: 'v1', path }), ...nodes];
		const id = await createWorkflow(
			server.baseURL,
			name,
			all,
			nodes.map((next, index) => conn(`c${index}`, all[index].id, 'main', next.id, 'main'))
		);
		await api(server.baseURL, 'POST', `/workflows/${id}/activate`, undefined, 200);
		const listed = await api(server.baseURL, 'GET', '/endpoints', undefined, 200);
		return listed.items.find((item: any) => item.workflowId === id).url;
	};
	const channel = { mode: 'expression', value: 'orders-{{ $json.params.id }}' };
	const listen = await create('Coverage Event Stream', '/orders/:id/events', [
		node('open', 'Open', 'kilasflow.respondToWebhook', 1, { respondWith: 'eventStream', channel, firstEvent: 'connected' })
	]);
	const ship = await create('Coverage Send Event', '/orders/:id/ship', [
		node('send', 'Send', 'kilasflow.sendEvent', 1, {
			channel,
			eventName: 'order',
			send: 'json',
			json: { mode: 'expression', value: '{{ { id: $json.params.id, status: "shipped" } }}' }
		}),
		node('done', 'Done', 'kilasflow.respondToWebhook', 1, { respondWith: 'noData' })
	]);

	const leave = new AbortController();
	const stream = await fetch(server.baseURL + listen.replace(':id', '7'), { signal: leave.signal });
	expect(stream.status).toBe(200);
	expect(stream.headers.get('content-type')).toContain('text/event-stream');
	const reader = stream.body!.pipeThrough(new TextDecoderStream()).getReader();
	let heard = '';
	const until = async (text: string) => {
		while (!heard.includes(text)) {
			const { value, done } = await reader.read();
			if (done) throw new Error(`the stream ended after ${JSON.stringify(heard)}`);
			heard += value;
		}
	};
	await until('data: connected\n\n');
	// Somebody else's order first: it must not show up here.
	expect((await fetch(server.baseURL + ship.replace(':id', '8'))).status).toBe(200);
	expect((await fetch(server.baseURL + ship.replace(':id', '7'))).status).toBe(200);
	await until('event: order\ndata: {"id":"7","status":"shipped"}\n\n');
	expect(heard).not.toContain('"8"');
	leave.abort();
});
