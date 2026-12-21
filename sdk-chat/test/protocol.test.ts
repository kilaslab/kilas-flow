import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
	type ChatReply,
	ChatRequestError,
	loadPreviousSession,
	parseHistory,
	replyText,
	sendMessage,
	type SendMessageOptions
} from '../src/protocol.js';
import { jsonResponse, manualStream, ndjson, streamResponse } from './helpers.js';

const URL_ = 'https://kf.example.com/webhook/support';

let fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;

beforeEach(() => {
	fetchMock = vi.fn<typeof fetch>();
	vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

/** The init of the nth fetch call. */
function init(call = 0): RequestInit {
	return fetchMock.mock.calls[call]![1]!;
}

function headersOf(call = 0): Headers {
	return init(call).headers as Headers;
}

function send(options: Partial<SendMessageOptions> = {}, chatInput = 'Hello') {
	return sendMessage({ sessionId: 's-1', chatInput }, { webhookUrl: URL_, ...options });
}

describe('replyText', () => {
	it('prefers a non-empty output, then text, then the compact JSON', () => {
		expect(replyText({ output: 'From output', text: 'From text' })).toBe('From output');
		expect(replyText({ output: '', text: 'From text' })).toBe('From text');
		expect(replyText({ output: 42, other: true })).toBe('{"output":42,"other":true}');
		expect(replyText({})).toBe('{}');
	});

	it('unwraps a one-element array, the shape of a trigger answering with all items', () => {
		expect(replyText([{ output: 'Only item' }])).toBe('Only item');
		expect(replyText([{ output: 'a' }, { output: 'b' }])).toBe('[{"output":"a"},{"output":"b"}]');
	});
});

describe('sendMessage: request', () => {
	it('posts the action, session and text as JSON', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Hi' }));
		await sendMessage({ sessionId: 's-1', chatInput: 'Hello', metadata: { plan: 'pro' } }, { webhookUrl: URL_ });

		expect(fetchMock.mock.calls[0]![0]).toBe(URL_);
		expect(init().method).toBe('POST');
		expect(JSON.parse(init().body as string)).toEqual({ action: 'sendMessage', sessionId: 's-1', chatInput: 'Hello', metadata: { plan: 'pro' } });
		expect(headersOf().get('Content-Type')).toBe('application/json');
		expect(headersOf().get('Accept')).toBe('application/json');
	});

	it('renames the session and input keys', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Hi' }));
		await send({ chatSessionKey: 'conversation', chatInputKey: 'question' });
		expect(JSON.parse(init().body as string)).toEqual({ action: 'sendMessage', conversation: 's-1', question: 'Hello' });
	});

	it('sends no cookies by default and passes the credentials mode it is given', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'Hi' }));
		await send();
		await send({ credentials: 'same-origin' });
		expect(init(0).credentials).toBe('omit');
		expect(init(1).credentials).toBe('same-origin');
	});

	it('merges extra headers and lets the bearer token win over an Authorization header', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Hi' }));
		await send({ headers: { 'X-Tenant': 'acme', Authorization: 'Basic stale' }, authToken: 'tok-1' });
		expect(headersOf().get('X-Tenant')).toBe('acme');
		expect(headersOf().get('Authorization')).toBe('Bearer tok-1');
	});

	it('awaits an authToken function before every request', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'Hi' }));
		let issued = 0;
		const authToken = vi.fn(async () => {
			await new Promise((resolve) => setTimeout(resolve, 1));
			issued += 1;
			return `tok-${issued}`;
		});
		await send({ authToken });
		await send({ authToken });
		expect(authToken).toHaveBeenCalledTimes(2);
		expect(headersOf(0).get('Authorization')).toBe('Bearer tok-1');
		expect(headersOf(1).get('Authorization')).toBe('Bearer tok-2');
	});

	it('sends no Authorization header for an empty token', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Hi' }));
		await send({ authToken: () => '' });
		expect(headersOf().has('Authorization')).toBe(false);
	});

	it('reports an authToken function that throws as an auth failure, without sending', async () => {
		const error = await send({
			authToken: () => {
				throw new Error('signed out');
			}
		}).catch((caught: unknown) => caught);
		expect(error).toBeInstanceOf(ChatRequestError);
		expect((error as ChatRequestError).kind).toBe('auth');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('builds a multipart body with every field and one part per file', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Got them' }));
		const files = [
			new File(['%PDF-1.7'], 'invoice.pdf', { type: 'application/pdf' }),
			new File([new Uint8Array([137, 80, 78, 71])], 'photo.png', { type: 'image/png' })
		];
		await sendMessage(
			{ sessionId: 's-1', chatInput: 'See attached', metadata: { source: 'widget' }, files },
			{ webhookUrl: URL_, headers: { 'content-type': 'application/json' }, chatSessionKey: 'sid' }
		);

		const body = init().body as FormData;
		expect(body).toBeInstanceOf(FormData);
		expect(body.get('action')).toBe('sendMessage');
		expect(body.get('sid')).toBe('s-1');
		expect(body.get('chatInput')).toBe('See attached');
		expect(JSON.parse(body.get('metadata') as string)).toEqual({ source: 'widget' });
		const parts = body.getAll('files') as File[];
		expect(parts.map((file) => [file.name, file.type])).toEqual([
			['invoice.pdf', 'application/pdf'],
			['photo.png', 'image/png']
		]);
		expect(await parts[0]!.text()).toBe('%PDF-1.7');
		// The browser writes the boundary into the type; a copied one would lack it.
		expect(headersOf().has('Content-Type')).toBe(false);
	});

	it('leaves metadata out of a multipart body that has none', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'ok' }));
		await sendMessage({ sessionId: 's', chatInput: '', files: [new File(['x'], 'a.txt', { type: 'text/plain' })] }, { webhookUrl: URL_ });
		expect((init().body as FormData).has('metadata')).toBe(false);
	});
});

