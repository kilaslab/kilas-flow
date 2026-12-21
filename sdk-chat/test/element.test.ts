// @vitest-environment jsdom

import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

import { defineChatElement, type KilasFlowChatElement } from '../src/custom-element.js';
import { jsonResponse } from './helpers.js';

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
		const chat = await element('<kilasflow-chat webhook-url="/webhook/a" mode="fullscreen" streaming="false" show-welcome-screen="false"></kilasflow-chat>');
		expect(chat.shadowRoot!.querySelector<HTMLElement>('.kf-welcome')).toBeNull();
		await chat.chat!.send('hi');
		expect((fetchMock.mock.calls[0]![1]!.headers as Headers).get('Accept')).toBe('application/json');

		chat.setAttribute('streaming', '');
		await settle();
		await chat.chat!.send('hi');
		expect((fetchMock.mock.calls[1]![1]!.headers as Headers).get('Accept')).toContain('ndjson');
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
