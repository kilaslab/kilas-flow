// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { sessionKey } from '../src/session.js';
import type { ChatEvent, ChatHandle, ChatOptions } from '../src/types.js';
import { createChat } from '../src/widget.js';
import { jsonResponse, manualStream, ndjson, streamResponse, until } from './helpers.js';

const WEBHOOK = 'https://kf.example.com/webhook/support';

let fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;
let chats: ChatHandle[] = [];

beforeEach(() => {
	fetchMock = vi.fn<typeof fetch>();
	vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
	for (const chat of chats) chat.destroy();
	chats = [];
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	localStorage.clear();
	sessionStorage.clear();
	document.body.replaceChildren();
});

function mount(options: Partial<ChatOptions> = {}): { chat: ChatHandle; root: ShadowRoot; events: ChatEvent[] } {
	const events: ChatEvent[] = [];
	const chat = createChat({ webhookUrl: WEBHOOK, onEvent: (event) => events.push(event), ...options });
	chats.push(chat);
	return { chat, root: chat.element.shadowRoot!, events };
}

const $ = <T extends Element = HTMLElement>(root: ShadowRoot, selector: string) => root.querySelector<T>(selector);
const $$ = (root: ShadowRoot, selector: string) => [...root.querySelectorAll<HTMLElement>(selector)];

/** The visible messages, as [role, text] pairs (screen-reader prefixes left out). */
function conversation(root: ShadowRoot): [string, string][] {
	return $$(root, '.kf-message:not(.kf-typing)').map((message) => [
		message.dataset.status === 'error' ? 'error' : message.dataset.role!,
		message.querySelector('.kf-bubble')!.textContent!.trim()
	]);
}

function typingShown(root: ShadowRoot): boolean {
	return !$(root, '.kf-typing')!.hidden;
}

function type(root: ShadowRoot, text: string): HTMLTextAreaElement {
	const input = $<HTMLTextAreaElement>(root, 'textarea')!;
	input.value = text;
	input.dispatchEvent(new Event('input', { bubbles: true }));
	return input;
}

function press(target: Element, key: string, init: KeyboardEventInit = {}): KeyboardEvent {
	const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, composed: true, ...init });
	target.dispatchEvent(event);
	return event;
}

function sentBody(call = 0): Record<string, unknown> {
	return JSON.parse(fetchMock.mock.calls[call]![1]!.body as string) as Record<string, unknown>;
}

describe('window mode', () => {
	it('starts closed and opens into the panel, focusing the message box', () => {
		const { chat, root, events } = mount();
		const toggle = $<HTMLButtonElement>(root, '.kf-toggle')!;
		const panel = $(root, '.kf-panel')!;
		expect(panel.hidden).toBe(true);
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(toggle.getAttribute('aria-label')).toBe('Open chat');

		toggle.click();
		expect(panel.hidden).toBe(false);
		expect(panel.getAttribute('role')).toBe('dialog');
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		expect(toggle.getAttribute('aria-label')).toBe('Close chat');
		expect(root.activeElement).toBe($(root, 'textarea'));
		expect(events).toEqual([{ type: 'open' }]);
		expect(chat.element.isConnected).toBe(true);
	});

	it('closes on Escape and hands focus back to the toggle', () => {
		const { chat, root, events } = mount();
		chat.open();
		press($(root, 'textarea')!, 'Escape');
		expect($(root, '.kf-panel')!.hidden).toBe(true);
		expect(root.activeElement).toBe($(root, '.kf-toggle'));
		expect(events.map((event) => event.type)).toEqual(['open', 'close']);
	});

	it('leaves an Escape that ends an IME composition to the composition', () => {
		const { chat, root } = mount();
		chat.open();
		press($(root, 'textarea')!, 'Escape', { isComposing: true });
		press($(root, 'textarea')!, 'Escape', { keyCode: 229 });
		expect($(root, '.kf-panel')!.hidden).toBe(false);
	});

	it('does not take focus when the page closes it while the visitor is elsewhere', () => {
		const { chat, root } = mount();
		const outside = document.body.appendChild(document.createElement('input'));
		chat.open();
		outside.focus();
		chat.close();
		expect(document.activeElement).toBe(outside);
		expect(root.activeElement).toBeNull();
	});

	it('closes from the header button and toggles from the handle', () => {
		const { chat, root } = mount();
		chat.toggle();
		$<HTMLButtonElement>(root, '.kf-close')!.click();
		expect($(root, '.kf-panel')!.hidden).toBe(true);
		chat.toggle();
		expect($(root, '.kf-panel')!.hidden).toBe(false);
	});

	it('does not call the trigger before it is first opened', async () => {
		localStorage.setItem(sessionKey(WEBHOOK), 'stored-session');
		const { chat } = mount({ loadPreviousSession: true });
		await new Promise((resolve) => setTimeout(resolve, 10));
		expect(fetchMock).not.toHaveBeenCalled();
		fetchMock.mockResolvedValue(jsonResponse({ data: [] }));
		chat.open();
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
	});
});

