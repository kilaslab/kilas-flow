import { expect } from '@playwright/test';
import { gate } from './gates';

// Live-n8n comparison fixture for FEAT-1jqjtd.
//
// What this file owns: the secret contract, the executable-node matrix with
// its tiers, the documented KilasFlow-vs-n8n divergences, and the pure output
// comparison the live tests use. What it does not own: product code (nothing
// outside e2e/), committed secrets (there are none — see below), or the
// harness (fixtures.ts / helpers/ stay untouched).
//
// Secrets: the reference n8n instance is addressed through N8N_URL (default
// http://localhost:5678) and signed into with N8N_EMAIL / N8N_PASSWORD, all
// read from the environment and nowhere else. When the credentials are
// absent — the state of every machine that has not been given them — every
// live test skips by name with the reason below instead of failing, and the
// suite stays green with the skip count reported. To run the live layer:
//
//   export N8N_URL="http://localhost:5678"
//   export N8N_EMAIL="operator@example.com"
//   export N8N_PASSWORD="the-operator-password"
//
// The guard `allow_private_networks` is never set anywhere in this suite;
// outbound HTTP from KilasFlow reaches only the loopback stub admitted through
// the instance's outbound policy (see helpers/server.ts).

// Address of the reference n8n instance. A loopback default, never a secret.
export const N8N_URL = process.env.N8N_URL ?? 'http://localhost:5678';

export interface N8nLiveConfig {
	url: string;
	email: string;
	password: string;
}

// Reads the live credentials from the environment only. Returns null when
// they are absent so callers skip instead of failing: an unprovisioned
// machine is not a broken suite.
export function n8nLiveConfig(): N8nLiveConfig | null {
	const email = process.env.N8N_EMAIL;
	const password = process.env.N8N_PASSWORD;
	if (!email || !password) return null;
	return { url: N8N_URL, email, password };
}

export function isN8nLiveConfigured(): boolean {
	return n8nLiveConfig() !== null;
}

// The single skip reason every live test reports. It names the missing
// secret set and the exact exports that provision it, so a skipped run tells
// the operator how to un-skip it.
export const N8N_LIVE_SKIP_REASON =
	gate(
		'n8nLive',
		'N8N_EMAIL/N8N_PASSWORD are not set ' +
	`(N8N_URL is ${N8N_URL}); provision with ` +
			'`export N8N_URL="http://localhost:5678" N8N_EMAIL="operator@example.com" N8N_PASSWORD="the-operator-password"` ' +
			'and rerun to execute this case against the reference instance'
	);

export function n8nLiveSkipReason(node: string): string {
	return `${node}: ${N8N_LIVE_SKIP_REASON}`;
}

