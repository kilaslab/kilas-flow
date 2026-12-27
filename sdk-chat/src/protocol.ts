/**
 * The Chat Trigger's wire protocol, usable without the widget.
 *
 * Every request is a POST to the trigger's URL with an `action`:
 * `sendMessage` carries the visitor's text (JSON, or multipart when files go
 * with it) and `loadPreviousSession` asks for the stored history of a session.
 * A reply is either one JSON object or, when the trigger streams, a body of
 * newline-delimited JSON chunks; see {@link sendMessage}.
 */
import { parseLine, readLines } from './ndjson.js';
import type { ChatConnectionOptions } from './types.js';

export { readNdjsonStream } from './ndjson.js';

/** Request options shared by both helpers. */
export interface ChatRequestOptions extends ChatConnectionOptions {
	/** Aborts the request, and a streamed reply mid-way. */
	signal?: AbortSignal;
}

/** One message the visitor sends. */
export interface SendMessageInput {
	sessionId: string;
	/** The text. May be empty when files carry the message. */
	chatInput: string;
	/** Sent as `metadata`, as JSON (or as a JSON string field in multipart). */
	metadata?: Record<string, unknown>;
	/** Sent as `multipart/form-data`, one part named `files` per file. */
	files?: readonly File[];
}

/** Options of {@link sendMessage}. */
export interface SendMessageOptions extends ChatRequestOptions {
	/**
	 * Asks for a streamed reply. This sets the request's `Accept` header to
	 * prefer newline-delimited JSON and nothing more: the response decides how
	 * it is read. A stream is read as a stream with or without this, and one
	 * JSON object as a whole reply either way. The one other difference is how
	 * readily a line counts as a stream chunk: with this set, any object whose
	 * `type` is a chunk type does unless it has an `output` or `text`; without
	 * it, only an object with no keys but `type`, `content` and `metadata`. So
	 * an ordinary reply that happens to carry a `type`
	 * (`{"type":"end","output":"Bye"}`) keeps its text.
	 */
	streaming?: boolean;
	/**
	 * Called with the reply so far after every streamed change. Not called
	 * for a reply that arrives whole.
	 */
	onUpdate?: (reply: ChatReply) => void;
}

/**
 * One bubble of a reply. A streamed reply has one per node that streamed
 * text, in the order they first appeared; a whole reply has one.
 */
export interface ChatReplyMessage {
	/** The streaming node's id; empty for a reply that arrived whole. */
	id: string;
	text: string;
	/** The node has sent its `end` chunk, or the reply arrived whole. */
	done: boolean;
}

/** What {@link sendMessage} resolves with. */
export interface ChatReply {
	/** The reply's messages that have text, in order. May be empty. */
	messages: ChatReplyMessage[];
	/** Set when the stream sent an `error` chunk; `message` is its content. */
	error?: { message: string };
}

/** One entry of a session's history. */
export interface ChatHistoryMessage {
	role: 'user' | 'bot';
	text: string;
}

/**
 * A request that failed before a reply could be read. `kind` says why:
 * `http` is a non-2xx answer (see `status` and the server's `detail` and `code`),
 * `network` is a request that never got an answer, `auth` is an `authToken`
 * function that threw, and `invalid-response` is a 2xx answer in a format the
 * protocol does not have. An aborted request rejects with the signal's own
 * reason instead, so a caller can tell "cancelled" from "failed".
 */
export class ChatRequestError extends Error {
	readonly kind: 'http' | 'network' | 'auth' | 'invalid-response';
	readonly status: number | undefined;
	readonly detail: string | undefined;
	/** The server's name for the failure, such as `rate_limited`, when it sent one. */
	readonly code: string | undefined;

	constructor(
		kind: ChatRequestError['kind'],
		message: string,
		init: { status?: number; detail?: string; code?: string; cause?: unknown } = {}
	) {
		super(message, init.cause === undefined ? undefined : { cause: init.cause });
		this.name = 'ChatRequestError';
		this.kind = kind;
		this.status = init.status;
		this.detail = init.detail;
		this.code = init.code;
	}
}