describe('fullscreen mode', () => {
	it('fills its target, has no toggle or close button, and exposes its parts', () => {
		const target = document.body.appendChild(document.createElement('main'));
		const { chat, root } = mount({ mode: 'fullscreen', target: 'main' });
		expect(chat.element.parentElement).toBe(target);
		expect($(root, '.kf-root')!.dataset.mode).toBe('fullscreen');
		expect($(root, '.kf-toggle')).toBeNull();
		expect($(root, '.kf-close')).toBeNull();
		expect($(root, '.kf-panel')!.hidden).toBe(false);
		for (const part of ['header', 'messages', 'input', 'send', 'composer', 'panel']) {
			expect($(root, `[part~="${part}"]`), part).not.toBeNull();
		}
		chat.open();
		expect($(root, '.kf-panel')!.hidden).toBe(false);
	});

	it('applies the theme and appends custom CSS after its own', () => {
		const { root } = mount({ mode: 'fullscreen', theme: 'dark', customCss: '.kf-title { letter-spacing: 1px; }' });
		expect($(root, '.kf-root')!.dataset.theme).toBe('dark');
		const styles = $$(root, 'style');
		expect(styles).toHaveLength(2);
		expect(styles[1]!.textContent).toBe('.kf-title { letter-spacing: 1px; }');
	});
});