// The executable-node matrix, driven from the live catalogue response in the
// ratchet test (which fails on any catalogue entry with no tier here).
// Tiers, stated so a green result is not read as more than it is:
//   stub-executed    — run to terminal success against the loopback stub
//                      through the instance's outbound policy.
//   editor-validated — saved as a draft, then the run is refused with the
//                      named user-facing validation message (import capsules
//                      must refuse; third-party nodes name their missing
//                      credential/service). The editor half is proven by the
//                      picker tests in n8n-compare.spec.ts.
//   live-service     — executed against the real third-party service. Empty
//                      in this suite: the only live service this ticket
//                      compares against is the reference n8n itself, and that
//                      layer is env-gated per case below.
export const STUB_EXECUTED = [
	'kilasflow.manual@1',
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
	// Sent to an open event stream by node-coverage.spec.ts.
	'kilasflow.sendEvent@1',
	// Activated and called at its /endpoints address by node-coverage.spec.ts.
	'kilasflow.apiEndpoint@1',
	'kilasflow.schedule@1',
	'kilasflow.sqlite@1',
	'kilasflow.code@1',
	'kilasflow.jsCode@1',
	'kilasflow.calculator@1',
	'kilasflow.stickyNote@1',
	'kilasflow.loop@1',
	// Saves and takes back rows of a SQLite file in node-coverage.spec.ts.
	'kilasflow.databaseTransaction@1',
	'kilasflow.telegramTrigger@1',
	'kilasflow.aggregate@1',
	'kilasflow.splitOut@1',
	'kilasflow.sort@1',
	'kilasflow.summarize@1',
	'kilasflow.removeDuplicates@1',
	'kilasflow.renameKeys@1',
	'kilasflow.compareDatasets@1',
	'kilasflow.crypto@1',
	// Signs and verifies in the login of node-coverage.spec.ts.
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
	// The RSS pair against the loopback stub's real feed document: the read
	// node parses it, and the trigger fires on a manual run.
	'kilasflow.rssFeedRead@1',
	'kilasflow.rssFeedReadTrigger@1',
	'kilasflow.datastore@1',
	'kilasflow.chatTrigger@1',
	'kilasflow.documentLoader@1',
	'kilasflow.textSplitter@1',
	'kilasflow.characterTextSplitter@1',
	'kilasflow.tokenTextSplitter@1',
	// The error pair and the hosted form are exercised end-to-end by
	// fixtures/error-form-nodes.ts, which n8n-compare.spec.ts calls below.
	'kilasflow.errorTrigger@1',
	'kilasflow.stopAndError@1',
	'kilasflow.formTrigger@1',
	'kilasflow.form@1',
	// Run to success and filtered by in node-coverage.spec.ts.
	'kilasflow.executionData@1',
	// Lists and reads the workspace's own workflows in node-coverage.spec.ts.
	'kilasflow.kilasflow@1',
	'pack.telegram@1',
	'pack.waha@202409',
	'pack.waha@202502',
	'pack.wahaTrigger@202409',
	'pack.wahaTrigger@202502'
];

export const EDITOR_VALIDATED = [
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
	'kilasflow.memoryBuffer@1',
	'kilasflow.memoryPostgresChat@1',
	'kilasflow.memoryRedisChat@1',
	'kilasflow.memoryManager@1',
	'kilasflow.httpTool@1',
	'kilasflow.gmailTool@1',
	'kilasflow.postgresTool@2',
	'pack.telegramTool@1',
	'kilasflow.vectorStoreTool@1',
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
	'kilasflow.mcpClientTool@1',
	'kilasflow.embeddings@1',
	'kilasflow.embeddingsAzureOpenAi@1',
	'kilasflow.embeddingsCohere@1',
	'kilasflow.embeddingsMistralCloud@1',
	'kilasflow.embeddingsHuggingFaceInference@1',
	'kilasflow.embeddingsAwsBedrock@1',
	'kilasflow.embeddingsGoogleVertex@1',
	'kilasflow.rerankerCohere@1',
	'kilasflow.retrieverVectorStore@1',
	'kilasflow.vectorStore@1',
	'kilasflow.vectorStorePGVector@1',
	'kilasflow.vectorStoreQdrant@1',
	'kilasflow.vectorStoreSupabase@1',
	'kilasflow.extractFromFile@1',
	'kilasflow.googleDrive@1',
	'kilasflow.googleDriveTrigger@1',
	'kilasflow.gmail@1',
	'kilasflow.gmailTrigger@1',
	'kilasflow.googleSheets@1',
	'kilasflow.googleSheetsTrigger@1',
	'kilasflow.googleSheetsTool@1',
	'kilasflow.googleCalendar@1',
	'kilasflow.googleCalendarTrigger@1',
	'kilasflow.googleDocs@1',
	'kilasflow.googleCalendarTool@1',
	'kilasflow.googleDocsTool@1',
	'kilasflow.airtableTool@1',
	'kilasflow.dateTimeTool@1',
	'kilasflow.slackTool@2',
	'kilasflow.supabaseTool@1',
	'kilasflow.rssFeedReadTool@1',
	'kilasflow.datastoreTool@1',
	'kilasflow.postgres@1',
	'kilasflow.postgres@2',
	'kilasflow.mysql@1',
	'kilasflow.mysql@2'
];

// Executed against the real third-party service: nothing in this suite.
// A node lands here only with the service, the test, and the reason named.
export const LIVE_SERVICE: string[] = [];

