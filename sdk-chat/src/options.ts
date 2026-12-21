/**
 * Option defaults and validation.
 *
 * The widget is configured from TypeScript, from HTML attributes and from a
 * JSON document the server writes into the hosted page, and only the first of
 * those is type-checked. Every option is therefore read defensively: a value
 * of the wrong type falls back to its default rather than reaching code that
 * assumes the right one. The webhook URL is the exception, because without a
 * valid one there is no chat to show.
 */
import { resolveI18n } from './i18n.js';
import type { ChatEvent, ChatI18n, ChatMode, ChatOptions, ChatStorage, ChatTheme } from './types.js';

/** Options with every default applied. */
export interface ResolvedOptions {
	webhookUrl: string;
	target: Element | string | undefined;
	mode: ChatMode;
	showWelcomeScreen: boolean;
	initialMessages: string[];
	loadPreviousSession: boolean;
	i18n: ChatI18n;
	streaming: boolean;
	allowFileUploads: boolean;
	allowedFilesMimeTypes: string;
	maxFileSizeBytes: number | undefined;
	metadata: Record<string, unknown> | undefined;
	chatSessionKey: string;
	chatInputKey: string;
	headers: Record<string, string>;
	authToken: string | (() => string | Promise<string>) | undefined;
	credentials: RequestCredentials;
	theme: ChatTheme;
	customCss: string;
	storage: ChatStorage;
	showPoweredBy: boolean;
	showErrorDetails: boolean;
	onEvent: ((event: ChatEvent) => void) | undefined;
}

/**
 * Whether a string can be the webhook URL: absolute http(s), or a path on the
 * page's own origin. A root-relative value is resolved against the page the
 * way `fetch` will resolve it, and refused unless it stays on the page's
 * origin: `//host/…`, and `/\host/…` (a backslash reads as a slash in an
 * http(s) URL), read like paths but silently name another host.
 */
export function isValidWebhookUrl(value: unknown): value is string {
	if (typeof value !== 'string') return false;
	const url = value.trim();
	if (/^https?:\/\/[^/\s]/i.test(url)) {
		try {
			new URL(url);
			return true;
		} catch {
			return false;
		}
	}
	if (!url.startsWith('/') || /\s/.test(url)) return false;
	const base = pageBase();
	try {
		return new URL(url, base).origin === new URL(base).origin;
	} catch {
		return false;
	}
}

/**
 * What a root-relative URL resolves against: the page, or, where there is no
 * http(s) page (server rendering, a test runner, an `about:srcdoc` frame), a
 * stand-in origin that only a path can keep.
 */
function pageBase(): string {
	const href = (globalThis as { location?: { href?: unknown } }).location?.href;
	return typeof href === 'string' && /^https?:/i.test(href) ? href : 'http://kilasflow.invalid/';
}

/** Applies the defaults. Throws a TypeError when the webhook URL is unusable. */
export function resolveOptions(options: ChatOptions): ResolvedOptions {
	if (!options || typeof options !== 'object') throw new TypeError('createChat needs an options object with a webhookUrl.');
	if (!isValidWebhookUrl(options.webhookUrl)) {
		throw new TypeError('webhookUrl must be an http(s) URL or a path starting with "/".');
	}
	return {
		webhookUrl: options.webhookUrl.trim(),
		target: isElement(options.target) || typeof options.target === 'string' ? options.target : undefined,
		mode: oneOf(options.mode, ['window', 'fullscreen'], 'window'),
		showWelcomeScreen: bool(options.showWelcomeScreen, false),
		initialMessages: Array.isArray(options.initialMessages)
			? options.initialMessages.filter((message): message is string => typeof message === 'string' && message.trim() !== '')
			: [],
		loadPreviousSession: bool(options.loadPreviousSession, false),
		i18n: resolveI18n(options.i18n),
		streaming: bool(options.streaming, false),
		allowFileUploads: bool(options.allowFileUploads, false),
		allowedFilesMimeTypes: typeof options.allowedFilesMimeTypes === 'string' ? options.allowedFilesMimeTypes : '',
		maxFileSizeBytes:
			typeof options.maxFileSizeBytes === 'number' && Number.isFinite(options.maxFileSizeBytes) && options.maxFileSizeBytes > 0
				? options.maxFileSizeBytes
				: undefined,
		metadata: isPlainObject(options.metadata) ? options.metadata : undefined,
		chatSessionKey: nonEmpty(options.chatSessionKey, 'sessionId'),
		chatInputKey: nonEmpty(options.chatInputKey, 'chatInput'),
		headers: isPlainObject(options.headers) ? stringEntries(options.headers) : {},
		authToken: typeof options.authToken === 'string' || typeof options.authToken === 'function' ? options.authToken : undefined,
		credentials: oneOf(options.credentials, ['omit', 'same-origin', 'include'], 'omit'),
		theme: oneOf(options.theme, ['light', 'dark', 'auto'], 'auto'),
		customCss: typeof options.customCss === 'string' ? options.customCss : '',
		storage: oneOf(options.storage, ['local', 'session', 'memory'], 'local'),
		showPoweredBy: bool(options.showPoweredBy, false),
		showErrorDetails: bool(options.showErrorDetails, false),
		onEvent: typeof options.onEvent === 'function' ? options.onEvent : undefined
	};
}

/**
 * Duck-typed rather than `instanceof Element`, which is false for an element
 * of another frame's document and throws where no DOM exists.
 */
export function isElement(value: unknown): value is Element {
	return typeof value === 'object' && value !== null && (value as Partial<Node>).nodeType === 1;
}

export function bool(value: unknown, fallback: boolean): boolean {
	return typeof value === 'boolean' ? value : fallback;
}

export function oneOf<const T extends string>(value: unknown, allowed: readonly T[], fallback: NoInfer<T>): T {
	return typeof value === 'string' && (allowed as readonly string[]).includes(value) ? (value as T) : fallback;
}

function nonEmpty(value: unknown, fallback: string): string {
	return typeof value === 'string' && value.trim() !== '' ? value.trim() : fallback;
}

export function isPlainObject(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** The string-valued entries of a headers object; anything else is dropped. */
function stringEntries(record: Record<string, unknown>): Record<string, string> {
	const result: Record<string, string> = {};
	for (const [name, value] of Object.entries(record)) if (typeof value === 'string') result[name] = value;
	return result;
}