describe('options', () => {
	it('refuses an unusable webhook URL or a target that matches nothing', () => {
		expect(() => createChat({ webhookUrl: 'javascript:alert(1)' })).toThrow(TypeError);
		expect(() => createChat({ webhookUrl: '//evil.example/hook' })).toThrow(TypeError);
		expect(() => createChat({ webhookUrl: '/\\evil.example/hook' })).toThrow(TypeError);
		expect(() => createChat({ webhookUrl: '/webhook/a', target: '#missing' })).toThrow(/#missing/);
		expect(document.body.children).toHaveLength(0);
	});

	it('shows the initial messages as replies and never sends them', () => {
		const { root } = mount({ mode: 'fullscreen', initialMessages: ['Hi! 👋', 'Ask me about **orders**.'] });
		expect(conversation(root)).toEqual([
			['bot', 'Hi! 👋'],
			['bot', 'Ask me about orders.']
		]);
		expect($(root, '.kf-message strong')!.textContent).toBe('orders');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('uses the i18n strings for the visible and the announced text', () => {
		const { root } = mount({
			mode: 'fullscreen',
			i18n: { title: 'Bantuan', subtitle: 'Tanya apa saja', inputPlaceholder: 'Tulis pesan…', send: 'Kirim' }
		});
		expect($(root, '.kf-title')!.textContent).toBe('Bantuan');
		expect($(root, '.kf-subtitle')!.textContent).toBe('Tanya apa saja');
		expect($(root, 'textarea')!.getAttribute('placeholder')).toBe('Tulis pesan…');
		expect($(root, '.kf-send')!.getAttribute('aria-label')).toBe('Kirim');
	});

	it('shows the powered-by link only when asked to', () => {
		expect($(mount({ mode: 'fullscreen' }).root, '.kf-footer')).toBeNull();
		const link = $<HTMLAnchorElement>(mount({ mode: 'fullscreen', showPoweredBy: true }).root, '.kf-footer a')!;
		expect(link.textContent).toBe('Powered by KilasFlow');
		expect(link.rel).toBe('noopener noreferrer');
	});
});

describe('welcome screen', () => {
	it('shows the welcome screen first and starts the conversation from its button', () => {
		const { root } = mount({ mode: 'fullscreen', showWelcomeScreen: true, i18n: { getStarted: 'Mulai' } });
		const welcome = $(root, '.kf-welcome')!;
		expect(welcome.hidden).toBe(false);
		expect($(root, '.kf-chat')!.hidden).toBe(true);
		const start = $<HTMLButtonElement>(root, '.kf-welcome button')!;
		expect(start.textContent).toBe('Mulai');

		start.click();
		expect(welcome.hidden).toBe(true);
		expect($(root, '.kf-chat')!.hidden).toBe(false);
		expect(root.activeElement).toBe($(root, 'textarea'));
	});

	it('focuses the start button when the window opens on the welcome screen', () => {
		const { chat, root } = mount({ showWelcomeScreen: true });
		chat.open();
		expect(root.activeElement).toBe($(root, '.kf-welcome button'));
	});
});

describe('sending', () => {
	it('sends on Enter, shows the typing indicator, then the markdown reply', async () => {
		let answer!: (response: Response) => void;
		fetchMock.mockReturnValue(new Promise((resolve) => (answer = resolve)));
		const { root, events } = mount({ mode: 'fullscreen', metadata: { page: 'pricing' } });
		const send = $<HTMLButtonElement>(root, '.kf-send')!;
		expect(send.disabled).toBe(true);

		const input = type(root, '  What is the **price**?  ');
		expect(send.disabled).toBe(false);
		const enter = press(input, 'Enter');
		expect(enter.defaultPrevented).toBe(true);
		expect(input.value).toBe('');
		expect(send.disabled).toBe(true);
		expect(conversation(root)).toEqual([['user', 'What is the **price**?']]);
		expect(typingShown(root)).toBe(true);

		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		const body = sentBody();
		expect(body).toMatchObject({ action: 'sendMessage', chatInput: 'What is the **price**?', metadata: { page: 'pricing' } });
		expect(body.sessionId).toMatch(/^[0-9a-f-]{36}$/);

		answer(jsonResponse({ output: 'It is **$10**.' }));
		await until(() => expect(conversation(root)).toHaveLength(2));
		expect(conversation(root)[1]).toEqual(['bot', 'It is $10.']);
		expect($(root, '.kf-message[data-role="bot"] strong')!.textContent).toBe('$10');
		expect(typingShown(root)).toBe(false);
		expect($(root, '.kf-message[data-role="bot"] .kf-action')!.textContent).toBe('Copy');
		expect(events.map((event) => event.type)).toEqual(['send', 'reply']);
		expect(events[1]).toMatchObject({ type: 'reply', text: 'It is **$10**.' });
	});

	it('inserts a newline on Shift+Enter and ignores the Enter that ends an IME composition', () => {
		const { root } = mount({ mode: 'fullscreen' });
		const input = type(root, 'にほん');
		expect(press(input, 'Enter', { shiftKey: true }).defaultPrevented).toBe(false);
		expect(press(input, 'Enter', { isComposing: true }).defaultPrevented).toBe(false);
		expect(press(input, 'Enter', { keyCode: 229 }).defaultPrevented).toBe(false);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('sends one message at a time', async () => {
		fetchMock.mockReturnValue(new Promise(() => undefined));
		const { chat, root } = mount({ mode: 'fullscreen' });
		press(type(root, 'first'), 'Enter');
		press(type(root, 'second'), 'Enter');
		await chat.send('third');
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		expect($<HTMLTextAreaElement>(root, 'textarea')!.value).toBe('second');
		expect(conversation(root)).toEqual([['user', 'first']]);
	});

	it('sends from the handle and resolves when the reply is in', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Pong' }));
		const { chat, root } = mount({ mode: 'fullscreen', showWelcomeScreen: true });
		await chat.send('Ping');
		expect(conversation(root)).toEqual([
			['user', 'Ping'],
			['bot', 'Pong']
		]);
		expect($(root, '.kf-welcome')!.hidden).toBe(true);
	});

	it('never renders markup from a reply', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: '<img src=x onerror="alert(1)"><script>alert(2)</script>[x](javascript:alert(3))' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('hi');
		expect(root.querySelector('.kf-message img, .kf-message script, .kf-message a')).toBeNull();
		expect(conversation(root)[1]![1]).toContain('<img src=x onerror="alert(1)">');
	});

	it('keeps the reader where they are when they scrolled up, and follows otherwise', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'Reply' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		const messages = $(root, '.kf-messages')!;
		Object.defineProperty(messages, 'scrollHeight', { configurable: true, get: () => 2000 });
		Object.defineProperty(messages, 'clientHeight', { configurable: true, get: () => 500 });

		messages.scrollTop = 1500;
		await chat.send('one');
		expect(messages.scrollTop).toBe(2000);

		// Scrolled up to read: the reply must not yank the view down. The
		// visitor's own message always comes into view, so this scroll happens
		// after it is sent.
		fetchMock.mockImplementation(async () => {
			messages.scrollTop = 200;
			return jsonResponse({ output: 'Later reply' });
		});
		await chat.send('two');
		expect(messages.scrollTop).toBe(200);
	});

	it('ignores an onEvent handler that throws', async () => {
		const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Still fine' }));
		const { chat, root } = mount({
			mode: 'fullscreen',
			onEvent: () => {
				throw new Error('analytics down');
			}
		});
		await chat.send('hi');
		expect(conversation(root)[1]).toEqual(['bot', 'Still fine']);
		expect(error).toHaveBeenCalled();
	});
});

describe('streaming', () => {
	it('shows the typing indicator until the first item, then grows one bubble per node', async () => {
		const body = manualStream();
		fetchMock.mockResolvedValue(streamResponse(body.stream));
		const { chat, root, events } = mount({ mode: 'fullscreen', streaming: true });
		const done = chat.send('Weather?');

		body.push(ndjson({ type: 'begin', metadata: { nodeId: 'agent' } }, { type: 'begin', metadata: { nodeId: 'summary' } }));
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		expect(typingShown(root)).toBe(true);

		body.push(ndjson({ type: 'item', content: 'Short ', metadata: { nodeId: 'summary' } }));
		await until(() => expect(conversation(root)).toHaveLength(2));
		expect(typingShown(root)).toBe(false);
		expect($(root, '.kf-messages')!.getAttribute('aria-busy')).toBe('true');

		body.push(ndjson({ type: 'item', content: 'It is **sunny**', metadata: { nodeId: 'agent' } }));
		body.push(ndjson({ type: 'item', content: 'version.', metadata: { nodeId: 'summary' } }));
		await until(() =>
			expect(conversation(root)).toEqual([
				['user', 'Weather?'],
				['bot', 'It is sunny'],
				['bot', 'Short version.']
			])
		);
		// No copy button while a bubble is still streaming.
		expect($$(root, '.kf-message[data-role="bot"] .kf-action')).toHaveLength(0);

		body.push(ndjson({ type: 'end', metadata: { nodeId: 'agent' } }, { type: 'end', metadata: { nodeId: 'summary' } }));
		body.close();
		await done;
		expect($$(root, '.kf-message[data-role="bot"] .kf-action')).toHaveLength(2);
		expect($(root, '.kf-messages')!.hasAttribute('aria-busy')).toBe(false);
		expect(events.at(-1)).toMatchObject({ type: 'reply', text: 'It is **sunny**\n\nShort version.' });
	});

	it('clears the streamed text on reset and shows the typing indicator again', async () => {
		const body = manualStream();
		fetchMock.mockResolvedValue(streamResponse(body.stream));
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		const done = chat.send('Hi');
		body.push(ndjson({ type: 'item', content: 'First attempt', metadata: { nodeId: 'a' } }));
		await until(() => expect(conversation(root)).toHaveLength(2));

		body.push(ndjson({ type: 'reset' }));
		await until(() => expect(conversation(root)).toEqual([['user', 'Hi']]));
		expect(typingShown(root)).toBe(true);

		body.push(ndjson({ type: 'item', content: 'Second attempt', metadata: { nodeId: 'a' } }));
		body.close();
		await done;
		expect(conversation(root)).toEqual([
			['user', 'Hi'],
			['bot', 'Second attempt']
		]);
	});

	it.each(['application/x-ndjson', 'application/json'])('reads a %s stream as a stream when streaming is off', async (contentType) => {
		fetchMock.mockResolvedValue(
			streamResponse([ndjson({ type: 'item', content: 'Streamed **anyway**', metadata: { nodeId: '0' } }, { type: 'end', metadata: { nodeId: '0' } })], contentType)
		);
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		expect(conversation(root)).toEqual([
			['user', 'Hi'],
			['bot', 'Streamed anyway']
		]);
		expect(root.innerHTML).not.toContain('"type"');
	});

	it.each([
		['an empty body', () => new Response('', { headers: { 'Content-Type': 'application/json' } })],
		['a JSON null', () => jsonResponse(null)],
		['an empty output', () => jsonResponse({ output: '' })],
		['a stream with no text', () => streamResponse([ndjson({ type: 'begin', metadata: { nodeId: '0' } }, { type: 'end', metadata: { nodeId: '0' } })])]
	])('says so when the workflow answers with %s', async (_name, response) => {
		fetchMock.mockResolvedValue(response());
		const { chat, root, events } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		expect(conversation(root)).toEqual([
			['user', 'Hi'],
			['bot', 'The chat sent no reply.']
		]);
		const notice = $(root, '.kf-message[data-status="empty"]')!;
		expect(notice.querySelector('.kf-action')).toBeNull();
		expect(root.innerHTML).not.toContain('>null<');
		expect(events.at(-1)).toEqual({ type: 'reply', sessionId: expect.any(String), text: '' });
		// The notice is a message in the log, which reads it out; the status
		// region does not say it a second time.
		expect(notice.closest('[role="log"]')).not.toBeNull();
		await new Promise((resolve) => setTimeout(resolve, 150));
		expect($(root, '.kf-root > [role="status"]')!.textContent).toBe('');
	});

	it('paints a fast stream once per animation frame, and the end at once', async () => {
		const frames: FrameRequestCallback[] = [];
		vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => frames.push(callback));
		vi.stubGlobal('cancelAnimationFrame', () => undefined);
		const body = manualStream();
		fetchMock.mockResolvedValue(streamResponse(body.stream));
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		const sending = chat.send('Hi');
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		body.push(Array.from({ length: 50 }, (_, index) => ndjson({ type: 'item', content: `${index} `, metadata: { nodeId: '0' } })).join(''));
		// All fifty chunks are read, but nothing is painted until the frame.
		await until(() => expect(frames).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 20));
		expect(frames).toHaveLength(1);
		expect(conversation(root)).toEqual([['user', 'Hi']]);
		frames.shift()!(0);
		expect(conversation(root)[1]![1]).toBe(Array.from({ length: 50 }, (_, index) => index).join(' '));

		body.push(ndjson({ type: 'item', content: 'end', metadata: { nodeId: '0' } }));
		body.close();
		await sending;
		// The last chunk's frame never ran: the finished reply was painted anyway.
		expect(conversation(root)[1]![1]).toMatch(/ 49 end$/);
		expect($(root, '.kf-message[data-role="bot"]:not(.kf-typing)')!.dataset.status).toBe('done');
	});

	it('falls back to a whole reply when the trigger does not stream', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Whole' }));
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		await chat.send('Hi');
		expect(conversation(root)[1]).toEqual(['bot', 'Whole']);
	});
});