/**
 * Sends one message and reads the reply.
 *
 * A whole reply is a JSON object whose text is `output` when that is a
 * non-empty string, else `text`, else the object itself as compact JSON. A
 * streamed reply is read chunk by chunk (`begin`, `item`, `end`, `error`,
 * `reset`); a trigger that answers a streaming request with one plain JSON
 * object is read as a whole reply instead. What the trigger sent decides, not
 * what was asked for: a stream-typed answer to a request without `streaming`
 * is read as it streams, and a body whose first line is a chunk is read as
 * chunks whatever its type says, so a trigger set to stream never shows its
 * raw chunks to a widget that did not ask for them. Without `streaming`, a
 * line is only a chunk when it has a chunk's shape and nothing else (see
 * {@link SendMessageOptions.streaming}), so a whole reply such as
 * `{"type":"item","output":"Order shipped"}` is read as the reply it is.
 *
 * Rejects with {@link ChatRequestError} on failure, and with the signal's
 * reason when aborted.
 */
export async function sendMessage(input: SendMessageInput, options: SendMessageOptions): Promise<ChatReply> {
	const sessionKey = options.chatSessionKey || 'sessionId';
	const inputKey = options.chatInputKey || 'chatInput';
	const files = input.files ?? [];
	const headers = await requestHeaders(options, options.streaming ? STREAM_ACCEPT : JSON_ACCEPT);

	let body: BodyInit;
	if (files.length > 0) {
		const form = new FormData();
		form.append('action', 'sendMessage');
		form.append(sessionKey, input.sessionId);
		form.append(inputKey, input.chatInput);
		if (input.metadata !== undefined) form.append('metadata', JSON.stringify(input.metadata));
		for (const file of files) form.append('files', file, file.name);
		// The browser writes the multipart boundary into Content-Type itself; a
		// type copied from `headers` would carry no boundary and break the body.
		headers.delete('Content-Type');
		body = form;
	} else {
		const payload: Record<string, unknown> = { action: 'sendMessage', [sessionKey]: input.sessionId, [inputKey]: input.chatInput };
		if (input.metadata !== undefined) payload.metadata = input.metadata;
		headers.set('Content-Type', 'application/json');
		body = JSON.stringify(payload);
	}

	const response = await post(options, headers, body);
	const media = mediaType(response);
	if (response.body && (options.streaming || isStreamMedia(media))) return readStreamedReply(response, options);
	const text = await readText(response, options.signal);
	const strict = !options.streaming;
	if (media !== 'text/html' && isChunk(parseLine(firstLine(text)), strict)) return chunkedReply(text, strict);
	return wholeReply(text, media);
}

/**
 * Fetches the stored history of a session, oldest first. Entries that are
 * neither the visitor's nor a reply (system and tool messages) and entries
 * without text are left out; an unknown session is an empty list.
 */
export async function loadPreviousSession(sessionId: string, options: ChatRequestOptions): Promise<ChatHistoryMessage[]> {
	const sessionKey = options.chatSessionKey || 'sessionId';
	const headers = await requestHeaders(options, JSON_ACCEPT);
	headers.set('Content-Type', 'application/json');
	const response = await post(options, headers, JSON.stringify({ action: 'loadPreviousSession', [sessionKey]: sessionId }));
	const text = await readText(response, options.signal);
	if (text.trim() === '') return [];
	let value: unknown;
	try {
		value = JSON.parse(text);
	} catch (error) {
		throw new ChatRequestError('invalid-response', 'The history is not JSON.', { cause: error });
	}
	return parseHistory(value);
}

/**
 * Reads a history answer: `{ data: [...] }` of LangChain's serialized
 * messages. The last element of `id` names the class; `kwargs.content` is the
 * text, or an array of content parts whose text parts are joined.
 */
