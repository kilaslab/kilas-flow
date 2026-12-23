// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { defaultI18n, indonesianI18n } from '../src/i18n.js';
import { mountHostedChat, parseHostedConfig } from '../src/hosted-page.js';
import { jsonResponse } from './helpers.js';

let fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;

beforeEach(() => {
	fetchMock = vi.fn<typeof fetch>();
	vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
	document.head.replaceChildren();
	document.body.replaceChildren();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	localStorage.clear();
});

/** The page the server renders, with `config` as the JSON document's text. */
function page(config: string | null): HTMLElement {
	const container = document.createElement('div');
	container.id = 'kilasflow-chat';
	document.body.append(container);
	if (config !== null) {
		const script = document.createElement('script');
		script.type = 'application/json';
		script.id = 'kilasflow-chat-config';
		script.textContent = config;
		document.body.append(script);
	}
	return container;
}

/** The chat's host inside the container, or the container's own error shadow. */
function chatRoot(container: HTMLElement): ShadowRoot | null {
	return container.querySelector('[data-kilasflow-chat]')?.shadowRoot ?? null;
}

describe('parseHostedConfig', () => {
	it('reads every field the server writes', () => {
		const result = parseHostedConfig(
			JSON.stringify({
				webhookUrl: '/webhook/abc/chat',
				mode: 'fullscreen',
				showWelcomeScreen: true,
				loadPreviousSession: true,
				initialMessages: ['Hi', 'There'],
				i18n: { title: 'Help', subtitle: 'Ask away', inputPlaceholder: 'Type…', getStarted: 'Go', unknownKey: 'x' },
				allowFileUploads: true,
				allowedFilesMimeTypes: 'image/*',
				streaming: true,
				customCss: '.kf-title { color: red; }',
				credentials: 'same-origin'
			})
		);
		expect(result).toEqual({
			ok: true,
			options: {
				webhookUrl: '/webhook/abc/chat',
				mode: 'fullscreen',
				credentials: 'same-origin',
				i18n: { title: 'Help', subtitle: 'Ask away', inputPlaceholder: 'Type…', getStarted: 'Go' },
				showWelcomeScreen: true,
				loadPreviousSession: true,
				streaming: true,
				allowFileUploads: true,
				allowedFilesMimeTypes: 'image/*',
				customCss: '.kf-title { color: red; }',
				initialMessages: ['Hi', 'There']
			}
		});
	});

	it('puts its own words in the language the browser asks for and leaves the author\'s', () => {
		// What internal/webhook/chat.go writes for an author who set only a subtitle.
		const config = JSON.stringify({
			webhookUrl: '/webhook/a',
			i18n: { title: 'Chat', subtitle: 'Ask about your order', inputPlaceholder: 'Write a message…', getStarted: 'Start chatting' }
		});
		const read = (languages: string[]) => {
			const result = parseHostedConfig(config, languages);
			return result.ok ? result.options.i18n : {};
		};
		expect(read(['id-ID', 'en'])).toEqual({ ...indonesianI18n, subtitle: 'Ask about your order' });
		for (const languages of [['en-GB', 'id'], ['fr'], []]) {
			expect(read(languages)).toEqual({
				title: 'Chat',
				subtitle: 'Ask about your order',
				inputPlaceholder: 'Write a message…',
				getStarted: 'Start chatting'
			});
		}
	});

	it('translates every string there is, with its placeholders', () => {
		expect(Object.keys(indonesianI18n).sort()).toEqual(Object.keys(defaultI18n).sort());
		for (const key of Object.keys(defaultI18n) as (keyof typeof defaultI18n)[]) {
			const placeholders = (text: string) => (text.match(/\{\w+\}/g) ?? []).sort();
			expect(placeholders(indonesianI18n[key]), key).toEqual(placeholders(defaultI18n[key]));
		}
	});

	it('falls back to defaults for fields of the wrong type', () => {
		const result = parseHostedConfig(
			JSON.stringify({
				webhookUrl: '/webhook/a',
				mode: 'sideways',
				showWelcomeScreen: 'yes',
				streaming: 1,
				initialMessages: ['ok', 42, null],
				i18n: { title: 7, subtitle: 'kept' },
				customCss: { color: 'red' },
				credentials: 'everything'
			})
		);
		expect(result).toEqual({
			ok: true,
			options: {
				webhookUrl: '/webhook/a',
				mode: 'fullscreen',
				credentials: 'same-origin',
				i18n: { subtitle: 'kept' },
				initialMessages: ['ok']
			}
		});
	});

	it.each([
		[null, 'The page has no chat configuration.'],
		['   ', 'The page has no chat configuration.'],
		['{"webhookUrl": "/webhook/a"', 'The chat configuration is not valid JSON.'],
		['["/webhook/a"]', 'The chat configuration is not a JSON object.'],
		['{"mode": "fullscreen"}', 'The chat configuration has no usable webhookUrl.'],
		['{"webhookUrl": 42}', 'The chat configuration has no usable webhookUrl.'],
		['{"webhookUrl": "javascript:alert(1)"}', 'The chat configuration has no usable webhookUrl.']
	])('refuses %j', (text, reason) => {
		expect(parseHostedConfig(text)).toEqual({ ok: false, reason });
	});
});