describe('errors and retry', () => {
	it('does not ask for patience when the workspace has no runs left', async () => {
		fetchMock.mockResolvedValueOnce(
			jsonResponse({ detail: 'This workspace has used its runs for this month.', code: 'monthly_execution_limit_reached' }, { status: 429, headers: { 'Content-Type': 'application/problem+json' } })
		);
		const { chat, root, events } = mount({ mode: 'fullscreen' });
		await chat.send('Hello?');
		expect(conversation(root)[1]).toEqual(['error', 'This chat is not taking messages at the moment. Please try again later.']);
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { status: 429, code: 'monthly_execution_limit_reached' } });
	});

	it('shows a friendly error with Retry, and Retry sends the same message again', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse({ detail: 'Slow down' }, { status: 429, headers: { 'Content-Type': 'application/problem+json' } }));
		const { chat, root, events } = mount({ mode: 'fullscreen' });
		await chat.send('Hello?');
		expect(conversation(root)).toEqual([
			['user', 'Hello?'],
			['error', 'Too many messages in a short time. Wait a moment, then try again.']
		]);
		// The server's own words are for the author, not the visitor, unless the
		// host opts in; the event carries them either way.
		expect($(root, '.kf-error-detail')).toBeNull();
		expect($(root, '[part~="message-error"]')).not.toBeNull();
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { kind: 'http', status: 429, detail: 'Slow down' } });

		fetchMock.mockResolvedValueOnce(jsonResponse({ output: 'Here now' }));
		$<HTMLButtonElement>(root, '.kf-retry')!.click();
		await until(() => expect(conversation(root)).toHaveLength(2));
		await until(() => expect(conversation(root)[1]).toEqual(['bot', 'Here now']));
		expect(conversation(root)[0]).toEqual(['user', 'Hello?']);
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(sentBody(1)).toEqual(sentBody(0));
	});

	it.each([
		[401, 'This chat needs you to sign in before it can answer.'],
		[403, 'You do not have access to this chat.'],
		[404, 'This chat is not available right now.'],
		[413, 'The message or its files are too large to send.'],
		[415, 'This chat does not accept one of the files you attached.'],
		[503, 'Something went wrong on our side. Try again in a moment.'],
		[418, 'Something went wrong. Try again.']
	])('words a %i answer for people', async (status, text) => {
		fetchMock.mockResolvedValue(new Response('<html>proxy page</html>', { status, headers: { 'Content-Type': 'text/html' } }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		expect(conversation(root)[1]).toEqual(['error', text]);
		expect(root.innerHTML).not.toContain('proxy page');
	});

	it('shows a 4xx explanation and an error chunk only with showErrorDetails', async () => {
		fetchMock.mockResolvedValueOnce(jsonResponse({ detail: 'Slow down' }, { status: 429, headers: { 'Content-Type': 'application/problem+json' } }));
		const { chat, root, events } = mount({ mode: 'fullscreen', streaming: true, showErrorDetails: true });
		await chat.send('Hello?');
		expect($(root, '.kf-error-detail')!.textContent).toBe('Slow down');
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { kind: 'http', status: 429, detail: 'Slow down' } });

		fetchMock.mockResolvedValueOnce(streamResponse([ndjson({ type: 'error', content: 'Error in workflow' })]));
		$<HTMLButtonElement>(root, '.kf-retry')!.click();
		await until(() => expect(conversation(root)[1]).toEqual(['error', 'The reply stopped because of an error.Error in workflow']));
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { kind: 'reply', detail: 'Error in workflow' } });
	});

	it('never shows a 5xx explanation, even with showErrorDetails', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ detail: 'pq: connection refused' }, { status: 500 }));
		const { chat, root } = mount({ mode: 'fullscreen', showErrorDetails: true });
		await chat.send('Hi');
		expect($(root, '.kf-error-detail')).toBeNull();
		expect(root.innerHTML).not.toContain('pq: connection refused');
	});

	it('keeps a 5xx explanation to itself', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ detail: 'pq: connection refused' }, { status: 500 }));
		const { chat, root, events } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		expect($(root, '.kf-error-detail')).toBeNull();
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { status: 500, detail: 'pq: connection refused' } });
	});

	it('words a network failure, and an error chunk with its partial reply cleared on retry', async () => {
		fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'));
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		await chat.send('Hi');
		expect(conversation(root)[1]).toEqual(['error', 'The chat could not be reached. Check your connection and try again.']);

		$<HTMLButtonElement>(root, '.kf-retry')!.click();
		fetchMock.mockResolvedValueOnce(
			streamResponse([ndjson({ type: 'item', content: 'Half an', metadata: { nodeId: 'a' } }, { type: 'error', content: 'Model timed out' })])
		);
		await until(() =>
			expect(conversation(root)).toEqual([
				['user', 'Hi'],
				['bot', 'Half an'],
				['error', 'The reply stopped because of an error.']
			])
		);
		expect(root.innerHTML).not.toContain('Model timed out');

		fetchMock.mockResolvedValueOnce(streamResponse([ndjson({ type: 'item', content: 'Full answer', metadata: { nodeId: 'a' } })]));
		$<HTMLButtonElement>(root, '.kf-retry')!.click();
		await until(() =>
			expect(conversation(root)).toEqual([
				['user', 'Hi'],
				['bot', 'Full answer']
			])
		);
	});

	it('keeps what streamed before the connection dropped, under a network error', async () => {
		let sent = false;
		const body = new ReadableStream<Uint8Array>({
			pull(controller) {
				if (sent) return controller.error(new TypeError('network connection was lost'));
				sent = true;
				controller.enqueue(new TextEncoder().encode(ndjson({ type: 'item', content: 'Half an answer', metadata: { nodeId: 'a' } })));
			}
		});
		fetchMock.mockResolvedValue(streamResponse(body));
		const { chat, root, events } = mount({ mode: 'fullscreen', streaming: true });
		await chat.send('Hi');
		expect(conversation(root)).toEqual([
			['user', 'Hi'],
			['bot', 'Half an answer'],
			['error', 'The chat could not be reached. Check your connection and try again.']
		]);
		// The partial reply is finished as far as it will go: copyable, not streaming.
		const partial = $(root, '.kf-message[data-role="bot"]:not(.kf-typing)')!;
		expect(partial.dataset.status).toBe('done');
		expect(partial.querySelector('.kf-action')!.getAttribute('aria-label')).toBe('Copy reply');
		expect(events.at(-1)).toMatchObject({ type: 'error', error: { kind: 'network' } });
	});

	it('disables Retry while another reply is on its way', async () => {
		fetchMock.mockResolvedValueOnce(new Response(null, { status: 500 }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('one');
		fetchMock.mockReturnValueOnce(new Promise(() => undefined));
		void chat.send('two');
		await until(() => expect($<HTMLButtonElement>(root, '.kf-retry')!.disabled).toBe(true));
	});
});

