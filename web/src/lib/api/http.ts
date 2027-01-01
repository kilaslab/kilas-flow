import * as m from '#lib/paraglide/messages.js';
import { fetchEventSource } from './sse';

/**
 * The only HTTP transport used by generated API clients.
 *
 * KilasFlow is intentionally same-origin in development, production, and
 * embeds. Rejecting an absolute URL keeps generated clients from silently
 * bypassing that boundary.
 */

export interface ProblemDetail {
	title: string;
	status: number;
	detail?: string;
	instance?: string;
	errors?: Array<{ message: string; location?: string; value?: unknown }>;
}

export class ApiError extends Error {
	readonly status: number;
	readonly problem: ProblemDetail | undefined;

	constructor(status: number, message: string, problem?: ProblemDetail) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
		this.problem = problem;
	}
}

/**
 * No answer at all: the server is away, or the connection is. The browser's
 * own words for it ("Failed to fetch") say nothing to the person reading them.
 */
export class ServerUnreachableError extends Error {
	constructor(cause: unknown) {
		super(m.common_server_unreachable(), { cause });
		this.name = 'ServerUnreachableError';
	}
}

/** fetch rejects with a TypeError when no answer came; an abort is a DOMException and passes through. */
async function answered(request: Promise<Response>): Promise<Response> {
	try {
		return await request;
	} catch (error) {
		throw error instanceof TypeError ? new ServerUnreachableError(error) : error;
	}
}

/**
 * Orval detects this named mutator export and applies it as the generated
 * TanStack Query error type. HTTP failures always throw ApiError rather than
 * a success/error response body from the OpenAPI schema.
 */
export type ErrorType<_ResponseError = unknown> = ApiError;

export interface ApiFetchOptions extends Omit<RequestInit, 'body'> {
	body?: unknown;
}

let embedToken: string | null = null;
let embedParent: string | null = null;

/**
 * Called when an API request is refused with 401 while an embed token is
 * attached — the token has expired or been revoked, and no retry with it can
 * succeed.
 *
 * An embedded surface registers this to tell its host (`kilasflow:unauthorized`),
 * which is the only party that can mint a fresh session. The newest one is
 * called: a trace opened over the run list speaks for the frame, and the list
 * does again once it is closed.
 */
const embedUnauthorizedListeners: (() => void)[] = [];

/** Returns what takes the listener away again. */
export function onEmbedUnauthorized(listener: () => void): () => void {
	embedUnauthorizedListeners.push(listener);
	return () => {
		const at = embedUnauthorizedListeners.indexOf(listener);
		if (at >= 0) embedUnauthorizedListeners.splice(at, 1);
	};
}

/**
 * What says that a session ended on a page that has something to lose: an edit
 * not saved yet, or the form whose request was refused. Leaving for the sign-in
 * page would drop it, so the page stays and offers the sign-in beside it.
 */
let signedOutListener: (() => void) | null = null;
let heldPages = 0;

export function setSignedOutListener(listener: (() => void) | null): void {
	signedOutListener = listener;
}

/** Keeps this page open while it holds unsaved edits. Returns what lets it go again. */
export function holdPage(): () => void {
	heldPages += 1;
	let held = true;
	return () => {
		if (held) heldPages -= 1;
		held = false;
	};
}

/**
 * Sets the embed token attached to every subsequent API request, and the
 * origin of the host page it was handed over by.
 *
 * The embedded editor calls this once the host's postMessage handshake has
 * completed; the internal dashboard never calls it, so its requests are
 * unaffected.
 *
 * The parent rides along as X-KilasFlow-Embed-Parent. The frame is served by
 * KilasFlow, so its writes carry KilasFlow's origin rather than the host's,
 * and the server admits that origin only for the host the token was minted
 * for. The frame alone knows which host that is, from the browser-verified
 * `event.origin` of the session message, so the two are set and cleared
 * together.
 */
export function setEmbedToken(token: string | null, parent: string | null = null): void {
	embedToken = token;
	embedParent = token ? parent : null;
}

function currentEmbedToken(): string | null {
	return embedToken;
}

/** Attaches the embed session's headers, unless the caller named a token itself. */
function attachEmbedHeaders(headers: Headers): void {
	const token = currentEmbedToken();
	if (!token || headers.has('X-KilasFlow-Embed')) return;
	headers.set('X-KilasFlow-Embed', token);
	if (embedParent) headers.set('X-KilasFlow-Embed-Parent', embedParent);
}