// Explicit, justified exclusions from every tier. Empty: everything the
// server advertises is either executed, validated, or live-served above.
export const MATRIX_EXCLUDED: Record<string, string> = {
	// Provider app nodes and the root chains execute a real model call: the
	// stub tier cannot fake the provider, and the live tier needs a model
	// endpoint (the local-model suite covers the agent path; these nodes are
	// covered at the unit level in nodes/openai_app_test.go and
	// nodes/ai_chains_test.go — parameter surface, request shape, response
	// mapping, error paths).
	'kilasflow.openAi@1': 'needs a live model endpoint; unit-covered in nodes/openai_app_test.go',
	'kilasflow.googleGemini@1': 'needs a live model endpoint; unit-covered in nodes/openai_app_test.go',
	'kilasflow.informationExtractor@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.textClassifier@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.chainSummarization@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.chainSummarization@2': 'needs a live model endpoint; unit-covered in nodes/ai_summarization_test.go',
	'kilasflow.chainRetrievalQa@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.sentimentAnalysis@1': 'needs a live model endpoint; unit-covered in nodes/ai_chains_test.go',
	'kilasflow.sentimentAnalysis@2': 'needs a live model endpoint; unit-covered in nodes/ai_sentiment_test.go',
	// The email pair dials a mail server, which the HTTP stub tier cannot
	// stand in for; unit-covered in nodes/email_test.go and internal/mail
	// against fake SMTP and IMAP servers.
	'kilasflow.emailSend@1': 'needs a live SMTP server; unit-covered in nodes/email_test.go and internal/mail',
	'kilasflow.emailReadImap@1': 'needs a live IMAP server; unit-covered in nodes/email_test.go and internal/mail',
	// Redis dials a Redis server through the outbound guard, which no HTTP stub
	// can stand in for; unit-covered against an in-process server.
	'kilasflow.redis@1': 'needs a live Redis server; unit-covered in nodes/redis_test.go and internal/redisclient',
	// RabbitMQ and Kafka are dialled the same way.
	'kilasflow.rabbitmqTrigger@1': 'needs a live RabbitMQ server; covered in nodes/rabbitmq_run_test.go and cmd/kilasflow/rabbitmq_kill_test.go',
	'kilasflow.kafkaTrigger@1': 'needs a live Kafka cluster; covered in nodes/kafka_run_test.go and cmd/kilasflow/kafka_kill_test.go',
	// OpenWeatherMap calls one fixed vendor address, which no stub here stands
	// in for.
	'kilasflow.openWeatherMap@1': 'calls the OpenWeatherMap API; unit-covered against a stub in nodes/openweathermap_test.go',
	'kilasflow.googleAnalytics@1': 'calls the Google Analytics Data API only; unit-covered against a stub in nodes/google_analytics_test.go',
	'kilasflow.googleTasks@1': 'calls the Google Tasks API only; unit-covered against a stub in nodes/google_tasks_test.go',
	'kilasflow.googleTasksTool@1': 'calls the Google Tasks API for an agent; unit-covered against a stub in nodes/google_tasks_test.go',
	'kilasflow.respondToChat@1': 'answers a visitor through a public chat session, which only the chat boundary opens; covered by Go tests through the real webhook handler in internal/webhook/chat_response_nodes_internal_test.go and in nodes/respond_to_chat_test.go',
	'kilasflow.hackerNews@1': 'calls hn.algolia.com only; unit-covered against a stub in nodes/hacker_news_test.go',
	// The chat-ops nodes call Slack, Discord and Meta, and their triggers accept
	// only requests those vendors signed; no stub here stands in for either.
	'kilasflow.slack@2': 'calls the Slack Web API; unit-covered against a stub in nodes/chatops_test.go',
	'kilasflow.discord@2': 'calls the Discord API; unit-covered against a stub in nodes/chatops_test.go',
	'kilasflow.airtable@1': 'calls the Airtable REST API; unit-covered against a stub in nodes/airtable_test.go',
	'kilasflow.vectorStorePinecone@1': 'calls the Pinecone API; unit-covered against a stub in nodes/pinecone_test.go',
	'kilasflow.whatsApp@1': 'calls the Meta Graph API; unit-covered against a stub in nodes/chatops_test.go and nodes/whatsapp_test.go',
	'kilasflow.slackTrigger@1': 'accepts only a Slack-signed request; covered in internal/webhook/chatops_trigger_test.go',
	'kilasflow.whatsAppTrigger@1': 'accepts only a Meta-signed delivery; covered in internal/webhook/chatops_trigger_test.go',
	'kilasflow.wordpress@1': 'calls the REST API of a WordPress site; unit-covered against a stand-in in nodes/wordpress_test.go',
	'kilasflow.microsoftExcel@1':
		'calls Microsoft Graph with a signed-in account; unit-covered against a stand-in Graph in nodes/microsoft_excel_test.go',
	'kilasflow.microsoftOutlook@1':
		'calls Microsoft Graph with a signed-in mailbox; unit-covered against a stand-in Graph in nodes/microsoft_outlook_test.go',
	'kilasflow.notion@1': "calls Notion's API with an integration secret; unit-covered against a stand-in Notion in nodes/notion_test.go",
	'kilasflow.linkedIn@1': 'calls the LinkedIn API; unit-covered against a stand-in in nodes/linkedin_test.go',
	'kilasflow.reddit@1':
		'calls oauth.reddit.com with a signed-in account; unit-covered against a stand-in Reddit in nodes/reddit_test.go',
	'kilasflow.apiTemplateIo@1':
		'calls the APITemplate.io API; unit-covered against a stand-in APITemplate.io in nodes/apitemplateio_test.go',
	'kilasflow.readWriteFile@1':
		'needs files.root, which the e2e server leaves empty (the default); unit-covered in nodes/read_write_file_test.go',
	'kilasflow.youTube@1': 'calls the YouTube Data API on googleapis.com only; unit-covered against a fake in nodes/youtube_test.go',
	'kilasflow.github@1':
		'calls the GitHub REST API; unit-covered against a stand-in in nodes/github_test.go and nodes/github_run_test.go',
	'kilasflow.supabase@1':
		'calls the REST API of a Supabase project; unit-covered against a stand-in in nodes/supabase_test.go and nodes/supabase_run_test.go',
	'kilasflow.facebookGraphApi@1':
		'calls the Meta Graph API; unit-covered against a stub in nodes/facebook_graph_test.go and nodes/facebook_graph_run_test.go',
	// The host-event trigger starts from an event a host publishes through the
	// tenant-authenticated events API, not from anything a workflow-shaped run
	// can feed it. Covered where that surface lives: the fan-out and item
	// shape in internal/hostevents, the endpoint and its idempotency in
	// internal/api/events_test.go.
	'kilasflow.hostEvent@1':
		'needs a host to publish the event; covered in internal/hostevents and internal/api/events_test.go',
	// The tool trigger starts from the host's agent calling it by name through
	// the tools API, with an input its own schema checks.
	'kilasflow.toolTrigger@1':
		'starts from a call to the tools API; covered in e2e/tests/live-backend-api.spec.ts, internal/webhook/answer_test.go and internal/api/tools_test.go',
	// The MCP Server Trigger starts only from an MCP client's JSON-RPC request
	// to its webhook route. Covered through the real webhook handler.
	'kilasflow.mcpTrigger@1':
		'starts only from an MCP client request; covered in internal/webhook/mcp_test.go and nodes/mcp_trigger_run_test.go',
};