describe('sendMessage: whole replies', () => {
	it('reads the output of a JSON reply', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Hi there' }));
		expect(await send()).toEqual({ messages: [{ id: '', text: 'Hi there', done: true }] });
	});

	it('falls back to text, then to the compact JSON', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse({ text: 'From text' }));
		fetchMock.mockResolvedValueOnce(jsonResponse({ result: { ok: true } }));
		expect((await send()).messages[0]!.text).toBe('From text');
		expect((await send()).messages[0]!.text).toBe('{"result":{"ok":true}}');
	});

	it('shows a plain-text reply as it is', async () => {
		fetchMock.mockResolvedValue(new Response('Just text', { headers: { 'Content-Type': 'text/plain; charset=utf-8' } }));
		expect((await send()).messages[0]!.text).toBe('Just text');
	});

	it('treats a JSON null as a reply with no messages, not the text "null"', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse(null));
		fetchMock.mockResolvedValueOnce(jsonResponse([null]));
		expect(await send()).toEqual({ messages: [] });
		expect(await send()).toEqual({ messages: [] });
		expect(replyText(null)).toBe('');
	});

	it('treats an empty body as a reply with no messages', async () => {
		fetchMock.mockResolvedValue(new Response('', { status: 200, headers: { 'Content-Type': 'application/json' } }));
		expect(await send()).toEqual({ messages: [] });
	});

	it('refuses an HTML page as a reply instead of showing its markup', async () => {
		fetchMock.mockResolvedValue(new Response('<html><body>Login</body></html>', { headers: { 'Content-Type': 'text/html' } }));
		const error = (await send().catch((caught: unknown) => caught)) as ChatRequestError;
		expect(error).toBeInstanceOf(ChatRequestError);
		expect(error.kind).toBe('invalid-response');
		expect(error.message).not.toContain('Login');
	});

	it('reports a body that breaks off as a network failure', async () => {
		const body = new ReadableStream<Uint8Array>({
			pull(controller) {
				controller.error(new TypeError('terminated'));
			}
		});
		fetchMock.mockResolvedValue(new Response(body, { headers: { 'Content-Type': 'application/json' } }));
		expect(((await send().catch((caught: unknown) => caught)) as ChatRequestError).kind).toBe('network');
	});

	it('refuses a JSON-typed body that is not JSON', async () => {
		fetchMock.mockResolvedValue(new Response('{oops', { headers: { 'Content-Type': 'application/json' } }));
		expect(((await send().catch((caught: unknown) => caught)) as ChatRequestError).kind).toBe('invalid-response');
	});

	// A trigger set to stream streams whatever the widget asked for; its raw
	// chunks must never show up as the reply's text.
	const chunks = ndjson(
		{ type: 'begin', metadata: { nodeId: '0' } },
		{ type: 'item', content: 'Hel', metadata: { nodeId: '0' } },
		{ type: 'item', content: 'lo', metadata: { nodeId: '0' } },
		{ type: 'end', metadata: { nodeId: '0' } }
	);

	it('reads a stream-typed answer as a stream without streaming, as it arrives', async () => {
		const updates: string[] = [];
		fetchMock.mockResolvedValue(streamResponse([chunks], 'application/x-ndjson'));
		const reply = await send({ onUpdate: (update) => updates.push(update.messages.map((message) => message.text).join()) });
		expect(headersOf().get('Accept')).toBe('application/json');
		expect(reply).toEqual({ messages: [{ id: '0', text: 'Hello', done: true }] });
		expect(updates).toEqual(['Hel', 'Hello', 'Hello']);
	});

	it('reads chunk lines in a JSON-typed answer as a stream without streaming', async () => {
		fetchMock.mockResolvedValue(new Response(`\n${chunks}`, { headers: { 'Content-Type': 'application/json' } }));
		expect(await send()).toEqual({ messages: [{ id: '0', text: 'Hello', done: true }] });

		fetchMock.mockResolvedValue(new Response(ndjson({ type: 'error', content: 'Error in workflow' }), { headers: { 'Content-Type': 'application/json' } }));
		expect(await send()).toEqual({ messages: [], error: { message: 'Error in workflow' } });
	});

	it('still reads a whole reply that only mentions a type as a whole reply', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ type: 'answer', output: 'Not a chunk' }));
		expect(await send()).toEqual({ messages: [{ id: '', text: 'Not a chunk', done: true }] });
	});

	// A whole reply whose `type` happens to be a chunk type is still a whole
	// reply when it has any key a chunk does not have.
	const chunkTyped: [string, unknown, string][] = [
		['an end-typed reply with an output', { type: 'end', output: 'Thanks, bye!' }, 'Thanks, bye!'],
		['an item-typed reply with an output', { type: 'item', output: 'Order shipped' }, 'Order shipped'],
		['an error-typed reply with a message', { type: 'error', message: 'Invalid input' }, '{"type":"error","message":"Invalid input"}']
	];

	it.each(chunkTyped)('reads %s as a whole reply, not as a chunk', async (_name, value, text) => {
		fetchMock.mockResolvedValue(jsonResponse(value));
		expect(await send()).toEqual({ messages: [{ id: '', text, done: true }] });
	});

	it.each(chunkTyped)('reads %s in a stream-typed body as a whole reply without streaming', async (_name, value, text) => {
		fetchMock.mockResolvedValue(streamResponse([ndjson(value)], 'application/x-ndjson'));
		expect(await send()).toEqual({ messages: [{ id: '', text, done: true }] });
	});

	it('reads a chunk-typed reply that has an output as a whole reply when streaming, too', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse({ type: 'end', output: 'Thanks, bye!' }));
		expect(await send({ streaming: true })).toEqual({ messages: [{ id: '', text: 'Thanks, bye!', done: true }] });
		fetchMock.mockResolvedValueOnce(jsonResponse({ type: 'item', text: 'Order shipped' }));
		expect(await send({ streaming: true })).toEqual({ messages: [{ id: '', text: 'Order shipped', done: true }] });
	});

	it('still reads a chunk with a key of its own as a chunk when streaming was asked for', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([ndjson({ type: 'item', content: 'Hi', metadata: { nodeId: '0' }, timestamp: 1 }, { type: 'end', metadata: { nodeId: '0' } })])
		);
		expect(await send({ streaming: true })).toEqual({ messages: [{ id: '0', text: 'Hi', done: true }] });
	});
});

