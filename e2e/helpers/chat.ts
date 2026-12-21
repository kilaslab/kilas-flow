import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import { once } from 'node:events';

// Helpers for the public Chat Trigger: a scripted OpenAI-compatible model an
// AI Agent can answer with, a second loopback origin to host pages on, the
// chat workflows themselves, and the calls that publish one and find its
// address. Shared by the hosted chat suite and its showcase scenes.

type JsonObject = Record<string, unknown>;

// ---------- The scripted model ----------

export interface ScriptedModel {
	// The `host:port` the instance's outbound policy has to admit.
	endpoint: string;
	// What a Chat Model node's baseUrl points at.
	baseURL: string;
	// What the model answers, as the chunks a stream sends; a non-streamed
	// answer is the chunks joined. Reads the newest user turn, so every run of
	// a test is answered from what the visitor wrote.
	script: (lastUserMessage: string) => string[];
	// The pause before each streamed chunk after the first, so a test can see
	// a reply arrive in pieces.
	chunkDelayMs: number;
	// Every request body the model received, oldest first.
	requests: JsonObject[];
	close: () => Promise<void>;
}

// The default answer: a short markdown list, so a reply exercises the
// widget's markdown rendering and not only its text.
export function defaultScript(lastUserMessage: string): string[] {
	return [
		`Here is what I found for “${lastUserMessage}”:\n\n`,
		'- Open daily from 08:00 to 22:00\n',
		'- Free delivery on orders over Rp 100.000'
	];
}

// An OpenAI-compatible endpoint. A request with `stream: true` is answered as
// server-sent events, one `data:` frame per chunk of the script, then a
// finish_reason and [DONE]; any other request with one JSON completion. Every
// path is answered the same way, so the node's baseUrl can be the bare origin.
export async function startScriptedModel(): Promise<ScriptedModel> {
	const requests: JsonObject[] = [];
	const model: Omit<ScriptedModel, 'endpoint' | 'baseURL' | 'close'> = {
		script: defaultScript,
		chunkDelayMs: 0,
		requests
	};
	const server: Server = createServer((request: IncomingMessage, response: ServerResponse) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			let body: JsonObject = {};
			try {
				body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}') as JsonObject;
			} catch {
				// A model list request (GET /models) has no body.
			}
			if (request.method === 'GET') {
				response.writeHead(200, { 'content-type': 'application/json' });
				response.end(JSON.stringify({ data: [{ id: 'scripted' }] }));
				return;
			}
			requests.push(body);
			const parts = model.script(lastUserText(body));
			if (body.stream === true) {
				void streamParts(response, parts, model.chunkDelayMs);
				return;
			}
			response.writeHead(200, { 'content-type': 'application/json' });
			response.end(
				JSON.stringify({
					choices: [{ message: { role: 'assistant', content: parts.join('') }, finish_reason: 'stop' }],
					usage: { prompt_tokens: 12, completion_tokens: 24, total_tokens: 36 }
				})
			);
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the scripted model');
	let closed = false;
	return Object.assign(model, {
		endpoint: `127.0.0.1:${address.port}`,
		baseURL: `http://127.0.0.1:${address.port}`,
		close: async () => {
			if (closed) return;
			closed = true;
			server.closeAllConnections();
			server.close();
			await once(server, 'close').catch(() => undefined);
		}
	});
}

function lastUserText(body: JsonObject): string {
	const messages = Array.isArray(body.messages) ? (body.messages as JsonObject[]) : [];
	for (let index = messages.length - 1; index >= 0; index -= 1) {
		const message = messages[index]!;
		if (message.role !== 'user') continue;
		if (typeof message.content === 'string') return message.content;
		if (Array.isArray(message.content)) {
			return (message.content as JsonObject[])
				.map((part) => (typeof part.text === 'string' ? part.text : ''))
				.join('');
		}
	}
	return '';
}

