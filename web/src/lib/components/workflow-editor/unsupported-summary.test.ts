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

	describe('with what the importer stored', () => {
		const explained = {
			...capsule,
			reason: 'KilasFlow has no equivalent of the n8n node "n8n-nodes-base.noSuchNode".',
			replacement: 'Call its API with the HTTP Request node (kilasflow.httpRequest).',
			replacementType: 'kilasflow.httpRequest'
		};

		it('says what the node was, then why it cannot run, in the importer\'s words', () => {
			const body = html(placeholder(explained));
			expect(body).toContain('data-unsupported-reason');
			expect(body).toContain('KilasFlow has no equivalent of the n8n node "n8n-nodes-base.noSuchNode".');
			// The stored reason replaces the generic "no equivalent" line, which
			// is wrong for a node refused on purpose or for one setting.
			expect(body).toContain('This was the n8n node n8n-nodes-base.noSuchNode, version 3.');
			expect(body).not.toContain('so the import kept it as a placeholder');
		});

		it('shows a refusal clause as a sentence', () => {
			const body = html(placeholder({ ...capsule, reason: 'this Slack node is version 1, which KilasFlow does not read' }));
			expect(body).toContain('This Slack node is version 1, which KilasFlow does not read.');
		});

		it('shows the suggested replacement under its own heading', () => {
			const body = html(placeholder(explained));
			expect(body).toMatch(/<h3[^>]*>Suggested replacement<\/h3>/);
			expect(body).toContain('Call its API with the HTTP Request node (kilasflow.httpRequest).');
		});

		it('says the picker opens on the suggested node only when the editor can offer it', () => {
			const onReplace = () => {};
			const offered = html(placeholder(explained), { onReplace, suggestedReplacement: 'HTTP Request' });
			expect(offered).toContain('The node picker opens with HTTP Request first');
			// Not offered here (an embed's narrower catalogue): the generic hint,
			// and the importer's sentence is still shown as advice.
			const notOffered = html(placeholder(explained), { onReplace });
			expect(notOffered).not.toContain('opens with');
			expect(notOffered).toContain('Pick a node to put in its place.');
			expect(notOffered).toContain('data-unsupported-replacement');
		});

		it('names the hint as the Replace button\'s description', () => {
			const body = html(placeholder(explained), { onReplace: () => {} });
			const described = /data-testid="replace-node"[^>]*aria-describedby="([^"]+)"|aria-describedby="([^"]+)"[^>]*data-testid="replace-node"/.exec(body);
			expect(described).not.toBeNull();
			const id = described![1] ?? described![2];
			expect(body).toContain(`id="${id}"`);
		});

		it('keeps the advice but offers no Replace where the workflow cannot change', () => {
			const body = html(placeholder(explained), { onReplace: () => {}, readOnly: true, suggestedReplacement: 'HTTP Request' });
			expect(body).toContain('data-unsupported-replacement');
			expect(body).not.toContain('data-testid="replace-node"');
		});

		it('shows no suggestion section when the importer had none', () => {
			const body = html(placeholder({ ...capsule, reason: 'KilasFlow has no equivalent of the n8n node "x".' }), { onReplace: () => {} });
			expect(body).toContain('data-unsupported-reason');
			expect(body).not.toContain('data-unsupported-replacement');
			expect(body).not.toContain('Suggested replacement');
		});

		it('names its ids by reference safely, whatever the imported node id holds', () => {
			// n8n ids are kept as imported, and one may hold a space; an id
			// reference is a space-separated list, so it must not be built
			// from the node id.
			const spaced = { ...placeholder(explained), id: 'node with spaces' } as Node;
			const body = html(spaced, { onReplace: () => {} });
			const references = [...body.matchAll(/aria-(?:labelledby|describedby)="([^"]*)"/g)].map((match) => match[1]);
			expect(references).toHaveLength(3);
			const ids = new Set([...body.matchAll(/\sid="([^"]*)"/g)].map((match) => match[1]));
			for (const reference of references) {
				expect(reference).not.toMatch(/\s/);
				expect(reference).not.toContain('node with spaces');
				expect(ids.has(reference)).toBe(true);
			}
			expect(new Set(references).size).toBe(3);
		});

		it('still has no field to edit', () => {
			expect(html(placeholder(explained), { onReplace: () => {} })).not.toMatch(/<input|<textarea|<select|contenteditable/);
		});
	});
});