describe('sendMessage: failures', () => {
	it('carries the status and the detail of a problem document', async () => {
		fetchMock.mockResolvedValue(
			jsonResponse({ title: 'Unsupported Media Type', status: 415, detail: 'image/gif is not allowed' }, {
				status: 415,
				headers: { 'Content-Type': 'application/problem+json' }
			})
		);
		const error = (await send().catch((caught: unknown) => caught)) as ChatRequestError;
		expect(error.kind).toBe('http');
		expect(error.status).toBe(415);
		expect(error.detail).toBe('image/gif is not allowed');
	});

	it('reads a message field when there is no detail', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ message: 'Workflow is not active' }, { status: 404 }));
		expect(((await send().catch((caught: unknown) => caught)) as ChatRequestError).detail).toBe('Workflow is not active');
	});

	it('never takes a detail from an HTML error page', async () => {
		fetchMock.mockResolvedValue(new Response('<h1>502 Bad Gateway</h1>', { status: 502, headers: { 'Content-Type': 'text/html' } }));
		const error = (await send().catch((caught: unknown) => caught)) as ChatRequestError;
		expect(error.status).toBe(502);
		expect(error.detail).toBeUndefined();
	});

	it('reports a request that got no answer as a network failure', async () => {
		fetchMock.mockRejectedValue(new TypeError('Failed to fetch'));
		const error = (await send().catch((caught: unknown) => caught)) as ChatRequestError;
		expect(error.kind).toBe('network');
		expect(error.cause).toBeInstanceOf(TypeError);
	});

	it("rejects an aborted request with the signal's reason, not as a failure", async () => {
		const controller = new AbortController();
		// Like a real fetch: an already-aborted signal rejects at once, and a
		// later abort rejects the pending request.
		fetchMock.mockImplementation((_, requestInit) => {
			const signal = requestInit!.signal!;
			if (signal.aborted) return Promise.reject(signal.reason);
			return new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(signal.reason)));
		});
		const pending = send({ signal: controller.signal });
		controller.abort();
		const error = await pending.catch((caught: unknown) => caught);
		expect(error).not.toBeInstanceOf(ChatRequestError);
		expect((error as DOMException).name).toBe('AbortError');
	});
});