describe('mountHostedChat', () => {
	it('mounts a full-page chat that sends with the page origin credentials', async () => {
		fetchMock.mockResolvedValue(jsonResponse({ output: 'Halo!' }));
		const container = page(JSON.stringify({ webhookUrl: '/webhook/abc/chat', mode: 'fullscreen', i18n: { title: 'Toko' } }));
		mountHostedChat(document);
		const root = chatRoot(container)!;
		expect(root.querySelector<HTMLElement>('.kf-root')!.dataset.mode).toBe('fullscreen');
		expect(root.querySelector('.kf-title')!.textContent).toBe('Toko');
		// The chat is the page here, so its title is the page's heading.
		expect(root.querySelector('.kf-title')!.tagName).toBe('H1');
		// The container is given the viewport, whatever the page's CSS says.
		expect(document.head.querySelector('style')!.textContent).toContain('#kilasflow-chat');

		const input = root.querySelector('textarea')!;
		input.value = 'Halo';
		input.dispatchEvent(new Event('input'));
		root.querySelector('form')!.requestSubmit();
		await vi.waitFor(() => expect(root.querySelectorAll('.kf-message[data-role="bot"]')).toHaveLength(1));
		expect(fetchMock.mock.calls[0]![0]).toBe('/webhook/abc/chat');
		expect(fetchMock.mock.calls[0]![1]!.credentials).toBe('same-origin');
	});

	it('applies the custom CSS inside the chat', () => {
		const container = page(JSON.stringify({ webhookUrl: '/webhook/a', customCss: '.kf-header { display: none; }' }));
		mountHostedChat(document);
		const styles = [...chatRoot(container)!.querySelectorAll('style')];
		expect(styles.at(-1)!.textContent).toBe('.kf-header { display: none; }');
	});

	it.each([
		['bad JSON', '{oops'],
		['a missing webhookUrl', '{"mode":"fullscreen"}'],
		['no configuration', null]
	])('shows a visible error for %s, without throwing', (_, config) => {
		const container = page(config);
		expect(() => mountHostedChat(document)).not.toThrow();
		const alert = container.shadowRoot!.querySelector('[role="alert"]')!;
		expect(alert.querySelector('h1')!.textContent).toBe('This chat is unavailable');
		expect(alert.textContent).toMatch(/configuration/);
		expect(chatRoot(container)).toBeNull();
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('never echoes a broken configuration into the page', () => {
		const container = page('<img src=x onerror="alert(1)">');
		mountHostedChat(document);
		expect(container.shadowRoot!.querySelector('img')).toBeNull();
		expect(container.shadowRoot!.textContent).not.toContain('onerror');
	});

	it('logs and does nothing when the page has no container', () => {
		const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
		expect(() => mountHostedChat(document)).not.toThrow();
		expect(error).toHaveBeenCalledOnce();
	});

	it('says which language the page is in', () => {
		const container = page('{"webhookUrl":"/webhook/a"}');
		mountHostedChat(document, ['id']);
		expect(document.documentElement.lang).toBe('id');
		expect(chatRoot(container)?.querySelector('textarea')?.placeholder).toBe(indonesianI18n.inputPlaceholder);
	});
});