describe('history recall', () => {
	it('walks back through sent messages with Up and forward with Down', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'ok' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('first');
		await chat.send('second');
		const input = $<HTMLTextAreaElement>(root, 'textarea')!;

		expect(press(input, 'ArrowUp').defaultPrevented).toBe(true);
		expect(input.value).toBe('second');
		press(input, 'ArrowUp');
		expect(input.value).toBe('first');
		press(input, 'ArrowUp');
		expect(input.value).toBe('first');
		press(input, 'ArrowDown');
		expect(input.value).toBe('second');
		press(input, 'ArrowDown');
		expect(input.value).toBe('');
		expect(press(input, 'ArrowDown').defaultPrevented).toBe(false);
	});

	it('leaves a draft alone', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'ok' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('sent before');
		const input = type(root, 'my draft');
		expect(press(input, 'ArrowUp').defaultPrevented).toBe(false);
		expect(input.value).toBe('my draft');
	});

	it('moves the caret within a multi-line recalled message before leaving it', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'ok' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('older');
		await chat.send('line one\nline two');
		const input = $<HTMLTextAreaElement>(root, 'textarea')!;
		press(input, 'ArrowUp');
		expect(input.value).toBe('line one\nline two');
		// The caret sits at the end, on the second line: Up moves it, not the history.
		expect(press(input, 'ArrowUp').defaultPrevented).toBe(false);
		input.setSelectionRange(0, 0);
		press(input, 'ArrowUp');
		expect(input.value).toBe('older');
	});
});