export function parseHistory(value: unknown): ChatHistoryMessage[] {
	const data = isRecord(value) ? value.data : undefined;
	if (!Array.isArray(data)) return [];
	const messages: ChatHistoryMessage[] = [];
	for (const entry of data) {
		if (!isRecord(entry) || !Array.isArray(entry.id)) continue;
		const className = entry.id[entry.id.length - 1];
		// A message saved while it streamed is stored under its chunk class.
		const role =
			className === 'HumanMessage' || className === 'HumanMessageChunk'
				? 'user'
				: className === 'AIMessage' || className === 'AIMessageChunk'
					? 'bot'
					: null;
		if (!role) continue;
		const text = contentText(isRecord(entry.kwargs) ? entry.kwargs.content : undefined);
		// An AI message that only called a tool has empty content: there is
		// nothing to show for it.
		if (text.trim() === '') continue;
		messages.push({ role, text });
	}
	return messages;
}

/**
 * The text of a LangChain message content. Parts are separate blocks of the
 * same message, so they are joined with a line break rather than run together.
 */
function contentText(content: unknown): string {
	if (typeof content === 'string') return content;
	if (!Array.isArray(content)) return '';
	return content
		.filter((part): part is { type: 'text'; text: string } => isRecord(part) && part.type === 'text' && typeof part.text === 'string')
		.map((part) => part.text)
		.join('\n');
}

/**
 * The text a whole reply shows. A one-element array is unwrapped, because a
 * trigger configured to answer with every item sends its single item that way.
 * `null`, and an object whose `output` or `text` is there but empty, read as
 * no text at all.
 */
export function replyText(value: unknown): string {
	const reply = Array.isArray(value) && value.length === 1 ? value[0] : value;
	// `null` is JSON's word for nothing, not a reply that reads "null".
	if (reply === null || reply === undefined) return '';
	if (isRecord(reply)) {
		if (typeof reply.output === 'string' && reply.output !== '') return reply.output;
		if (typeof reply.text === 'string' && reply.text !== '') return reply.text;
		// A reply field that is there but empty is an empty reply, not data.
		if (typeof reply.output === 'string' || typeof reply.text === 'string') return '';
	}
	if (typeof reply === 'string') return reply;
	return JSON.stringify(reply) ?? '';
}

const JSON_ACCEPT = 'application/json';
const STREAM_ACCEPT = 'application/x-ndjson, application/json;q=0.9';

/** The headers of one request: the host's, then the bearer token, which wins. */
async function requestHeaders(options: ChatRequestOptions, accept: string): Promise<Headers> {
	const headers = new Headers(options.headers);
	headers.set('Accept', accept);
	let token: string | undefined;
	try {
		token = typeof options.authToken === 'function' ? await options.authToken() : options.authToken;
	} catch (error) {
		throw new ChatRequestError('auth', 'The authToken function threw.', { cause: error });
	}
	if (typeof token === 'string' && token !== '') headers.set('Authorization', `Bearer ${token}`);
	return headers;
}

/** POSTs and returns a 2xx response; anything else becomes a ChatRequestError. */
async function post(options: ChatRequestOptions, headers: Headers, body: BodyInit): Promise<Response> {
	let response: Response;
	try {
		response = await fetch(options.webhookUrl, {
			method: 'POST',
			headers,
			body,
			credentials: options.credentials ?? 'omit',
			signal: options.signal
		});
	} catch (error) {
		if (options.signal?.aborted) throw options.signal.reason;
		throw new ChatRequestError('network', 'The chat request failed.', { cause: error });
	}
	if (!response.ok) {
		throw new ChatRequestError('http', `The chat answered ${response.status}.`, {
			status: response.status,
			...(await problemOf(response))
		});
	}
	return response;
}

/**
 * The explanation a failed answer carries, when it is JSON with a `detail`
 * (a problem document) or a `message`, and its `code`. Anything else — an HTML error page
 * from a proxy above all — yields nothing, so it can never reach the screen.
 */