/**
 * Opens a same-origin event stream with the embed session's headers, or
 * returns null outside an embed so callers can use a plain `EventSource`
 * (which carries the dashboard's cookie by itself).
 */
export function embedEventSource(url: string): ReturnType<typeof fetchEventSource> | null {
	if (!currentEmbedToken()) return null;
	assertSameOriginPath(url);
	const headers = new Headers();
	attachEmbedHeaders(headers);
	return fetchEventSource(url, headers);
}

/**
 * Performs a same-origin API request and returns Orval's standard response
 * envelope. Generated operation types therefore retain status and headers,
 * while non-success responses still become a rich ApiError.
 */
export async function apiFetch<T>(url: string, options: ApiFetchOptions = {}): Promise<T> {
	assertSameOriginPath(url);

	const { body, headers, ...init } = options;
	const jsonBody = body !== undefined && !isBodyInit(body);
	const requestHeaders = new Headers(headers);
	requestHeaders.set('Accept', requestHeaders.get('Accept') ?? 'application/json');
	// An embedded editor has no session cookie, so its token rides on every
	// request. Attaching it here rather than at each call site means a
	// generated client cannot accidentally omit it.
	attachEmbedHeaders(requestHeaders);

	if (jsonBody && !requestHeaders.has('Content-Type')) {
		requestHeaders.set('Content-Type', 'application/json');
	}
	// Tells a change asked for here from one another site's page sends. The
	// server only needs it over plain HTTP, where the browser does not say.
	if ((init.method ?? 'GET').toUpperCase() !== 'GET') requestHeaders.set('X-KilasFlow-Dashboard', '1');

	const response = await answered(
		fetch(url, {
			...init,
			headers: requestHeaders,
			...(body === undefined ? {} : { body: jsonBody ? JSON.stringify(body) : body })
		})
	);

	// Auth-enabled deployments answer 401 to every unauthenticated call.
	// The SPA owns a sign-in route, so a 401 redirects there with the
	// current location as `next` and the existing error block still throws. A
	// page with something to lose stays instead (setSignedOutListener).
	// Skipped for auth calls themselves, the login and setup pages, embeds (which tell
	// the host the token is dead instead of navigating the iframe), and
	// while an embed token is attached — approved shape per WebEditorCore.
	if (response.status === 401 && currentEmbedToken()) {
		// A 401 on the frame's own identity is not a navigation problem: the
		// host is the only party that can mint a replacement session, so the
		// listener says so and the error still throws below.
		embedUnauthorizedListeners.at(-1)?.();
	}
	if (response.status === 401 && typeof window !== 'undefined' && !currentEmbedToken()) {
		const pathname = window.location.pathname;
		const onLoginPage = ['/login', '/setup'].some((page) => pathname === page || pathname.startsWith(`${page}/`));
		const isEmbed = pathname.startsWith('/embed/');
		const isAuthCall = url.includes('/auth/');
		if (!isAuthCall && !onLoginPage && !isEmbed) {
			const losesWork = heldPages > 0 || (init.method ?? 'GET').toUpperCase() !== 'GET';
			if (losesWork && signedOutListener) signedOutListener();
			else window.location.assign(`/login?next=${encodeURIComponent(pathname + window.location.search)}`);
		}
	}

	if (!response.ok) {
		const problem = await readProblem(response);
		throw new ApiError(response.status, problem?.detail ?? problem?.title ?? response.statusText, problem);
	}

	if (response.status === 204) {
		return { data: undefined, status: response.status, headers: response.headers } as T;
	}

	return { data: await response.json(), status: response.status, headers: response.headers } as T;
}

/**
 * Downloads a non-JSON response as a Blob. `apiFetch` calls
 * `response.json()` on every non-204 answer, so a `text/csv` download
 * through it throws a parse error instead of yielding bytes — this helper
 * exists for that one case. The embed token rides along exactly as in
 * `apiFetch`, so an embedded editor downloads through the same identity.
 */
export interface ApiDownloadResult {
	data: Blob;
	status: number;
	headers: Headers;
}

