import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { Node } from '#lib/api/generated/models/index.js';

import UnsupportedSummary from './unsupported-summary.svelte';

/**
 * The panel an imported placeholder shows in place of its parameters.
 *
 * The placeholder's parameters are the capsule an export needs to give the
 * original node back, so the panel says what the node was, offers a way to
 * put a real node in its place, and shows the capsule as text nobody can
 * edit. These pin each of those, and that the way out is not offered where
 * the workflow cannot be changed.
 */

function placeholder(parameters: Record<string, unknown>): Node {
	return { id: 'n1', name: 'Mystery', type: 'kilasflow.unsupported', typeVersion: 2, position: { x: 0, y: 0 }, parameters } as unknown as Node;
}

function html(node: Node, extra: Record<string, unknown> = {}): string {
	return render(UnsupportedSummary, { props: { node, ...extra } }).body;
}

const capsule = {
	originalType: 'n8n-nodes-base.noSuchNode',
	originalTypeVersion: 3,
	original: { id: 'abc', name: 'Mystery', type: 'n8n-nodes-base.noSuchNode', parameters: { url: 'https://example.test/hook', retries: 4 } }
};

describe('unsupported summary', () => {
	it('names the original type and its version', () => {
		const body = html(placeholder(capsule));
		expect(body).toContain('data-unsupported-origin');
		expect(body).toContain('n8n-nodes-base.noSuchNode');
		expect(body).toContain('version 3');
	});

	it('names the type alone when the version is missing', () => {
		const body = html(placeholder({ originalType: 'n8n-nodes-base.noSuchNode' }));
		expect(body).toContain('n8n-nodes-base.noSuchNode');
	});

	it('falls back to the generic explanation when the capsule has no type', () => {
		const withType = html(placeholder(capsule));
		const without = html(placeholder({}));
		expect(without).toContain('data-unsupported-origin');
		expect(without).not.toContain('n8n-nodes-base');
		expect(without).not.toBe(withType);
	});

	it('offers Replace only with a handler and an editable workflow', () => {
		const onReplace = () => {};
		expect(html(placeholder(capsule), { onReplace })).toContain('data-testid="replace-node"');
		expect(html(placeholder(capsule), { onReplace, readOnly: true })).not.toContain('data-testid="replace-node"');
		expect(html(placeholder(capsule))).not.toContain('data-testid="replace-node"');
	});

	it("shows the original node's own settings as read-only text, not fields", () => {
		const body = html(placeholder(capsule));
		expect(body).toContain('data-unsupported-original');
		expect(body).toContain('https://example.test/hook');
		expect(body).toContain('"retries": 4');
		// Only the settings: the id the capsule carries is not repeated.
		expect(body).not.toContain('"abc"');
		expect(body).not.toMatch(/<input|<textarea/);
	});

	it('shows the whole capsule when the original node had no settings', () => {
		const body = html(placeholder({ ...capsule, original: { id: 'abc', type: 'n8n-nodes-base.noSuchNode', parameters: {} } }));
		expect(body).toContain('"abc"');
	});

	it('shows no original block when the capsule is missing', () => {
		expect(html(placeholder({ originalType: 'x' }))).not.toContain('data-unsupported-original');
	});
	it('reads an older capsule kept as a JSON string, and shows one that does not parse as it is', () => {
		const stringly = html(placeholder({ ...capsule, original: JSON.stringify(capsule.original) }));
		expect(stringly).toContain('https://example.test/hook');
		expect(stringly).not.toContain('"abc"');
		const broken = html(placeholder({ ...capsule, original: '{not json' }));
		expect(broken).toContain('{not json');
	});
});
