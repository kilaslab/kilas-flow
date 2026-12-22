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

const ABSENT: WebhookAddress[] = [{ kind: 'needs-path' }, { kind: 'needs-save' }, { kind: 'loading', urlLength: 65, live: false }, { kind: 'unavailable' }, { kind: 'unbound' }];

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
		for (const address of ABSENT) {
			const markup = html(address);

			expect(markup).not.toContain('data-testid="webhook-url"');
			expect(markup).not.toContain('Copy URL');
			expect(markup).not.toContain('/webhook/');
		}
	});

	it('gives each state its own sentence', () => {
		const sentences = ABSENT.map((address) => html(address).replace(/<[^>]*>/g, '').trim());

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
		const markup = html({ kind: 'loading', urlLength: 45, live: false });

		expect(markup).toContain('<p role="status" class="sr-only">Looking up the public URL…</p>');
		expect(markup).toContain('data-testid="webhook-address-skeleton"');
		// The URL row holds as much text as the address will, set like it (so it
		// wraps to as many lines), beside the copy button's box; then the live
		// line's own sentence. None of it is visible or read out.
		expect(markup).toContain(`<span class="invisible">${'0'.repeat(45)}</span>`);
		expect(markup).toMatch(/class="kf-skeleton block h-7 w-22 shrink-0 rounded-md"/);
		expect(markup).toMatch(/<span aria-hidden="true" class="kf-skeleton[^"]*"><span class="size-1.5 shrink-0"><\/span><span class="invisible">Not live yet/);
		expect(html({ kind: 'loading', urlLength: 45, live: true })).toMatch(/<span class="invisible">Live/);
		const ready = html({ kind: 'ready', url: 'https://flow.example.com/webhook/abc123', live: false });
		const url = /<code class="([^"]*)" data-testid="webhook-url"/.exec(ready)![1].split(' ');
		const block = /class="([^"]*)"><span class="invisible">0/.exec(markup)![1].split(' ');
		for (const setting of ['min-w-0', 'flex-1', 'break-all', 'border', 'px-1', 'py-1', 'font-mono', 'text-2xs', 'leading-4']) {
			expect(url, setting).toContain(setting);
			expect(block, setting).toContain(setting);
		}
	});
});