async function problemOf(response: Response): Promise<{ detail?: string; code?: string }> {
	if (!isJsonMedia(mediaType(response))) return {};
	try {
		const value: unknown = await response.json();
		if (!isRecord(value)) return {};
		const code = typeof value.code === 'string' ? { code: value.code } : {};
		if (typeof value.detail === 'string' && value.detail.trim() !== '') return { detail: value.detail, ...code };
		if (typeof value.message === 'string' && value.message.trim() !== '') return { detail: value.message, ...code };
		return code;
	} catch {
		// A body that says it is JSON and is not: no detail to show.
	}
	return {};
}

/** A body read in one piece; a connection that drops mid-body is a network failure. */
async function readText(response: Response, signal: AbortSignal | undefined): Promise<string> {
	try {
		return await response.text();
	} catch (error) {
		throw bodyError(error, signal);
	}
}

/**
 * What a failure while reading a body is: the caller's abort, a failure this
 * module raised itself, or the connection dropping before the body ended.
 */
function bodyError(error: unknown, signal: AbortSignal | undefined): unknown {
	if (signal?.aborted) return signal.reason;
	if (error instanceof ChatRequestError) return error;
	return new ChatRequestError('network', 'The connection ended before the reply did.', { cause: error });
}

/** A reply that arrived in one piece. */
function wholeReply(text: string, media: string): ChatReply {
	if (text.trim() === '') return { messages: [] };
	if (isJsonMedia(media) || media === '') {
		try {
			return single(replyText(JSON.parse(text)));
		} catch (error) {
			if (media !== '') throw new ChatRequestError('invalid-response', 'The reply is not valid JSON.', { cause: error });
		}
	}
	// A Respond to Webhook node may answer with plain text, which reads as
	// it is. HTML or anything else is not a chat reply and is never shown.
	if (media === 'text/plain' || media === '') return single(text);
	throw new ChatRequestError('invalid-response', `The reply's type ${media} is not one the chat reads.`);
}

function single(text: string): ChatReply {
	return text === '' ? { messages: [] } : { messages: [{ id: '', text, done: true }] };
}

const CHUNK_TYPES: ReadonlySet<string> = new Set(['begin', 'item', 'end', 'error', 'reset']);
/** Every key a stream chunk has. */
const CHUNK_KEYS: ReadonlySet<string> = new Set(['type', 'content', 'metadata']);

type StreamChunk = { type: string; content?: unknown; metadata?: unknown };

/**
 * Whether a parsed line is a stream chunk: an object whose `type` is a chunk
 * type. A whole reply may well carry a `type` of its own beside its `output`
 * or `text`, and read as a chunk its text would be lost, so an object with an
 * `output` or `text` is never a chunk. `strict`, for a reply nobody asked to
 * stream, goes further: the object may have no key a chunk does not have.
 */
function isChunk(value: unknown, strict: boolean): value is StreamChunk {
	if (!isRecord(value) || typeof value.type !== 'string' || !CHUNK_TYPES.has(value.type)) return false;
	if (strict) return Object.keys(value).every((key) => CHUNK_KEYS.has(key));
	return !('output' in value) && !('text' in value);
}

/**
 * A streamed reply, assembled as it arrives.
 *
 * The body is read line by line whatever its Content-Type says, because the
 * only reliable sign of a stream is its chunks. Until the first chunk the raw
 * text is kept, so a trigger that answered with one JSON object after all —
 * on one line or pretty-printed over many — is read as a whole reply when the
 * body ends without a single chunk in it.
 */
async function readStreamedReply(response: Response, options: SendMessageOptions): Promise<ChatReply> {
	const media = mediaType(response);
	if (media === 'text/html') throw new ChatRequestError('invalid-response', 'The reply is an HTML page.');
	const assembly = new ReplyAssembly();
	const strict = !options.streaming;
	let raw = '';
	let sawChunk = false;
	try {
		for await (const line of readLines(response.body!)) {
			// A reply the caller has given up on must not paint into a
			// conversation that has moved on; stopping here also cancels the body.
			if (options.signal?.aborted) throw options.signal.reason;
			const value = parseLine(line);
			if (!isChunk(value, strict)) {
				if (!sawChunk) raw += `${line}\n`;
				continue;
			}
			sawChunk = true;
			raw = '';
			if (assembly.apply(value)) options.onUpdate?.(assembly.snapshot());
		}
	} catch (error) {
		throw bodyError(error, options.signal);
	}
	if (options.signal?.aborted) throw options.signal.reason;
	// A body labelled as a stream that held no chunk is still JSON-shaped, so
	// it is read as JSON: its lines were not chunks, and they are not prose.
	if (!sawChunk) return wholeReply(raw, isStreamMedia(media) ? 'application/json' : media);
	assembly.finish();
	return assembly.snapshot();
}