describe('sessions', () => {
	it('starts a new conversation: keeps the initial messages, clears the rest, rotates the session', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Answer' }));
		const { chat, root } = mount({ mode: 'fullscreen', initialMessages: ['Welcome!'] });
		await chat.send('Question');

		$<HTMLButtonElement>(root, '.kf-new')!.click();
		expect(conversation(root)).toEqual([['bot', 'Welcome!']]);
		await chat.send('Another');
		expect(sentBody(1).sessionId).toMatch(/^[0-9a-f-]{36}$/);
		expect(sentBody(1).sessionId).not.toBe(sentBody(0).sessionId);
	});

	it('keeps the session for one mount only without loadPreviousSession', async () => {
		fetchMock.mockImplementation(async () => jsonResponse({ output: 'Answer' }));
		const first = mount({ mode: 'fullscreen' });
		await first.chat.send('One');
		await first.chat.send('Two');
		expect(sentBody(1).sessionId).toBe(sentBody(0).sessionId);
		first.chat.destroy();

		const second = mount({ mode: 'fullscreen' });
		await second.chat.send('Three');
		expect(sentBody(2).sessionId).toMatch(/^[0-9a-f-]{36}$/);
		expect(sentBody(2).sessionId).not.toBe(sentBody(0).sessionId);
		// Nothing is left on the device for the next visitor to continue.
		expect(localStorage.length + sessionStorage.length).toBe(0);
	});

	it('continues the stored session across mounts with loadPreviousSession', async () => {
		fetchMock.mockImplementation(async (_url, init) => {
			const body = JSON.parse(init!.body as string) as { action: string };
			return jsonResponse(body.action === 'loadPreviousSession' ? { data: [] } : { output: 'Answer' });
		});
		// A URL no other test uses: a persisting chat also keeps its id in a
		// page-wide map, which outlives localStorage.clear().
		const webhookUrl = `${WEBHOOK}/persisted`;
		const first = mount({ mode: 'fullscreen', loadPreviousSession: true, webhookUrl });
		await first.chat.send('One');
		const id = sentBody(0).sessionId;
		expect(localStorage.getItem(sessionKey(webhookUrl))).toBe(id);
		first.chat.destroy();

		const second = mount({ mode: 'fullscreen', loadPreviousSession: true, webhookUrl });
		await until(() => expect(fetchMock).toHaveBeenCalledTimes(2));
		expect(sentBody(1)).toEqual({ action: 'loadPreviousSession', sessionId: id });
		await second.chat.send('Two');
		expect(sentBody(2)).toMatchObject({ action: 'sendMessage', sessionId: id });
	});

	it('aborts the reply in progress and drops its late chunks', async () => {
		const body = manualStream();
		let signal!: AbortSignal;
		fetchMock.mockImplementation(async (_url, requestInit) => {
			signal = requestInit!.signal!;
			return streamResponse(body.stream);
		});
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		const done = chat.send('Long question');
		body.push(ndjson({ type: 'item', content: 'Partial', metadata: { nodeId: 'a' } }));
		await until(() => expect(conversation(root)).toHaveLength(2));

		chat.newSession();
		expect(signal.aborted).toBe(true);
		body.push(ndjson({ type: 'item', content: ' late', metadata: { nodeId: 'a' } }));
		await done;
		expect(conversation(root)).toEqual([]);
		expect(typingShown(root)).toBe(false);
		expect($<HTMLButtonElement>(root, '.kf-send')!.disabled).toBe(true);
		expect(root.querySelector('.kf-error-detail, [data-status="error"]')).toBeNull();
	});

	it('loads a stored session on start and skips the welcome screen when it has history', async () => {
		localStorage.setItem(sessionKey(WEBHOOK), 'stored-session');
		fetchMock.mockResolvedValue(
			jsonResponse({
				data: [
					{ id: ['langchain_core', 'messages', 'HumanMessage'], kwargs: { content: 'Earlier question' } },
					{ id: ['langchain_core', 'messages', 'AIMessage'], kwargs: { content: 'Earlier answer' } }
				]
			})
		);
		const { root } = mount({ mode: 'fullscreen', loadPreviousSession: true, showWelcomeScreen: true, initialMessages: ['Hello'] });
		// Neither the welcome screen nor an empty conversation flashes up while
		// the history loads.
		expect($(root, '.kf-welcome')!.hidden).toBe(true);
		expect(typingShown(root)).toBe(true);
		expect($(root, '.kf-typing .kf-sr-only')!.textContent).toBe('Loading the conversation…');
		await until(() => expect(conversation(root)).toHaveLength(3));
		expect(sentBody()).toEqual({ action: 'loadPreviousSession', sessionId: 'stored-session' });
		expect(conversation(root)).toEqual([
			['bot', 'Hello'],
			['user', 'Earlier question'],
			['bot', 'Earlier answer']
		]);
		expect($(root, '.kf-welcome')!.hidden).toBe(true);
		// The earlier question is in Up-arrow recall too.
		const input = $<HTMLTextAreaElement>(root, 'textarea')!;
		press(input, 'ArrowUp');
		expect(input.value).toBe('Earlier question');
	});

	it('continues with an empty conversation when there is no history, or it fails', async () => {
		localStorage.setItem(sessionKey(WEBHOOK), 'stored-session');
		fetchMock.mockResolvedValueOnce(jsonResponse({ data: [] }));
		const first = mount({ mode: 'fullscreen', loadPreviousSession: true, showWelcomeScreen: true });
		await until(() => expect($<HTMLButtonElement>(first.root, '.kf-send')).not.toBeNull());
		await until(() => expect($(first.root, '.kf-welcome')!.hidden).toBe(false));
		expect(typingShown(first.root)).toBe(false);

		fetchMock.mockResolvedValueOnce(new Response(null, { status: 404 }));
		const second = mount({ mode: 'fullscreen', loadPreviousSession: true });
		await until(() => expect(second.events).toEqual([{ type: 'error', sessionId: 'stored-session', error: { kind: 'history', status: 404 } }]));
		expect(conversation(second.root)).toEqual([]);
	});

	it('moves focus to the welcome screen when an empty history reveals it', async () => {
		localStorage.setItem(sessionKey(WEBHOOK), 'stored-session');
		fetchMock.mockResolvedValue(jsonResponse({ data: [] }));
		const { chat, root } = mount({ loadPreviousSession: true, showWelcomeScreen: true });
		chat.open();
		expect(root.activeElement).toBe($(root, 'textarea'));
		await until(() => expect($(root, '.kf-welcome')!.hidden).toBe(false));
		expect(root.activeElement).toBe($(root, '.kf-welcome button'));
	});

	it('waits for the history before sending, so the new message comes after it', async () => {
		localStorage.setItem(sessionKey(WEBHOOK), 'stored-session');
		let answerHistory!: (response: Response) => void;
		fetchMock.mockReturnValueOnce(new Promise((resolve) => (answerHistory = resolve)));
		fetchMock.mockResolvedValueOnce(jsonResponse({ output: 'New answer' }));
		const { chat, root } = mount({ loadPreviousSession: true });
		const sent = chat.send('New question');
		answerHistory(jsonResponse({ data: [{ id: ['x', 'AIMessage'], kwargs: { content: 'Old answer' } }] }));
		await sent;
		expect(conversation(root)).toEqual([
			['bot', 'Old answer'],
			['user', 'New question'],
			['bot', 'New answer']
		]);
	});

	it('destroys cleanly while a reply is in flight', async () => {
		let signal!: AbortSignal;
		fetchMock.mockImplementation((_url, requestInit) => {
			signal = requestInit!.signal!;
			return new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(signal.reason)));
		});
		const { chat } = mount({ mode: 'fullscreen' });
		const sent = chat.send('Hi');
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		chat.destroy();
		expect(signal.aborted).toBe(true);
		expect(chat.element.isConnected).toBe(false);
		await expect(sent).resolves.toBeUndefined();
		chat.open();
		await chat.send('ignored');
		expect(fetchMock).toHaveBeenCalledOnce();
	});
});