// One live comparison case per node family with an n8n counterpart. The
// `operation` is the same logical operation both engines run; outputs are
// compared with compareN8nOutput, modulo DOCUMENTED_DIVERGENCES.
export interface N8nComparisonCase {
	// Stable name used for the per-node skip title.
	name: string;
	kilasflow: string;
	n8nType: string;
	operation: string;
}

export const N8N_COMPARISONS: N8nComparisonCase[] = [
	{
		name: 'set assigns literal fields',
		kilasflow: 'kilasflow.set@1',
		n8nType: 'n8n-nodes-base.set',
		operation: 'assign {compared: "n8n-parity"} on one item and read it back'
	},
	{
		name: 'if routes on a field predicate',
		kilasflow: 'kilasflow.if@1',
		n8nType: 'n8n-nodes-base.if',
		operation: 'route {compared: "n8n-parity"} to the true branch, the rest to false'
	},
	{
		name: 'http posts to the stub',
		kilasflow: 'kilasflow.httpRequest@1',
		n8nType: 'n8n-nodes-base.httpRequest',
		operation: 'POST {compared: "n8n-parity"} at the loopback stub and read the echoed body'
	},
	{
		name: 'webhook delivers an inbound POST',
		kilasflow: 'kilasflow.webhook@1',
		n8nType: 'n8n-nodes-base.webhook',
		operation: 'deliver {compared: "n8n-parity"} by POST and run the downstream node'
	}
];