async function streamParts(response: ServerResponse, parts: string[], delayMs: number): Promise<void> {
	response.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache', connection: 'keep-alive' });
	const frame = (payload: unknown) => response.write(`data: ${JSON.stringify(payload)}\n\n`);
	for (const [index, part] of parts.entries()) {
		if (index > 0 && delayMs > 0) await new Promise((resolveDelay) => setTimeout(resolveDelay, delayMs));
		if (response.destroyed) return;
		frame({ choices: [{ index: 0, delta: index === 0 ? { role: 'assistant', content: part } : { content: part } }] });
	}
	frame({ choices: [{ index: 0, delta: {}, finish_reason: 'stop' }], usage: { prompt_tokens: 12, completion_tokens: 24, total_tokens: 36 } });
	response.end('data: [DONE]\n\n');
}

// ---------- A second origin ----------

export interface PageHost {
	// The host's own origin: loopback like the instance, on another port, so
	// it is another origin to the browser (CORS applies) without being a less
	// private address than the instance (Private Network Access does not).
	origin: string;
	// Serves `html` at `path` until the host closes.
	serve: (path: string, html: string) => string;
	close: () => Promise<void>;
}

export async function startPageHost(): Promise<PageHost> {
	const pages = new Map<string, string>();
	const server: Server = createServer((request: IncomingMessage, response: ServerResponse) => {
		const path = new URL(request.url ?? '/', 'http://127.0.0.1').pathname;
		const html = pages.get(path);
		if (html === undefined) {
			response.writeHead(404, { 'content-type': 'text/plain' });
			response.end('not found');
			return;
		}
		response.writeHead(200, { 'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store' });
		response.end(html);
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the page host');
	const origin = `http://127.0.0.1:${address.port}`;
	let closed = false;
	return {
		origin,
		serve: (path, html) => {
			pages.set(path, html);
			return `${origin}${path}`;
		},
		close: async () => {
			if (closed) return;
			closed = true;
			server.closeAllConnections();
			server.close();
			await once(server, 'close').catch(() => undefined);
		}
	};
}

// A host page that mounts the embeddable widget from the instance: the
// `createChat` call a site makes, with the options given as JSON. Events the
// widget reports are kept on window.__chatEvents for the test to read.
export function widgetHostPage(options: { instance: string; chat: JsonObject; title?: string; body?: string }): string {
	const chatOptions = JSON.stringify(options.chat).replace(/</g, '\\u003c');
	return `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${options.title ?? 'Widget host'}</title></head>
<body>
${options.body ?? '<h1>Widget host</h1>'}
<script type="module">
import { createChat } from '${options.instance}/chat-widget/v1/index.js';
window.__chatEvents = [];
const options = ${chatOptions};
options.onEvent = (event) => window.__chatEvents.push(event);
window.__chat = createChat(options);
window.__chatMounted = true;
</script>
</body></html>
`;
}

// ---------- Chat workflows ----------

export interface ChatTriggerSettings {
	public?: boolean;
	mode?: 'hostedChat' | 'webhook';
	authentication?: 'none' | 'basicAuth' | 'kilasflowUserAuth';
	initialMessages?: string;
	options?: JsonObject;
}

function chatTriggerNode(settings: ChatTriggerSettings, credentials?: Record<string, string>): JsonObject {
	const { options, ...rest } = settings;
	return {
		id: 'chat',
		name: 'When chat message received',
		type: 'kilasflow.chatTrigger',
		typeVersion: 1,
		position: { x: 0, y: 0 },
		parameters: { public: true, ...rest, options: options ?? {} },
		...(credentials ? { credentials } : {})
	};
}

// A public chat whose reply is an Edit Fields node echoing the message: no
// model, so it suits every test about the page and the protocol rather than
// about an agent.
export function echoChatDocument(name: string, settings: ChatTriggerSettings, credentials?: Record<string, string>): JsonObject {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			chatTriggerNode(settings, credentials),
			{
				id: 'reply',
				name: 'Reply',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 260, y: 0 },
				parameters: { assignments: { output: { mode: 'expression', value: '{{ "Echo: " + $json.chatInput }}' } } }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'reply', port: 'main' } }],
		settings: {}
	};
}