describe('files', () => {
	function pick(root: ShadowRoot, files: File[]): void {
		const input = $<HTMLInputElement>(root, 'input[type="file"]')!;
		Object.defineProperty(input, 'files', { configurable: true, get: () => files });
		input.dispatchEvent(new Event('change'));
	}

	it('has no attach button unless uploads are allowed', () => {
		expect($(mount({ mode: 'fullscreen' }).root, '.kf-attach')).toBeNull();
		expect($(mount({ mode: 'fullscreen', allowFileUploads: true }).root, '.kf-attach')).not.toBeNull();
	});

	it('refuses a disallowed type or an oversized file, and sends the rest as multipart', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Received' }));
		const { root } = mount({ mode: 'fullscreen', allowFileUploads: true, allowedFilesMimeTypes: 'image/*,.pdf', maxFileSizeBytes: 1024 });
		expect($<HTMLInputElement>(root, 'input[type="file"]')!.accept).toBe('image/*,.pdf');

		pick(root, [
			new File(['png'], 'photo.png', { type: 'image/png' }),
			new File(['exe'], 'tool.exe', { type: 'application/x-msdownload' }),
			new File([new Uint8Array(2048)], 'big.pdf', { type: 'application/pdf' })
		]);
		expect($(root, '.kf-notice')!.textContent).toBe('tool.exe is not a file type this chat accepts. big.pdf is larger than 1 KB.');
		expect($$(root, '.kf-chip-name').map((chip) => chip.textContent)).toEqual(['photo.png']);
		// A file alone is enough to send.
		expect($<HTMLButtonElement>(root, '.kf-send')!.disabled).toBe(false);

		$<HTMLFormElement>(root, 'form')!.requestSubmit();
		await until(() => expect(conversation(root)).toHaveLength(2));
		const body = fetchMock.mock.calls[0]![1]!.body as FormData;
		expect(body.get('action')).toBe('sendMessage');
		expect(body.get('chatInput')).toBe('');
		expect((body.getAll('files') as File[]).map((file) => file.name)).toEqual(['photo.png']);
		expect($$(root, '.kf-sent-file').map((item) => item.textContent)).toEqual(['photo.png']);
		expect($(root, '.kf-files')!.hidden).toBe(true);
		expect($(root, '.kf-notice')!.textContent).toBe('');
	});

	it('removes a picked file with its chip button', () => {
		const { root } = mount({ mode: 'fullscreen', allowFileUploads: true });
		pick(root, [new File(['a'], 'a.txt', { type: 'text/plain' }), new File(['b'], 'b.txt', { type: 'text/plain' })]);
		const remove = $<HTMLButtonElement>(root, '.kf-chip .kf-remove')!;
		expect(remove.getAttribute('aria-label')).toBe('Remove a.txt');
		remove.click();
		expect($$(root, '.kf-chip-name').map((chip) => chip.textContent)).toEqual(['b.txt']);
	});
});