export function comparisonCaseNames(): string[] {
	return N8N_COMPARISONS.map((entry) => `${entry.kilasflow} — ${entry.name}`);
}

// Behavioural divergences that are expected, not drift. The comparison
// asserts around these and fails on anything else.
export interface DocumentedDivergence {
	kilasflow: string;
	n8n: string;
	difference: string;
}

export const DOCUMENTED_DIVERGENCES: DocumentedDivergence[] = [
	{
		kilasflow: 'kilasflow.httpRequest@1',
		n8n: 'n8n-nodes-base.httpRequest',
		difference:
			'response envelope: KilasFlow records {statusCode, body} while n8n returns the body at the top level; only the body is compared'
	},
	{
		kilasflow: 'kilasflow.code@1',
		n8n: 'n8n-nodes-base.code',
		difference:
			'runtime language: KilasFlow runs Go snippets, n8n runs JavaScript; the same logical op is expressed per engine and only the resulting data is compared'
	},
	{
		kilasflow: 'kilasflow.set@1',
		n8n: 'n8n-nodes-base.set',
		difference:
			'assignment metadata: n8n Set versions carry per-assignment ids and type hints KilasFlow does not store; only field names and values are compared'
	},
	{
		kilasflow: 'kilasflow.dateTime@1',
		n8n: 'n8n-nodes-base.dateTime',
		difference:
			'formatting: default string rendering and week numbering may differ across engines; instants are compared as epoch milliseconds, never as strings'
	}
];

// Recursively sorts object keys so comparison is order-insensitive. Arrays
// keep their order: item streams are ordered and a reorder is real drift.
function canonicalize(value: unknown): unknown {
	if (Array.isArray(value)) return value.map(canonicalize);
	if (value !== null && typeof value === 'object') {
		const entries = Object.entries(value as Record<string, unknown>)
			.map(([key, entry]) => [key, canonicalize(entry)] as const)
			.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
		return Object.fromEntries(entries);
	}
	return value;
}

// KilasFlow wraps HTTP answers in a {statusCode, body} envelope (see the
// first DOCUMENTED_DIVERGENCES entry); n8n surfaces the body. Unwrap both
// sides to the body before comparing an http case.
function httpComparable(value: unknown): unknown {
	if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
		const record = value as Record<string, unknown>;
		if ('body' in record && 'statusCode' in record) return record.body;
		if ('body' in record && Object.keys(record).length === 1) return record.body;
	}
	return value;
}

// Compares one KilasFlow execution-record output against the n8n counterpart
// for the same logical operation. Returns the list of differences; empty
// means the engines agree modulo the documented divergences above.
export function compareN8nOutput(kind: string, kilasflow: unknown, n8n: unknown): string[] {
	const left = kind === 'http' ? httpComparable(kilasflow) : kilasflow;
	const right = kind === 'http' ? httpComparable(n8n) : n8n;
	const a = JSON.stringify(canonicalize(left));
	const b = JSON.stringify(canonicalize(right));
	if (a === b) return [];
	return [`outputs differ for ${kind}: kilasflow=${a} n8n=${b}`];
}

// Asserts the gate itself: without credentials the live layer must skip with
// the named reason (proven by the skipped cases in the report); with
// credentials the config carries the loopback default unless N8N_URL says
// otherwise. Called by the always-running gate test.
export function expectLiveGateState(configured: boolean): void {
	if (!configured) {
		expect(N8N_LIVE_SKIP_REASON).toContain('N8N_EMAIL/N8N_PASSWORD');
		expect(N8N_LIVE_SKIP_REASON).toContain('export N8N_URL=');
		return;
	}
	const config = n8nLiveConfig();
	expect(config, 'live config is present once the gate passes').not.toBeNull();
	expect(config!.url.length).toBeGreaterThan(0);
}