// A public chat answered by an AI Agent over the scripted model. With
// `memory`, a Simple Memory keyed by the chat's session id is wired into both
// the agent (which writes the conversation) and the trigger (which reads it
// back for a returning visitor).
export function agentChatDocument(
	name: string,
	settings: ChatTriggerSettings,
	model: { baseURL: string; stream: boolean },
	extra: { memory?: boolean; systemMessage?: string } = {}
): JsonObject {
	const nodes: JsonObject[] = [
		chatTriggerNode(settings),
		{
			id: 'agent',
			name: 'Support agent',
			type: 'kilasflow.agent',
			typeVersion: 1,
			position: { x: 300, y: 0 },
			parameters: {
				prompt: { mode: 'expression', value: '{{ $json.chatInput }}' },
				systemMessage: extra.systemMessage ?? 'You answer questions about Warung Sari.'
			}
		},
		{
			id: 'model',
			name: 'Scripted model',
			type: 'kilasflow.chatModel',
			typeVersion: 1,
			position: { x: 220, y: 240 },
			parameters: { model: 'scripted', baseUrl: model.baseURL, stream: model.stream }
		}
	];
	const connections: JsonObject[] = [
		{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
		{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } }
	];
	if (extra.memory) {
		nodes.push({
			id: 'memory',
			name: 'Simple Memory',
			type: 'kilasflow.memoryBuffer',
			typeVersion: 1,
			position: { x: 380, y: 240 },
			parameters: { sessionIdType: 'fromInput', sessionKey: { mode: 'expression', value: '{{ $json.sessionId }}' } }
		});
		connections.push(
			{ id: 'c3', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } },
			{ id: 'c4', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'chat', port: 'memory' } }
		);
	}
	return { schemaVersion: 1, name, nodes, connections, settings: {} };
}

// ---------- Publishing ----------

async function v1(baseURL: string, method: string, path: string, body?: unknown, want = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: body === undefined ? {} : { 'content-type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const text = await response.text();
	if (response.status !== want) throw new Error(`${method} ${path}: status ${response.status}, want ${want} (body: ${text})`);
	return text ? JSON.parse(text) : undefined;
}

export interface PublishedChat {
	workflowId: string;
	// The chat's absolute address, as the trigger's properties show it.
	url: string;
	// The same, root-relative: /webhook/<route>.
	path: string;
}

// The address the API gives the Chat Trigger, root-relative
// (/webhook/<route>, no host: the editor's properties panel puts its own
// origin in front). The API lists it only while the chat is public. Minted
// on first ask and the same for the node's lifetime, so it can be read
// before activation.
export async function chatAddress(baseURL: string, workflowId: string, nodeId = 'chat'): Promise<string> {
	const routes = (await v1(baseURL, 'GET', `/workflows/${workflowId}/webhooks`)) as Array<{ nodeId: string; url: string }>;
	const route = routes.find((entry) => entry.nodeId === nodeId);
	if (!route) throw new Error(`workflow ${workflowId} has no address for node ${nodeId}: ${JSON.stringify(routes)}`);
	return route.url;
}

// Creates, activates and addresses a chat workflow.
export async function publishChat(baseURL: string, document: JsonObject): Promise<PublishedChat> {
	const created = await v1(baseURL, 'POST', '/workflows', document, 201);
	await v1(baseURL, 'POST', `/workflows/${created.id}/activate`, {});
	const path = await chatAddress(baseURL, created.id);
	return { workflowId: created.id, url: `${baseURL}${path}`, path };
}

// Saves a new revision and activates it, as the editor's save and Activate do.
export async function republishChat(baseURL: string, workflowId: string, document: JsonObject): Promise<void> {
	await v1(baseURL, 'PUT', `/workflows/${workflowId}`, document);
	await v1(baseURL, 'POST', `/workflows/${workflowId}/activate`, {});
}

export async function createBasicCredential(baseURL: string, user: string, password: string): Promise<string> {
	const created = await v1(
		baseURL,
		'POST',
		'/credentials',
		{ name: `Chat basic auth ${user}`, type: 'httpBasicAuth', fields: { user, password } },
		201
	);
	return created.id as string;
}