describe('sendMessage: streamed replies', () => {
	it('assembles items into one message and asks for a stream', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson(
					{ type: 'begin', metadata: { nodeId: 'agent' } },
					{ type: 'item', content: 'Hel', metadata: { nodeId: 'agent' } },
					{ type: 'item', content: 'lo!', metadata: { nodeId: 'agent' } },
					{ type: 'end', metadata: { nodeId: 'agent' } }
				)
			])
		);
		const reply = await send({ streaming: true });
		expect(reply).toEqual({ messages: [{ id: 'agent', text: 'Hello!', done: true }] });
		expect(headersOf().get('Accept')).toContain('application/x-ndjson');
	});

	it('reports every change through onUpdate as it streams', async () => {
		const updates: ChatReply[] = [];
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson({ type: 'begin', metadata: { nodeId: 'a' } }),
				ndjson({ type: 'item', content: 'One', metadata: { nodeId: 'a' } }),
				ndjson({ type: 'item', content: ' two', metadata: { nodeId: 'a' } }),
				ndjson({ type: 'end', metadata: { nodeId: 'a' } })
			])
		);
		await send({ streaming: true, onUpdate: (reply) => updates.push(reply) });
		expect(updates.map((reply) => reply.messages.map((message) => [message.text, message.done]))).toEqual([
			[['One', false]],
			[['One two', false]],
			[['One two', true]]
		]);
	});

	it('keeps two interleaved nodes as two messages, ordered by first appearance', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson(
					{ type: 'begin', metadata: { nodeId: 'first' } },
					{ type: 'begin', metadata: { nodeId: 'second' } },
					// The second node's text arrives before the first node's.
					{ type: 'item', content: 'B1', metadata: { nodeId: 'second' } },
					{ type: 'item', content: 'A1', metadata: { nodeId: 'first' } },
					{ type: 'item', content: 'B2', metadata: { nodeId: 'second' } },
					{ type: 'item', content: 'A2', metadata: { nodeId: 'first' } },
					{ type: 'end', metadata: { nodeId: 'first' } },
					{ type: 'end', metadata: { nodeId: 'second' } }
				)
			])
		);
		const reply = await send({ streaming: true });
		expect(reply.messages.map((message) => [message.id, message.text])).toEqual([
			['first', 'A1A2'],
			['second', 'B1B2']
		]);
	});

	it('discards what streamed before a reset', async () => {
		const updates: ChatReply[] = [];
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson(
					{ type: 'item', content: 'Draft that will be thrown away', metadata: { nodeId: 'a' } },
					{ type: 'error', content: 'transient', metadata: { nodeId: 'a' } },
					{ type: 'reset' },
					{ type: 'item', content: 'Final answer', metadata: { nodeId: 'a' } },
					{ type: 'end', metadata: { nodeId: 'a' } }
				)
			])
		);
		const reply = await send({ streaming: true, onUpdate: (update) => updates.push(update) });
		expect(reply).toEqual({ messages: [{ id: 'a', text: 'Final answer', done: true }] });
		expect(updates[2]).toEqual({ messages: [] });
	});

	it('ends with the error an error chunk carries, keeping the text before it', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson(
					{ type: 'begin', metadata: { nodeId: 'a' } },
					{ type: 'item', content: 'Partial', metadata: { nodeId: 'a' } },
					{ type: 'error', content: 'Model quota exceeded', metadata: { nodeId: 'a' } }
				)
			])
		);
		expect(await send({ streaming: true })).toEqual({
			messages: [{ id: 'a', text: 'Partial', done: true }],
			error: { message: 'Model quota exceeded' }
		});
	});

	it('skips keep-alives and lines that are not JSON, across split reads', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([
				'\n',
				'{"type":"item","content":"Sel',
				'amat ',
				'pagi","metadata":{"nodeId":"a"}}\nnot json\n\n',
				'{"type":"item","content":" 👋","metadata":{"nodeId":"a"}}'
			])
		);
		expect((await send({ streaming: true })).messages).toEqual([{ id: 'a', text: 'Selamat pagi 👋', done: true }]);
	});

	it('separates the text of a node that streams a second time', async () => {
		fetchMock.mockResolvedValue(
			streamResponse([
				ndjson(
					{ type: 'begin', metadata: { nodeId: 'agent' } },
					{ type: 'item', content: 'Let me check.', metadata: { nodeId: 'agent' } },
					{ type: 'end', metadata: { nodeId: 'agent' } },
					{ type: 'begin', metadata: { nodeId: 'agent' } },
					{ type: 'item', content: 'It is 21°C.', metadata: { nodeId: 'agent' } },
					{ type: 'end', metadata: { nodeId: 'agent' } }
				)
			])
		);
		expect((await send({ streaming: true })).messages[0]!.text).toBe('Let me check.\n\nIt is 21°C.');
	});

	it('reads a plain JSON object answering a streaming request as a whole reply', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Not streamed after all' }));
		expect(await send({ streaming: true })).toEqual({ messages: [{ id: '', text: 'Not streamed after all', done: true }] });
	});

	it('reads a pretty-printed JSON object answering a streaming request', async () => {
		fetchMock.mockResolvedValue(streamResponse(['{\n  "output": "Pretty"\n', '}\n'], 'application/json; charset=utf-8'));
		expect((await send({ streaming: true })).messages[0]!.text).toBe('Pretty');
	});

	it('refuses a stream-typed body that holds no chunk and no JSON', async () => {
		fetchMock.mockResolvedValue(streamResponse(['garbage\nmore garbage\n']));
		expect(((await send({ streaming: true }).catch((caught: unknown) => caught)) as ChatRequestError).kind).toBe('invalid-response');
	});

	it('reports a stream that breaks off as a network failure, after painting what arrived', async () => {
		const updates: ChatReply[] = [];
		let sent = false;
		const body = new ReadableStream<Uint8Array>({
			pull(controller) {
				if (sent) {
					controller.error(new TypeError('network connection was lost'));
					return;
				}
				sent = true;
				controller.enqueue(new TextEncoder().encode(ndjson({ type: 'item', content: 'Half', metadata: { nodeId: 'a' } })));
			}
		});
		fetchMock.mockResolvedValue(streamResponse(body));
		const error = (await send({ streaming: true, onUpdate: (reply) => updates.push(reply) }).catch((caught: unknown) => caught)) as ChatRequestError;
		expect(error).toBeInstanceOf(ChatRequestError);
		expect(error.kind).toBe('network');
		expect(updates.at(-1)?.messages[0]?.text).toBe('Half');
	});

	it('stops reading, and ignores chunks that arrive, once aborted', async () => {
		const body = manualStream();
		const updates: ChatReply[] = [];
		const controller = new AbortController();
		fetchMock.mockResolvedValue(streamResponse(body.stream));
		const pending = send({ streaming: true, signal: controller.signal, onUpdate: (reply) => updates.push(reply) });

		body.push(ndjson({ type: 'item', content: 'Before', metadata: { nodeId: 'a' } }));
		await vi.waitFor(() => expect(updates).toHaveLength(1));
		controller.abort();
		body.push(ndjson({ type: 'item', content: ' after', metadata: { nodeId: 'a' } }));

		const error = await pending.catch((caught: unknown) => caught);
		expect((error as DOMException).name).toBe('AbortError');
		expect(updates).toHaveLength(1);
	});
});

