// FEAT-5fhj6p stage 3: emulators of the three third parties the capstone's real
// sides talk to — the Telegram Bot API, an OpenAI-compatible model provider and
// a WAHA server — served from one HTTP server on the runner.
//
// Why emulators exist next to the loopback stubs. The stubs in
// epic-telegram.ts/epic-hermetic.ts answer the calls KilasFlow makes; the
// hermetic suite then forges the inbound delivery itself. The capstone's real
// sides (epic-real.ts) are written against the third parties' public APIs and
// never forge anything: Telegram delivers to the registered webhook, and a WAHA
// session receives a message because the other session sent one. These
// emulators behave like that, so the real-side code runs end to end on every
// scheduled rehearsal with no credentials, and a real run differs only in the
// base URLs and the tunnel. Without them the real sides would be code nobody
// runs until the day a token exists, which is the rot the ticket warns about.
//
// What they emulate, and only that:
// - Telegram: getMe, getWebhookInfo, setWebhook (HTTPS only, as the real API),
//   deleteWebhook, sendMessage, and a user message delivered to the registered
//   webhook with the X-Telegram-Bot-Api-Secret-Token header.
// - Model: /v1/models and /v1/chat/completions, streamed (SSE) and not, with a
//   fixed answer. Bearer auth is required, as a provider would.
// - WAHA: X-Api-Key auth, GET/PUT /api/sessions/{name} (config.webhooks),
//   GET /api/sessions/{name}/me, POST /api/sendText|sendSeen|sendImage, and
//   GET /api/{session}/chats/{chatId}/messages. A sendText addressed to the
//   other session's own id is delivered to that session's webhooks as a
//   `message` event, HMAC-SHA512 over the raw body (X-Webhook-Hmac).
//
// The public HTTPS addresses a real run gets from a tunnel are minted here as
// `https://<label>.emulated.invalid`, and the emulator maps each to the
// loopback port the server under test publishes — the emulator is the only
// party that ever dials such an address, exactly as Telegram and WAHA are the
// only parties that dial a real tunnel.
import { createHmac, randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';

export const EMULATED_BOT_TOKEN = '990077:capstone-emulated-token';
export const EMULATED_CHAT_ID = '424242';
export const EMULATED_MODEL = 'capstone-emulated-model';
export const EMULATED_MODEL_KEY = 'capstone-emulated-model-key';
export const EMULATED_WAHA_KEY = 'capstone-emulated-waha-key';
export const EMULATED_ANSWER = 'Paris is the capital of France.';
export const EMULATED_SESSIONS = ['capstone-a', 'capstone-b'] as const;

export interface EmulatorTunnel {
	/** The HTTPS address the third party is told to deliver to. */
	publicUrl: string;
	/** Where the emulator actually delivers: the server's loopback port. */
	localOrigin: string;
}

export interface WahaMessage {
	id: string;
	from: string;
	to: string;
	body: string;
	fromMe: boolean;
	timestamp: number;
}

export interface WahaSessionState {
	name: string;
	me: string;
	config: { webhooks: Array<Record<string, unknown>> };
}

export interface Deliveries {
	telegram: Array<{ url: string; status: number }>;
	waha: Array<{ session: string; url: string; status: number }>;
}

export interface Emulators {
	port: number;
	/** The origin as seen from the runner. */
	origin: string;
	/** Bot API base for a credential's baseUrl, as seen from a server. */
	telegramBase(from: 'runner' | 'server'): string;
	modelBase(from: 'runner' | 'server'): string;
	wahaBase(from: 'runner' | 'server'): string;
	/** host:port a server's outbound policy must admit. */
	serverEndpoint: string;
	/** Mints a public HTTPS address that maps to a loopback port. */
	tunnel(label: string, hostPort: number): EmulatorTunnel;
	/** A user writes to the bot: delivered to the webhook as Telegram would. */
	userSendsTelegram(text: string): Promise<{ status: number; url: string }>;
	readonly telegram: {
		webhook: { url: string; secret: string; allowedUpdates: string[] };
		sent: Array<{ chatId: string; text: string }>;
		calls: string[];
	};
	readonly waha: { sessions: WahaSessionState[]; messages: WahaMessage[] };
	readonly deliveries: Deliveries;
	close(): Promise<void>;
}

function json(response: ServerResponse, status: number, body: unknown): void {
	response.writeHead(status, { 'content-type': 'application/json' });
	response.end(JSON.stringify(body));
}

function parse(text: string): Record<string, unknown> {
	try {
		const value = text ? (JSON.parse(text) as unknown) : {};
		return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
	} catch {
		return {};
	}
}

// One answer, split the way a provider streams it: a role delta, content
// deltas, a finish chunk and a usage chunk, then [DONE].
function streamAnswer(response: ServerResponse, model: string): void {
	const id = `chatcmpl-${randomBytes(6).toString('hex')}`;
	const created = Math.floor(Date.now() / 1000);
	const chunk = (delta: Record<string, unknown>, finish: string | null) => ({
		id,
		object: 'chat.completion.chunk',
		created,
		model,
		choices: [{ index: 0, delta, finish_reason: finish }]
	});
	response.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
	const frames: unknown[] = [chunk({ role: 'assistant', content: '' }, null)];
	for (const piece of EMULATED_ANSWER.split(/(?<= )/)) frames.push(chunk({ content: piece }, null));
	frames.push(chunk({}, 'stop'));
	frames.push({
		id,
		object: 'chat.completion.chunk',
		created,
		model,
		choices: [],
		usage: { prompt_tokens: 12, completion_tokens: 7, total_tokens: 19 }
	});
	for (const frame of frames) response.write(`data: ${JSON.stringify(frame)}\n\n`);
	response.end('data: [DONE]\n\n');
}

export async function startEmulators(): Promise<Emulators> {
	const tunnels = new Map<string, string>();
	const deliveries: Deliveries = { telegram: [], waha: [] };
	const telegram = {
		webhook: { url: '', secret: '', allowedUpdates: [] as string[] },
		sent: [] as Array<{ chatId: string; text: string }>,
		calls: [] as string[]
	};
	const sessions: WahaSessionState[] = EMULATED_SESSIONS.map((name, index) => ({
		name,
		me: `62811000${index + 1}@c.us`,
		config: { webhooks: [] }
	}));
	const messages: WahaMessage[] = [];
	let telegramMessageId = 100;
	let telegramUpdateId = 50_000;
	let deliveryCounter = 0;

	// The emulator is the only dialer of an `.emulated.invalid` address: it
	// resolves the origin through the tunnel table and keeps path and query.
	function resolveLocal(publicUrl: string): string | null {
		let parsed: URL;
		try {
			parsed = new URL(publicUrl);
		} catch {
			return null;
		}
		const local = tunnels.get(parsed.origin);
		return local ? `${local}${parsed.pathname}${parsed.search}` : null;
	}

	async function deliverWaha(target: WahaSessionState, event: Record<string, unknown>): Promise<void> {
		for (const hook of target.config.webhooks) {
			const url = typeof hook.url === 'string' ? hook.url : '';
			const events = Array.isArray(hook.events) ? (hook.events as unknown[]).map(String) : ['*'];
			if (!events.includes('*') && !events.includes(String(event.event))) continue;
			const local = resolveLocal(url);
			if (!local) {
				deliveries.waha.push({ session: target.name, url, status: 0 });
				continue;
			}
			const raw = JSON.stringify(event);
			const headers: Record<string, string> = {
				'content-type': 'application/json',
				'X-Webhook-Request-Id': `emulated-${(deliveryCounter += 1)}`
			};
			const hmac = hook.hmac as { key?: unknown } | undefined;
			if (hmac && typeof hmac.key === 'string' && hmac.key !== '') {
				headers['X-Webhook-Hmac'] = createHmac('sha512', hmac.key).update(raw, 'utf-8').digest('hex');
				headers['X-Webhook-Hmac-Algorithm'] = 'sha512';
			}
			const status = await fetch(local, { method: 'POST', headers, body: raw }).then(
				(response) => response.status,
				() => 0
			);
			deliveries.waha.push({ session: target.name, url, status });
		}
	}

	function handleTelegram(path: string, body: string, response: ServerResponse): void {
		const rest = path.slice('/bot'.length);
		const slash = rest.lastIndexOf('/');
		const token = slash === -1 ? '' : rest.slice(0, slash);
		const method = slash === -1 ? '' : rest.slice(slash + 1);
		if (token !== EMULATED_BOT_TOKEN) {
			json(response, 401, { ok: false, error_code: 401, description: 'Unauthorized' });
			return;
		}
		telegram.calls.push(method);
		const params = parse(body);
		switch (method) {
			case 'getMe':
				json(response, 200, { ok: true, result: { id: 990077, is_bot: true, first_name: 'Capstone', username: 'capstone_emulated_bot' } });
				return;
			case 'getWebhookInfo':
				json(response, 200, {
					ok: true,
					result: {
						url: telegram.webhook.url,
						has_custom_certificate: false,
						pending_update_count: 0,
						...(telegram.webhook.allowedUpdates.length > 0 ? { allowed_updates: telegram.webhook.allowedUpdates } : {})
					}
				});
				return;
			case 'setWebhook': {
				const url = typeof params.url === 'string' ? params.url : '';
				// The real API's own refusal: HTTPS only.
				if (url !== '' && !url.startsWith('https://')) {
					json(response, 400, { ok: false, error_code: 400, description: 'Bad Request: bad webhook: An HTTPS URL must be provided for webhook' });
					return;
				}
				telegram.webhook = {
					url,
					secret: typeof params.secret_token === 'string' ? params.secret_token : '',
					allowedUpdates: Array.isArray(params.allowed_updates) ? params.allowed_updates.map(String) : []
				};
				json(response, 200, { ok: true, result: true, description: 'Webhook was set' });
				return;
			}
			case 'deleteWebhook':
				telegram.webhook = { url: '', secret: '', allowedUpdates: [] };
				json(response, 200, { ok: true, result: true, description: 'Webhook was deleted' });
				return;
			case 'sendMessage': {
				const chatId = String(params.chat_id ?? '');
				const text = typeof params.text === 'string' ? params.text : '';
				if (chatId !== EMULATED_CHAT_ID) {
					json(response, 400, { ok: false, error_code: 400, description: 'Bad Request: chat not found' });
					return;
				}
				telegram.sent.push({ chatId, text });
				json(response, 200, {
					ok: true,
					result: {
						message_id: (telegramMessageId += 1),
						from: { id: 990077, is_bot: true, first_name: 'Capstone' },
						chat: { id: Number(chatId), type: 'private' },
						date: Math.floor(Date.now() / 1000),
						text
					}
				});
				return;
			}
			default:
				json(response, 404, { ok: false, error_code: 404, description: 'Not Found' });
		}
	}

	function handleModel(path: string, request: IncomingMessage, body: string, response: ServerResponse): void {
		if (request.headers.authorization !== `Bearer ${EMULATED_MODEL_KEY}`) {
			json(response, 401, { error: { message: 'invalid api key', type: 'invalid_request_error' } });
			return;
		}
		if (path === '/v1/models') {
			json(response, 200, { object: 'list', data: [{ id: EMULATED_MODEL, object: 'model', owned_by: 'capstone' }] });
			return;
		}
		if (path === '/v1/chat/completions' && request.method === 'POST') {
			const params = parse(body);
			const model = typeof params.model === 'string' ? params.model : EMULATED_MODEL;
			if (params.stream === true) {
				streamAnswer(response, model);
				return;
			}
			json(response, 200, {
				id: `chatcmpl-${randomBytes(6).toString('hex')}`,
				object: 'chat.completion',
				created: Math.floor(Date.now() / 1000),
				model,
				choices: [{ index: 0, message: { role: 'assistant', content: EMULATED_ANSWER }, finish_reason: 'stop' }],
				usage: { prompt_tokens: 12, completion_tokens: 7, total_tokens: 19 }
			});
			return;
		}
		json(response, 404, { error: { message: `unknown model path ${path}` } });
	}

	async function handleWaha(path: string, request: IncomingMessage, body: string, response: ServerResponse): Promise<void> {
		if (request.headers['x-api-key'] !== EMULATED_WAHA_KEY) {
			json(response, 401, { message: 'Unauthorized', statusCode: 401 });
			return;
		}
		const sessionPath = /^\/api\/sessions\/([^/]+)(\/me)?$/.exec(path);
		if (sessionPath) {
			const session = sessions.find((entry) => entry.name === decodeURIComponent(sessionPath[1]));
			if (!session) {
				json(response, 404, { message: 'Session not found', statusCode: 404 });
				return;
			}
			if (sessionPath[2]) {
				json(response, 200, { id: session.me, pushName: session.name });
				return;
			}
			if (request.method === 'PUT') {
				const next = parse(body);
				const config = (next.config ?? {}) as { webhooks?: unknown };
				session.config = { webhooks: Array.isArray(config.webhooks) ? (config.webhooks as Array<Record<string, unknown>>) : [] };
			}
			json(response, 200, {
				name: session.name,
				status: 'WORKING',
				config: session.config,
				me: { id: session.me, pushName: session.name }
			});
			return;
		}
		const chatMessages = /^\/api\/([^/]+)\/chats\/([^/]+)\/messages$/.exec(path);
		if (chatMessages && request.method === 'GET') {
			const session = sessions.find((entry) => entry.name === decodeURIComponent(chatMessages[1]));
			const chatId = decodeURIComponent(chatMessages[2]);
			if (!session) {
				json(response, 404, { message: 'Session not found', statusCode: 404 });
				return;
			}
			const thread = messages
				.filter(
					(message) =>
						(message.from === session.me && message.to === chatId) || (message.from === chatId && message.to === session.me)
				)
				.map((message) => ({ ...message, fromMe: message.from === session.me }))
				.reverse();
			json(response, 200, thread);
			return;
		}
		if (request.method === 'POST' && ['/api/sendText', '/api/sendSeen', '/api/sendImage'].includes(path)) {
			const params = parse(body);
			const session = sessions.find((entry) => entry.name === params.session);
			if (!session) {
				json(response, 422, { message: `session ${String(params.session)} does not exist`, statusCode: 422 });
				return;
			}
			if (path !== '/api/sendText') {
				json(response, 201, { ok: true });
				return;
			}
			const chatId = String(params.chatId ?? '');
			const text = typeof params.text === 'string' ? params.text : '';
			const message: WahaMessage = {
				id: `true_${chatId}_${randomBytes(6).toString('hex').toUpperCase()}`,
				from: session.me,
				to: chatId,
				body: text,
				fromMe: true,
				timestamp: Math.floor(Date.now() / 1000)
			};
			messages.push(message);
			json(response, 201, { id: message.id, body: text, fromMe: true, to: chatId, timestamp: message.timestamp });
			// The other session receives it, the way WhatsApp would deliver it.
			const recipient = sessions.find((entry) => entry.me === chatId);
			if (recipient) {
				void deliverWaha(recipient, {
					id: `evt_${randomBytes(6).toString('hex')}`,
					timestamp: Date.now(),
					event: 'message',
					session: recipient.name,
					me: { id: recipient.me, pushName: recipient.name },
					payload: {
						id: message.id.replace(/^true_/, 'false_'),
						timestamp: message.timestamp,
						from: session.me,
						fromMe: false,
						to: recipient.me,
						body: text,
						hasMedia: false,
						_data: { notifyName: session.name }
					},
					engine: 'EMULATED',
					environment: { tier: 'CAPSTONE', version: 'emulated' }
				});
			}
			return;
		}
		json(response, 404, { message: `unknown WAHA path ${path}`, statusCode: 404 });
	}

	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const body = Buffer.concat(chunks).toString('utf-8');
			const path = new URL(request.url ?? '/', 'http://emulator').pathname;
			if (path.startsWith('/bot')) return handleTelegram(path, body, response);
			if (path.startsWith('/v1/')) return handleModel(path, request, body, response);
			if (path.startsWith('/api/')) {
				handleWaha(path, request, body, response).catch((error: unknown) =>
					json(response, 500, { message: error instanceof Error ? error.message : String(error) })
				);
				return;
			}
			json(response, 404, { message: `unknown emulator path ${path}` });
		});
	});
	// 0.0.0.0: a server in a container reaches the runner as
	// host.docker.internal, which is not loopback inside its namespace.
	server.listen(0, '0.0.0.0');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('could not start the third-party emulators');
	const port = address.port;
	const origin = `http://127.0.0.1:${port}`;
	const serverOrigin = `http://host.docker.internal:${port}`;
	const pick = (from: 'runner' | 'server'): string => (from === 'runner' ? origin : serverOrigin);

	let closed = false;
	return {
		port,
		origin,
		telegramBase: pick,
		modelBase: (from) => `${pick(from)}/v1`,
		wahaBase: pick,
		serverEndpoint: `host.docker.internal:${port}`,
		tunnel(label: string, hostPort: number): EmulatorTunnel {
			const publicUrl = `https://${label}-${randomBytes(3).toString('hex')}.emulated.invalid`;
			const localOrigin = `http://127.0.0.1:${hostPort}`;
			tunnels.set(publicUrl, localOrigin);
			return { publicUrl, localOrigin };
		},
		async userSendsTelegram(text: string) {
			const url = telegram.webhook.url;
			if (!url) throw new Error('the emulated Telegram has no webhook registered to deliver to');
			if (telegram.webhook.allowedUpdates.length > 0 && !telegram.webhook.allowedUpdates.includes('message')) {
				throw new Error(`the registered webhook does not accept message updates (${telegram.webhook.allowedUpdates.join(',')})`);
			}
			const local = resolveLocal(url);
			if (!local) throw new Error(`the registered webhook ${url} is not an address this emulator can reach`);
			const update = {
				update_id: (telegramUpdateId += 1),
				message: {
					message_id: (telegramMessageId += 1),
					from: { id: 555002, is_bot: false, first_name: 'Capstone' },
					chat: { id: Number(EMULATED_CHAT_ID), type: 'private' },
					date: Math.floor(Date.now() / 1000),
					text
				}
			};
			const headers: Record<string, string> = { 'content-type': 'application/json' };
			if (telegram.webhook.secret) headers['X-Telegram-Bot-Api-Secret-Token'] = telegram.webhook.secret;
			const status = await fetch(local, { method: 'POST', headers, body: JSON.stringify(update) }).then(
				(response) => response.status,
				() => 0
			);
			deliveries.telegram.push({ url, status });
			return { status, url };
		},
		get telegram() {
			return telegram;
		},
		get waha() {
			return { sessions, messages };
		},
		deliveries,
		close: async () => {
			if (closed) return;
			closed = true;
			server.close();
			server.closeAllConnections?.();
			await once(server, 'close').catch(() => undefined);
		}
	};
}