/** The first line of a body that holds anything but blank lines, or ''. */
function firstLine(text: string): string {
	for (const line of text.split('\n', 64)) if (line.trim() !== '') return line;
	return '';
}

/** A body of chunks that arrived in one piece (a stream sent as plain JSON). */
function chunkedReply(text: string, strict: boolean): ChatReply {
	const assembly = new ReplyAssembly();
	for (const line of text.split('\n')) {
		const value = parseLine(line);
		if (isChunk(value, strict)) assembly.apply(value);
	}
	assembly.finish();
	return assembly.snapshot();
}

/**
 * The state of one streamed reply. Each distinct `metadata.nodeId` is its own
 * message, ordered by when that node was first seen, so two nodes streaming
 * interleaved still come out as two coherent bubbles.
 */
class ReplyAssembly {
	private readonly messages = new Map<string, ChatReplyMessage>();
	/** Nodes that began again after ending, whose next text starts a new paragraph. */
	private readonly resumed = new Set<string>();
	private error: { message: string } | undefined;

	/** Applies one chunk; returns whether the visible reply changed. */
	apply(chunk: StreamChunk): boolean {
		const id = isRecord(chunk.metadata) && typeof chunk.metadata.nodeId === 'string' ? chunk.metadata.nodeId : '';
		switch (chunk.type) {
			case 'begin': {
				// A node streams more than once when it runs more than once, an
				// agent thinking aloud before a tool call and answering after it.
				// Both stay in its one bubble, as separate paragraphs.
				const message = this.message(id);
				if (message.done && message.text !== '') this.resumed.add(id);
				message.done = false;
				return false;
			}
			case 'item': {
				if (typeof chunk.content !== 'string' || chunk.content === '') return false;
				const message = this.message(id);
				if (this.resumed.delete(id)) message.text += '\n\n';
				message.text += chunk.content;
				return true;
			}
			case 'end': {
				const message = this.messages.get(id);
				if (!message || message.done) return false;
				message.done = true;
				return message.text !== '';
			}
			case 'error':
				this.error = { message: typeof chunk.content === 'string' ? chunk.content : '' };
				return true;
			case 'reset':
				// The run restarted from the top: what streamed so far belongs to an
				// attempt that no longer counts, error included.
				this.messages.clear();
				this.resumed.clear();
				this.error = undefined;
				return true;
			default:
				return false;
		}
	}

	/** The body ended: whatever is still open is as complete as it will get. */
	finish(): void {
		for (const message of this.messages.values()) message.done = true;
	}

	snapshot(): ChatReply {
		const messages = [...this.messages.values()].filter((message) => message.text !== '').map((message) => ({ ...message }));
		return this.error ? { messages, error: { ...this.error } } : { messages };
	}

	private message(id: string): ChatReplyMessage {
		let message = this.messages.get(id);
		if (!message) {
			message = { id, text: '', done: false };
			this.messages.set(id, message);
		}
		return message;
	}
}

/** The media type of a response, lowercased and without parameters. */
function mediaType(response: Response): string {
	return (response.headers.get('Content-Type') ?? '').split(';')[0]!.trim().toLowerCase();
}

function isJsonMedia(media: string): boolean {
	return media === 'application/json' || media.endsWith('+json');
}

function isStreamMedia(media: string): boolean {
	return media === 'application/x-ndjson' || media === 'application/jsonl' || media === 'application/json-seq';
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}