describe('loadPreviousSession', () => {
	it('asks for the session and maps human and AI messages', async () => {
		fetchMock.mockResolvedValue(
			jsonResponse({
				data: [
					{ lc: 1, type: 'constructor', id: ['langchain_core', 'messages', 'HumanMessage'], kwargs: { content: 'Hi' } },
					{ lc: 1, type: 'constructor', id: ['langchain_core', 'messages', 'AIMessage'], kwargs: { content: 'Hello! How can I help?' } }
				]
			})
		);
		const history = await loadPreviousSession('s-9', { webhookUrl: URL_, chatSessionKey: 'sid' });
		expect(JSON.parse(init().body as string)).toEqual({ action: 'loadPreviousSession', sid: 's-9' });
		expect(history).toEqual([
			{ role: 'user', text: 'Hi' },
			{ role: 'bot', text: 'Hello! How can I help?' }
		]);
	});

	it('treats an empty answer as no history', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse({ data: [] }));
		fetchMock.mockResolvedValueOnce(new Response('', { status: 200 }));
		expect(await loadPreviousSession('s', { webhookUrl: URL_ })).toEqual([]);
		expect(await loadPreviousSession('s', { webhookUrl: URL_ })).toEqual([]);
	});
});

describe('parseHistory', () => {
	it('joins the text parts of array content and drops other parts', () => {
		expect(
			parseHistory({
				data: [
					{
						id: ['langchain_core', 'messages', 'HumanMessage'],
						kwargs: {
							content: [
								{ type: 'text', text: 'What is in this picture?' },
								{ type: 'image_url', image_url: { url: 'data:image/png;base64,AAAA' } },
								{ type: 'text', text: 'Be brief.' }
							]
						}
					}
				]
			})
		).toEqual([{ role: 'user', text: 'What is in this picture?\nBe brief.' }]);
	});

	it('skips system and tool messages, tool-call-only AI messages and malformed entries', () => {
		expect(
			parseHistory({
				data: [
					{ id: ['langchain_core', 'messages', 'SystemMessage'], kwargs: { content: 'You are helpful' } },
					{ id: ['langchain_core', 'messages', 'AIMessage'], kwargs: { content: '', tool_calls: [{ name: 'search' }] } },
					{ id: ['langchain_core', 'messages', 'ToolMessage'], kwargs: { content: '{"result":1}' } },
					{ id: 'HumanMessage', kwargs: { content: 'not an array id' } },
					null,
					'text',
					{ id: ['langchain_core', 'messages', 'AIMessage'], kwargs: { content: 'Kept' } }
				]
			})
		).toEqual([{ role: 'bot', text: 'Kept' }]);
	});

	it('reads messages stored under their streaming chunk classes', () => {
		expect(
			parseHistory({
				data: [
					{ id: ['langchain_core', 'messages', 'HumanMessageChunk'], kwargs: { content: 'Question' } },
					{ id: ['langchain_core', 'messages', 'AIMessageChunk'], kwargs: { content: [{ type: 'text', text: 'Answer' }] } },
					{ id: ['langchain_core', 'messages', 'ToolMessageChunk'], kwargs: { content: 'tool output' } }
				]
			})
		).toEqual([
			{ role: 'user', text: 'Question' },
			{ role: 'bot', text: 'Answer' }
		]);
	});

	it('returns nothing for an answer without a data array', () => {
		expect(parseHistory({ data: 'nope' })).toEqual([]);
		expect(parseHistory(null)).toEqual([]);
		expect(parseHistory([1, 2])).toEqual([]);
	});
});