export async function apiDownload(url: string, headers?: HeadersInit, signal?: AbortSignal): Promise<ApiDownloadResult> {
	assertSameOriginPath(url);

	const requestHeaders = new Headers(headers);
	requestHeaders.set('Accept', requestHeaders.get('Accept') ?? 'text/csv');
	attachEmbedHeaders(requestHeaders);

	const response = await answered(fetch(url, { headers: requestHeaders, signal }));

	if (response.status === 401 && currentEmbedToken()) embedUnauthorizedListeners.at(-1)?.();
	if (!response.ok) {
		const problem = await readProblem(response);
		throw new ApiError(response.status, problem?.detail ?? problem?.title ?? response.statusText, problem);
	}

	return { data: await response.blob(), status: response.status, headers: response.headers };
}

function assertSameOriginPath(url: string): void {
	if (!url.startsWith('/') || url.startsWith('//') || url.includes('\\')) {
		throw new TypeError('KilasFlow API URLs must be same-origin paths');
	}
}

function isBodyInit(value: unknown): value is BodyInit {
	return (
		typeof value === 'string' ||
		value instanceof Blob ||
		value instanceof FormData ||
		value instanceof URLSearchParams ||
		value instanceof ArrayBuffer ||
		ArrayBuffer.isView(value) ||
		value instanceof ReadableStream
	);
}

async function readProblem(response: Response): Promise<ProblemDetail | undefined> {
	try {
		return (await response.json()) as ProblemDetail;
	} catch {
		return undefined;
	}
}

/**
 * The one sentence a failed request is allowed to show a user.
 *
 * It lives beside ApiError because every caller already imports ApiError to
 * recognise one, and because seven page-local copies had produced two
 * spellings of the same failure: a 404 read as "Not found" in the workflow
 * editor and "404 — Not found" on the list that links to it. Whether the
 * status is shown is a product decision, and a product decision cannot be
 * held in seven places.
 *
 * It does not show the status (FEAT-tjcr13). "422 — …" in front of a sentence
 * about a form field told the person filling the form in nothing they could
 * act on, and read as a fault in the product rather than a rule they had
 * missed. The server's sentence is the message; the status stays on ApiError
 * for the code that branches on it, and in the network log for a bug report.
 *
 * The fallback sentence covers a rejection that is not an Error at all — a
 * thrown string, a rejected promise carrying a response object. Rendering
 * String(error) there is how "[object Object]" reaches a user. It also covers
 * an API failure whose body was not a problem document and whose status line
 * was empty, which HTTP/2 always is. And it covers a mistake in the app
 * itself: "Cannot read properties of undefined" is for the console, not for
 * the person whose list did not load.
 */
export function message(error: unknown): string {
	if (error instanceof TypeError || error instanceof ReferenceError || error instanceof RangeError || error instanceof SyntaxError) {
		console.error(error);
		return m.common_request_failed();
	}
	if (error instanceof Error && error.message.trim()) return error.message;
	return m.common_request_failed();
}

/**
 * The status a failed request was answered with, or null when it got no
 * answer (the network failed, or the rejection was not a request at all).
 *
 * For a component that acts differently on a status, such as hiding what a
 * 403 says the caller may not use; wording the failure is still message()'s.
 */
export function errorStatus(error: unknown): number | null {
	return error instanceof ApiError ? error.status : null;
}

/**
 * The refusals of a failed request that name a body field, keyed by that
 * field's path: `cron`, `name`, `columns[1].name`.
 *
 * The server locates a refusal the same way whether its schema validator or a
 * handler raised it — `errors[].location` is `body.` and the field's path — so
 * a form reads both through here and puts each sentence under its own input.
 * Only the first refusal of a field is kept: a field shows one error, and the
 * server lists the one that stopped it first.
 *
 * Refusals about something other than a body field (a query parameter, the
 * body as a whole, another resource) are left out; they belong to the form's
 * own alert, worded by message().
 */
export function fieldErrors(error: unknown): Record<string, string> {
	const fields: Record<string, string> = {};
	if (!(error instanceof ApiError)) return fields;
	for (const issue of error.problem?.errors ?? []) {
		const field = issue.location?.startsWith('body.') ? issue.location.slice('body.'.length) : '';
		if (field && issue.message && !(field in fields)) fields[field] = issue.message;
	}
	return fields;
}
