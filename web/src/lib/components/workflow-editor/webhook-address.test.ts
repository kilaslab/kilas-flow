import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { WebhookAddress } from '#lib/workflow-editor/webhook-address.js';

import WebhookAddressView from './webhook-address.svelte';

/**
 * Each answer the panel can be in, rendered on its own.
 *
 * `properties-panel.test.ts` covers how the panel reaches these; this pins
 * what each one says, including the ones the panel test cannot seed a cache
 * for. SSR needs no DOM, as in `property-field.test.ts`.
 */
function html(address: WebhookAddress, onRetry?: () => void, endpoint?: boolean): string {
	const rendered = render(WebhookAddressView, { props: { address, onRetry, endpoint } });
	return rendered.body.replace(/<!--.*?-->/g, '');
}

const ABSENT = ['needs-path', 'needs-save', 'loading', 'unavailable', 'unbound'] as const;

describe('a ready address', () => {
	const ready: WebhookAddress = { kind: 'ready', url: 'https://flow.example.com/webhook/abc123', live: true };

	it('renders the URL as selectable text beside a copy button', () => {
		const markup = html(ready);

		expect(markup).toContain('data-testid="webhook-url"');
		expect(markup).toContain('>https://flow.example.com/webhook/abc123<');
		expect(markup).toContain('select-all');
		expect(markup).toContain('Copy URL');
	});

	it('names the address of an API endpoint the endpoint URL, and of a webhook the webhook URL', () => {
		expect(html(ready)).toContain('Webhook URL');
		expect(html(ready)).not.toContain('Endpoint URL');
		const endpoint = html(ready, undefined, true);
		expect(endpoint).toContain('Endpoint URL');
		expect(endpoint).not.toContain('Webhook URL');
		expect(html({ kind: 'needs-save' }, undefined, true)).toContain('Endpoint URL');
	});

	it('says whether it answers yet', () => {
		expect(html(ready)).toContain('Live');
		expect(html({ ...ready, live: false })).toContain('Not live yet');
		expect(html({ ...ready, live: false })).toContain('activated');
	});
});

describe('an address that is not there', () => {
	it('never renders a URL or a copy button', () => {
		for (const kind of ABSENT) {
			const markup = html({ kind });

			expect(markup).not.toContain('data-testid="webhook-url"');
			expect(markup).not.toContain('Copy URL');
			expect(markup).not.toContain('/webhook/');
		}
	});

	it('gives each state its own sentence', () => {
		const sentences = ABSENT.map((kind) => html({ kind }).replace(/<[^>]*>/g, '').trim());

		expect(new Set(sentences).size).toBe(sentences.length);
	});

	it('offers a retry after a failed lookup, and only then', () => {
		expect(html({ kind: 'unavailable' }, () => {})).toContain('Try again');
		expect(html({ kind: 'unavailable' })).not.toContain('Try again');
		expect(html({ kind: 'unbound' }, () => {})).not.toContain('Try again');
	});
});

describe('an address being looked up', () => {
	it('holds the ready answer’s rows in skeleton blocks and says what it is doing to screen readers only', () => {
		const markup = html({ kind: 'loading' });

		expect(markup).toContain('<p role="status" class="sr-only">Looking up the public URL…</p>');
		expect(markup).toContain('data-testid="webhook-address-skeleton"');
		// The URL row at the copy button's 28 px, then the 16 px live line.
		expect(markup).toMatch(/class="kf-skeleton block h-7 min-w-0 flex-1 rounded"/);
		expect(markup).toMatch(/class="kf-skeleton block h-7 w-20 shrink-0 rounded-md"/);
		expect(markup).toMatch(/class="kf-skeleton block h-4 w-28 rounded-sm"/);
	});
});