describe('copy', () => {
	it('copies a reply and says so, then reads Copy again', async () => {
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
		const writeText = vi.fn(async () => undefined);
		vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Copy **me**' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		const button = $<HTMLButtonElement>(root, '.kf-message[data-role="bot"] .kf-action')!;
		button.click();
		await vi.waitFor(() => expect(button.textContent).toBe('Copied'));
		expect(button.getAttribute('aria-label')).toBe('Copy reply');
		expect(writeText).toHaveBeenCalledWith('Copy **me**');
		vi.advanceTimersByTime(100);
		expect($(root, '.kf-root > [role="status"]')!.textContent).toBe('Copied');
		vi.advanceTimersByTime(2000);
		expect(button.textContent).toBe('Copy');
		vi.useRealTimers();
	});

	it('says so when the clipboard is unavailable', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Text' }));
		const { chat, root } = mount({ mode: 'fullscreen' });
		await chat.send('Hi');
		const button = $<HTMLButtonElement>(root, '.kf-message[data-role="bot"] .kf-action')!;
		button.click();
		await until(() => expect(button.textContent).toBe('Could not copy'));
	});
});

describe('accessibility', () => {
	it('announces messages through a polite log and labels the controls', () => {
		const { root } = mount({ mode: 'fullscreen', allowFileUploads: true });
		const log = $(root, '.kf-messages')!;
		expect(log.getAttribute('role')).toBe('log');
		expect(log.getAttribute('aria-live')).toBe('polite');
		expect(log.getAttribute('tabindex')).toBe('0');
		for (const button of $$(root, 'button')) {
			expect(button.getAttribute('aria-label') ?? button.textContent, button.className).toBeTruthy();
		}
		expect($(root, 'textarea')!.getAttribute('aria-label')).toBeTruthy();
		expect($(root, '.kf-panel')!.getAttribute('aria-labelledby')).toBe('kf-title');
		expect($(root, '#kf-title')).not.toBeNull();
	});

	it('says through a status region when a streamed reply has finished', async () => {
		const body = manualStream();
		fetchMock.mockResolvedValueOnce(streamResponse(body.stream));
		const { chat, root } = mount({ mode: 'fullscreen', streaming: true });
		const status = $(root, '.kf-root > [role="status"]')!;
		expect(status.classList.contains('kf-sr-only')).toBe(true);
		const sending = chat.send('Hi');
		await until(() => expect(fetchMock).toHaveBeenCalledOnce());
		body.push(ndjson({ type: 'item', content: 'Stream', metadata: { nodeId: '0' } }));
		// The bubble is painted, and changes in place from here on.
		await until(() => expect(conversation(root)).toEqual([['user', 'Hi'], ['bot', 'Stream']]));
		expect(status.textContent).toBe('');
		body.push(ndjson({ type: 'item', content: 'ed', metadata: { nodeId: '0' } }, { type: 'end', metadata: { nodeId: '0' } }));
		body.close();
		await sending;
		expect(conversation(root)[1]).toEqual(['bot', 'Streamed']);
		await until(() => expect(status.textContent).toBe('Reply received'));
	});

	it('leaves a reply that arrives whole to the log, without a second announcement', async () => {
		// No frame ever runs, so a stream that ends before one is painted in
		// one go too, as a message added to the log.
		vi.stubGlobal('requestAnimationFrame', () => 1);
		vi.stubGlobal('cancelAnimationFrame', () => undefined);
		fetchMock.mockResolvedValueOnce(jsonResponse({ output: 'Whole' }));
		fetchMock.mockResolvedValueOnce(streamResponse([ndjson({ type: 'item', content: 'Streamed', metadata: { nodeId: '0' } })]));
		const { chat, root } = mount({ mode: 'fullscreen' });
		const status = $(root, '.kf-root > [role="status"]')!;
		await chat.send('Hi');
		await chat.send('Again');
		expect(conversation(root)).toEqual([
			['user', 'Hi'],
			['bot', 'Whole'],
			['user', 'Again'],
			['bot', 'Streamed']
		]);
		await new Promise((resolve) => setTimeout(resolve, 150));
		expect(status.textContent).toBe('');
	});

	it('keeps a real heading in the welcome view', () => {
		const { chat, root } = mount({ showWelcomeScreen: true, i18n: { title: 'Support' } });
		chat.open();
		const heading = $(root, '.kf-welcome h2')!;
		expect(heading.textContent).toBe('Support');
		expect($(root, '.kf-welcome')!.hidden).toBe(false);
	});

	it('marks every icon as decorative', () => {
		const { root } = mount({});
		const icons = [...root.querySelectorAll('svg')];
		expect(icons.length).toBeGreaterThan(0);
		for (const svg of icons) expect(svg.getAttribute('aria-hidden')).toBe('true');
	});
});
