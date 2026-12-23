/**
 * The hosted chat page: KilasFlow serves an HTML page for a Chat Trigger with
 * a `#kilasflow-chat` container and a JSON configuration in
 * `<script type="application/json" id="kilasflow-chat-config">`, and loads
 * hosted.js, which calls {@link mountHostedChat}.
 *
 * The configuration is data the server wrote from the workflow's settings, so
 * it is parsed, never evaluated, and each field is checked: a field of the
 * wrong type falls back to its default. A page whose configuration cannot be
 * read at all shows a visible error rather than a blank screen, because the
 * person looking at it is usually the workflow's author, mid-setup.
 *
 * The page's CSP allows scripts only by nonce, styles only inline and
 * requests only to its own origin, so nothing here loads anything: the styles
 * are `<style>` elements and the icons are inline SVG.
 */
import { defaultI18n, stringsFor } from './i18n.js';
import { isPlainObject, isValidWebhookUrl, oneOf } from './options.js';
import type { ChatI18n, ChatOptions } from './types.js';
import { ChatWidget } from './widget.js';

export const HOSTED_CONTAINER_ID = 'kilasflow-chat';
export const HOSTED_CONFIG_ID = 'kilasflow-chat-config';

/** The outcome of reading the page's configuration. */
export type HostedConfigResult = { ok: true; options: ChatOptions } | { ok: false; reason: string };

/**
 * What the server writes for a text its author never set (`ChatDefault…` in
 * internal/webhook/chat.go). Those are the page's own words, so they follow
 * the visitor's language; anything else is the author's and stays as written.
 */
const UNSET: Partial<ChatI18n> = {
	title: 'Chat',
	subtitle: 'Ask anything and the answer appears here.',
	inputPlaceholder: 'Write a message…',
	getStarted: 'Start chatting'
};

/** The languages the visitor's browser asks for, most wanted first. */
function visitorLanguages(): readonly string[] {
	if (typeof navigator === 'undefined') return [];
	return navigator.languages?.length ? navigator.languages : [navigator.language ?? ''];
}

/**
 * Reads the configuration document's text into widget options, with the
 * page's own words in the first of `languages` the widget knows.
 */
export function parseHostedConfig(
	text: string | null | undefined,
	languages: readonly string[] = []
): HostedConfigResult {
	if (text === null || text === undefined || text.trim() === '') {
		return { ok: false, reason: 'The page has no chat configuration.' };
	}
	let value: unknown;
	try {
		value = JSON.parse(text);
	} catch {
		return { ok: false, reason: 'The chat configuration is not valid JSON.' };
	}
	if (!isPlainObject(value)) return { ok: false, reason: 'The chat configuration is not a JSON object.' };
	if (!isValidWebhookUrl(value.webhookUrl)) {
		return { ok: false, reason: 'The chat configuration has no usable webhookUrl.' };
	}

	const options: ChatOptions = {
		webhookUrl: value.webhookUrl,
		mode: oneOf(value.mode, ['window', 'fullscreen'], 'fullscreen'),
		// The page and the trigger share an origin, so its session cookie or
		// basic-auth credentials are the ones the trigger checks.
		credentials: oneOf(value.credentials, ['omit', 'same-origin', 'include'], 'same-origin'),
		i18n: hostedI18n(value.i18n, languages)
	};
	if (typeof value.showWelcomeScreen === 'boolean') options.showWelcomeScreen = value.showWelcomeScreen;
	if (typeof value.loadPreviousSession === 'boolean') options.loadPreviousSession = value.loadPreviousSession;
	if (typeof value.streaming === 'boolean') options.streaming = value.streaming;
	if (typeof value.allowFileUploads === 'boolean') options.allowFileUploads = value.allowFileUploads;
	if (typeof value.allowedFilesMimeTypes === 'string') options.allowedFilesMimeTypes = value.allowedFilesMimeTypes;
	if (typeof value.customCss === 'string') options.customCss = value.customCss;
	if (Array.isArray(value.initialMessages)) {
		options.initialMessages = value.initialMessages.filter((message): message is string => typeof message === 'string');
	}
	if (typeof value.theme === 'string') options.theme = oneOf(value.theme, ['light', 'dark', 'auto'], 'auto');
	return { ok: true, options };
}

/** The string-valued, known keys of the configuration's `i18n` object, over the visitor's language. */
function hostedI18n(value: unknown, languages: readonly string[]): Partial<ChatI18n> {
	const { language, strings } = stringsFor(languages);
	// English is the widget's own default, so there is nothing to add for it.
	const i18n: Partial<ChatI18n> = language === 'en' ? {} : { ...strings };
	if (!isPlainObject(value)) return i18n;
	for (const key of Object.keys(defaultI18n) as (keyof ChatI18n)[]) {
		const entry = value[key];
		if (typeof entry !== 'string') continue;
		if (language !== 'en' && entry === UNSET[key]) continue;
		i18n[key] = entry;
	}
	return i18n;
}

/**
 * Mounts the chat described by the page's configuration, or a visible error
 * when there is none to mount. Never throws.
 */
export function mountHostedChat(doc: Document = document, languages: readonly string[] = visitorLanguages()): void {
	const container = doc.getElementById(HOSTED_CONTAINER_ID);
	if (!container) {
		console.error(`[kilasflow-chat] the hosted page has no #${HOSTED_CONTAINER_ID} element.`);
		return;
	}
	fillViewport(doc);
	doc.documentElement.lang = stringsFor(languages).language;
	const config = parseHostedConfig(doc.getElementById(HOSTED_CONFIG_ID)?.textContent, languages);
	if (!config.ok) {
		showError(doc, container, config.reason);
		return;
	}
	try {
		new ChatWidget({ ...config.options, target: container }, undefined, true);
	} catch (error) {
		console.error('[kilasflow-chat] the chat could not be mounted:', error);
		showError(doc, container, 'The chat could not be started.');
	}
}

/** Gives the container the whole viewport, whatever the page's own CSS. */
function fillViewport(doc: Document): void {
	const style = doc.createElement('style');
	style.textContent = `html, body { margin: 0; height: 100%; }
#${HOSTED_CONTAINER_ID} { height: 100vh; height: 100dvh; }`;
	(doc.head ?? doc.documentElement).append(style);
}

const ERROR_STYLES = `
:host { all: initial; display: block; height: 100%; }
.kf-error-page {
	box-sizing: border-box; height: 100%; display: grid; place-items: center; padding: 24px;
	font-family: system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif; font-size: 15px; line-height: 1.5;
	background: #ffffff; color: #16201e; text-align: center;
}
.kf-error-card { max-width: 28em; }
h1 { margin: 0 0 8px; font-size: 1.25em; }
p { margin: 0; color: #56625f; }
@media (prefers-color-scheme: dark) {
	.kf-error-page { background: #0f1514; color: #e6eeec; }
	p { color: #9fb0ab; }
}
`;

/** A plain, readable "this chat is unavailable" in place of the chat. */
function showError(doc: Document, container: HTMLElement, reason: string): void {
	const shadow = container.shadowRoot ?? container.attachShadow({ mode: 'open' });
	const style = doc.createElement('style');
	style.textContent = ERROR_STYLES;
	const page = doc.createElement('div');
	page.className = 'kf-error-page';
	page.setAttribute('role', 'alert');
	const card = doc.createElement('div');
	card.className = 'kf-error-card';
	const heading = doc.createElement('h1');
	heading.textContent = 'This chat is unavailable';
	const detail = doc.createElement('p');
	detail.textContent = reason;
	card.append(heading, detail);
	page.append(card);
	shadow.replaceChildren(style, page);
}
