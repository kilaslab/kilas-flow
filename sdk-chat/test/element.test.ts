// @vitest-environment jsdom

import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

import { defineChatElement, type KilasFlowChatElement, sameOptions } from '../src/custom-element.js';
import type { ChatOptions } from '../src/types.js';
import { jsonResponse, ndjson, streamResponse } from './helpers.js';

let fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;

beforeAll(() => {
	defineChatElement();
});

beforeEach(() => {
	fetchMock = vi.fn<typeof fetch>();
	vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
	document.body.replaceChildren();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	localStorage.clear();
});

/** Lets the element's microtask-deferred mount run. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

async function element(html: string): Promise<KilasFlowChatElement> {
	document.body.innerHTML = html;
	await settle();
	return document.body.firstElementChild as KilasFlowChatElement;
}

describe('<kilasflow-chat>', () => {
	it('maps its attributes onto the options', async () => {
		const chat = await element(
			'<kilasflow-chat webhook-url="/webhook/support" mode="fullscreen" theme="dark" title="Bantuan" subtitle="Kami siap membantu" placeholder="Tulis…" show-welcome-screen></kilasflow-chat>'
		);
		const root = chat.shadowRoot!;
		expect(chat.chat).not.toBeNull();
		expect(root.querySelector<HTMLElement>('.kf-root')!.dataset.mode).toBe('fullscreen');
		expect(root.querySelector<HTMLElement>('.kf-root')!.dataset.theme).toBe('dark');
		expect(root.querySelector('.kf-title')!.textContent).toBe('Bantuan');
		expect(root.querySelector('.kf-subtitle')!.textContent).toBe('Kami siap membantu');
		expect(root.querySelector('textarea')!.placeholder).toBe('Tulis…');
		expect(root.querySelector<HTMLElement>('.kf-welcome')!.hidden).toBe(false);
		// The host's title must not become a tooltip over the whole chat.
		expect(root.querySelector('.kf-root')!.getAttribute('title')).toBe('');
	});

	it('reads boolean attributes, with "false" meaning off', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'ok' }));
		const chat = document.createElement('kilasflow-chat') as KilasFlowChatElement;
		// The options turn both on, so only an attribute read as off can turn
		// them off: "false" is not merely ignored in favour of the default.
		chat.options = { streaming: true, showWelcomeScreen: true };
		chat.setAttribute('webhook-url', '/webhook/a');
		chat.setAttribute('mode', 'fullscreen');
		chat.setAttribute('streaming', 'false');
		chat.setAttribute('show-welcome-screen', 'false');
		document.body.append(chat);
		await settle();
		expect(chat.shadowRoot!.querySelector<HTMLElement>('.kf-welcome')).toBeNull();
		await chat.chat!.send('hi');
		expect((fetchMock.mock.calls[0]![1]!.headers as Headers).get('Accept')).toBe('application/json');

		// And the other way round: a bare attribute is on over options that say off.
		chat.options = { streaming: false, showWelcomeScreen: false };
		chat.setAttribute('streaming', '');
		chat.setAttribute('show-welcome-screen', '');
		await settle();
		expect(chat.shadowRoot!.querySelector<HTMLElement>('.kf-welcome')!.hidden).toBe(false);
		fetchMock.mockResolvedValue(streamResponse([ndjson({ type: 'item', content: 'Streamed', metadata: { nodeId: '0' } })]));
		await chat.chat!.send('hi');
		expect((fetchMock.mock.calls[1]![1]!.headers as Headers).get('Accept')).toBe('application/x-ndjson, application/json;q=0.9');
	});

	it('loads the previous session when load-previous-session is set', async () => {
		localStorage.setItem(`kilasflow-chat:session:${location.origin}/webhook/history`, 'stored');
		fetchMock.mockResolvedValue(jsonResponse({ data: [] }));
		await element('<kilasflow-chat webhook-url="/webhook/history" mode="fullscreen" load-previous-session></kilasflow-chat>');
		await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledOnce());
		expect(JSON.parse(fetchMock.mock.calls[0]![1]!.body as string)).toEqual({ action: 'loadPreviousSession', sessionId: 'stored' });
	});

	it('takes the other options from .options, with attributes winning', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'ok' }));
		const chat = document.createElement('kilasflow-chat') as KilasFlowChatElement;
		chat.setAttribute('webhook-url', '/webhook/attr');
		chat.setAttribute('mode', 'fullscreen');
		chat.options = {
			webhookUrl: '/webhook/ignored',
			headers: { 'X-Tenant': 'acme' },
			initialMessages: ['Hi from options'],
			i18n: { title: 'From options', send: 'Kirim' }
		};
		document.body.append(chat);
		await settle();
		const root = chat.shadowRoot!;
		expect(root.querySelector('.kf-title')!.textContent).toBe('From options');
		expect(root.querySelector('.kf-send')!.getAttribute('aria-label')).toBe('Kirim');
		await chat.chat!.send('hi');
		expect(fetchMock.mock.calls[0]![0]).toBe('/webhook/attr');
		expect((fetchMock.mock.calls[0]![1]!.headers as Headers).get('X-Tenant')).toBe('acme');
	});

	it('takes over options set before the element was defined', async () => {
		const tag = 'kilasflow-chat-late';
		const early = document.createElement(tag) as KilasFlowChatElement;
		early.options = { webhookUrl: '/webhook/early', mode: 'fullscreen' };
		document.body.append(early);
		defineChatElement(tag);
		await settle();
		expect(early.chat).not.toBeNull();
		expect(early.shadowRoot!.querySelector<HTMLElement>('.kf-root')!.dataset.mode).toBe('fullscreen');
	});

	it('mounts nothing without a webhook URL, then mounts once one is set', async () => {
		const chat = await element('<kilasflow-chat mode="fullscreen"></kilasflow-chat>');
		expect(chat.chat).toBeNull();
		chat.setAttribute('webhook-url', '/webhook/late');
		await settle();
		expect(chat.chat).not.toBeNull();
	});

	it('logs, rather than throws, an unusable webhook URL', async () => {
		const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
		const chat = await element('<kilasflow-chat webhook-url="ftp://example.com"></kilasflow-chat>');
		expect(chat.chat).toBeNull();
		expect(error).toHaveBeenCalledOnce();
	});

	it('switches theme in place, keeping the conversation', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Kept' }));
		const chat = await element('<kilasflow-chat webhook-url="/webhook/t" mode="fullscreen"></kilasflow-chat>');
		await chat.chat!.send('hi');
		const handle = chat.chat;
		chat.setAttribute('theme', 'dark');
		await settle();
		expect(chat.chat).toBe(handle);
		expect(chat.shadowRoot!.querySelector<HTMLElement>('.kf-root')!.dataset.theme).toBe('dark');
		expect(chat.shadowRoot!.querySelectorAll('.kf-message:not(.kf-typing)')).toHaveLength(2);
	});

	it('remounts when another attribute changes, once for a burst of changes', async () => {
		const chat = await element('<kilasflow-chat webhook-url="/webhook/r" mode="fullscreen"></kilasflow-chat>');
		const first = chat.chat;
		chat.setAttribute('title', 'One');
		chat.setAttribute('subtitle', 'Two');
		await settle();
		expect(chat.chat).not.toBe(first);
		expect(chat.shadowRoot!.querySelector('.kf-title')!.textContent).toBe('One');
		expect(chat.shadowRoot!.querySelectorAll('.kf-root')).toHaveLength(1);
	});

	it('keeps the chat and its reply in progress when equal options are assigned again', async () => {
		let answer!: (response: Response) => void;
		let signal!: AbortSignal;
		fetchMock.mockImplementation((_url, init) => {
			signal = init!.signal!;
			return new Promise<Response>((resolve) => (answer = resolve));
		});
		const firstEvents: string[] = [];
		const secondEvents: string[] = [];
		const optionsFor = (events: string[]): Partial<ChatOptions> => ({
			webhookUrl: '/webhook/equal',
			mode: 'fullscreen',
			headers: { 'X-Tenant': 'acme' },
			metadata: { plan: 'pro', tags: ['a', 'b'] },
			i18n: { title: 'Support' },
			initialMessages: ['Hello'],
			onEvent: (event) => events.push(event.type),
			authToken: () => 'token-1'
		});
		const chat = document.createElement('kilasflow-chat') as KilasFlowChatElement;
		chat.options = optionsFor(firstEvents);
		document.body.append(chat);
		await settle();
		const handle = chat.chat!;
		const sending = handle.send('hi');
		await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledOnce());

		// A framework re-render: new objects, same content, new functions.
		chat.options = { ...optionsFor(secondEvents), authToken: () => 'token-2' };
		await settle();
		expect(chat.chat).toBe(handle);
		expect(signal.aborted).toBe(false);

		answer(jsonResponse({ output: 'Still here' }));
		await sending;
		const bubbles = [...chat.shadowRoot!.querySelectorAll('.kf-message:not(.kf-typing) .kf-bubble')].map((bubble) => bubble.textContent);
		expect(bubbles).toEqual(['Hello', 'hi', 'Still here']);
		// The newest handler receives what happens after the reassignment.
		expect(firstEvents).toEqual(['send']);
		expect(secondEvents).toEqual(['reply']);

		fetchMock.mockResolvedValue(jsonResponse({ output: 'ok' }));
		await handle.send('again');
		expect((fetchMock.mock.calls[1]![1]!.headers as Headers).get('Authorization')).toBe('Bearer token-2');
	});

	it('remounts when an option changes value', async () => {
		let signal!: AbortSignal;
		fetchMock.mockImplementation((_url, init) => {
			signal = init!.signal!;
			return new Promise<Response>(() => undefined);
		});
		const chat = document.createElement('kilasflow-chat') as KilasFlowChatElement;
		chat.options = { webhookUrl: '/webhook/changed', mode: 'fullscreen', metadata: { plan: 'pro' } };
		document.body.append(chat);
		await settle();
		const handle = chat.chat;
		void handle!.send('hi');
		await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledOnce());

		chat.options = { webhookUrl: '/webhook/changed', mode: 'fullscreen', metadata: { plan: 'free' } };
		await settle();
		expect(chat.chat).not.toBe(handle);
		expect(signal.aborted).toBe(true);
	});

	it('applies an options object changed in place and assigned again', async () => {
		const chat = document.createElement('kilasflow-chat') as KilasFlowChatElement;
		const opts: Partial<ChatOptions> = { webhookUrl: '/webhook/in-place', mode: 'fullscreen', i18n: { title: 'A' } };
		const title = () => chat.shadowRoot!.querySelector('.kf-title')!.textContent;
		chat.options = opts;
		document.body.append(chat);
		await settle();
		const first = chat.chat;
		expect(title()).toBe('A');

		// Equal content in a new object: the same chat.
		chat.options = { ...opts, i18n: { ...opts.i18n } };
		await settle();
		chat.options = opts;
		await settle();
		expect(chat.chat).toBe(first);

		// The object that is set, changed in place and assigned again.
		opts.i18n!.title = 'B';
		chat.options = opts;
		await settle();
		const second = chat.chat;
		expect(second).not.toBe(first);
		expect(title()).toBe('B');

		// A new object sharing a nested object that was changed in place: the
		// change is seen, though the element's own reference changed with it.
		const next = { ...opts };
		next.i18n!.title = 'C';
		chat.options = next;
		await settle();
		expect(chat.chat).not.toBe(second);
		expect(title()).toBe('C');
	});

	it('keeps its chat when moved, and tears it down when removed', async () => {
		const chat = await element('<kilasflow-chat webhook-url="/webhook/m" mode="fullscreen"></kilasflow-chat>');
		const handle = chat.chat;
		const elsewhere = document.body.appendChild(document.createElement('section'));
		elsewhere.append(chat);
		await settle();
		expect(chat.chat).toBe(handle);

		chat.remove();
		await settle();
		expect(chat.chat).toBeNull();
		expect(chat.shadowRoot!.childNodes).toHaveLength(0);
	});

	it('returns the existing definition for a name already defined', () => {
		expect(defineChatElement()).toBe(customElements.get('kilasflow-chat'));
	});
});

describe('sameOptions', () => {
	it('compares dates by their time', () => {
		expect(sameOptions({ metadata: { since: new Date(1000) } }, { metadata: { since: new Date(1000) } })).toBe(true);
		expect(sameOptions({ metadata: { since: new Date(1000) } }, { metadata: { since: new Date(2000) } })).toBe(false);
		expect(sameOptions({ metadata: { since: new Date(Number.NaN) } }, { metadata: { since: new Date(Number.NaN) } })).toBe(true);
		expect(sameOptions({ metadata: { since: new Date(1000) } }, { metadata: { since: {} } })).toBe(false);
		// A look-alike that only claims to be a date is not one.
		const fake = { [Symbol.toStringTag]: 'Date' };
		expect(sameOptions({ metadata: { since: fake } }, { metadata: { since: new Date(0) } })).toBe(false);
	});

	it('compares plain objects and dates from another realm by content', () => {
		// An iframe's window is a realm of its own, with its own Object and Date.
		const frame = document.body.appendChild(document.createElement('iframe'));
		const realm = frame.contentWindow as unknown as { Object: ObjectConstructor; Array: ArrayConstructor; Date: DateConstructor };
		const foreign = new realm.Object() as Record<string, unknown>;
		foreign.plan = 'pro';
		foreign.tags = realm.Array.of('a');
		foreign.since = new realm.Date(5);
		expect(Object.getPrototypeOf(foreign)).not.toBe(Object.prototype);
		expect(foreign.since).not.toBeInstanceOf(Date);
		expect(sameOptions({ metadata: foreign }, { metadata: { plan: 'pro', tags: ['a'], since: new Date(5) } })).toBe(true);
		expect(sameOptions({ metadata: foreign }, { metadata: { plan: 'free', tags: ['a'], since: new Date(5) } })).toBe(false);
	});

	it('compares class instances and maps by identity', () => {
		class Box {
			constructor(readonly value: number) {}
		}
		const box = new Box(1);
		expect(sameOptions({ metadata: { box } }, { metadata: { box } })).toBe(true);
		expect(sameOptions({ metadata: { box } }, { metadata: { box: new Box(1) } })).toBe(false);
		expect(sameOptions({ metadata: { map: new Map() } }, { metadata: { map: new Map() } })).toBe(false);
	});
});
