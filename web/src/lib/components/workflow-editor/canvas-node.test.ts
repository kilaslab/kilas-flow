import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { Definition, Document } from '#lib/api/generated/models/index.js';
import { readAppCss } from '#lib/design-system/app-css.js';
import { documentFromCanvas } from '#lib/workflow-editor/document.js';
import type { NodeRunView } from '#lib/workflow-editor/execution.js';

import CanvasNodeHarness from './canvas-node-harness.svelte';

// FEAT-xj5tv6 AC5: brand logos keep their real colours, red ones included, so
// a node in an error state must say so without its hue: a mark with a sign in
// it and words a screen reader gets. A healthy red logo has neither. What the
// browser paints (the ring, the corners) is in e2e/tests/brand-error-state.spec.ts.

const gmail: Definition = {
	type: 'kilasflow.gmail',
	version: 1,
	displayName: 'Gmail',
	category: 'Communication',
	group: ['output'],
	source: 'builtin',
	icon: { light: 'builtin:mail' },
	iconColor: '#EA4335',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

const document: Document = {
	id: 'wf',
	schemaVersion: 1,
	name: 'Red logo',
	nodes: [{ id: 'mail', name: 'Read order', type: 'kilasflow.gmail', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} }],
	connections: [],
	settings: {}
};

/** One Gmail tile as the canvas draws it. */
function tile(options: { problem?: string; run?: NodeRunView; replay?: boolean } = {}): string {
	const { nodes } = documentFromCanvas(document, [gmail], options.problem ? [{ nodeID: 'mail', message: options.problem }] : []);
	const html = render(CanvasNodeHarness, { props: { nodes, runs: options.run ? { mail: options.run } : {}, replay: options.replay } }).body;
	expect(html).toContain('data-brand-mark="gmail"');
	return html.replace(/<!--.*?-->/g, '');
}

const mark = (html: string) => /<span[^>]*data-invalid-mark="mail"[^>]*>([^<]*)<\/span>/.exec(html);
const badge = (html: string) => /<span[^>]*data-run-badge="(\w+)"[^>]*aria-label="([^"]*)"[^>]*>\s*<svg/.exec(html)?.slice(1, 3) ?? null;
const name = (html: string) => /<div[^>]*data-id="mail"[^>]*aria-label="([^"]*)"/.exec(html)?.[1];

describe('a node with a red logo says it is in error without relying on red', () => {
	it('shows nothing on a healthy node, on either canvas', () => {
		for (const html of [tile(), tile({ replay: true })]) {
			expect(mark(html)).toBeNull();
			expect(badge(html)).toBeNull();
			expect(html).not.toMatch(/data-invalid|data-run-state="error"/);
			expect(name(html)).toBe('Read order');
		}
	});

	it('marks a failed node with the error badge and its name, on both canvases', () => {
		for (const replay of [false, true]) {
			const html = tile({ run: { status: 'failed' }, replay });
			expect(badge(html), replay ? 'replay' : 'editor').toEqual(['error', 'Failed']);
			// The ring hangs off this attribute.
			expect(html).toContain('data-run-state="error"');
		}
	});

	it('marks an invalid node with a "!" and says why in its name', () => {
		const html = tile({ problem: 'Message ID is required' });
		expect(mark(html)?.[1].trim()).toBe('!');
		expect(mark(html)?.[0]).toContain('-right-1');
		expect(name(html)).toBe('Read order: Message ID is required');
	});

	it('keeps the "!" of an invalid node beside the badge of its last run, in the free corner', () => {
		for (const run of [{ status: 'succeeded', items: 1 }, { status: 'failed' }] satisfies NodeRunView[]) {
			const html = tile({ problem: 'Message ID is required', run });
			expect(badge(html), run.status).not.toBeNull();
			expect(mark(html)?.[1].trim(), run.status).toBe('!');
			expect(mark(html)?.[0], run.status).toContain('-left-1');
			expect(mark(html)?.[0], run.status).not.toContain('-right-1');
		}
	});

	it('draws the error ring as a solid outline of its own, not as a recoloured border', () => {
		const css = readAppCss();
		const ring = /([^{}]*\[data-run-state='error'\] > \.kf-node-tile::after[^{}]*)\{([^}]*)\}/.exec(css);
		expect(ring?.[2]).toMatch(/outline:\s*2px solid/);
	});
});

// What a hub says used to be printed over the names of its slots.
describe('a node with slots under it', () => {
	const hub: Definition = {
		...gmail,
		type: 'kilasflow.openAi',
		displayName: 'OpenAI',
		subtitle: '{{ $parameter.resource }}: {{ $parameter.operation }}',
		inputs: [{ name: 'main', kind: 'main' }, { name: 'tools', kind: 'ai_tool', displayName: 'Tools' }]
	};
	const { nodes } = documentFromCanvas(
		{ ...document, nodes: [{ id: 'mail', name: 'Write', type: hub.type, typeVersion: 1, position: { x: 0, y: 0 }, parameters: { resource: 'text', operation: 'message' } }] },
		[hub]
	);

	it('carries its second line and the run caption in the tile, on both canvases', () => {
		for (const replay of [false, true]) {
			const html = render(CanvasNodeHarness, { props: { nodes, runs: { mail: { status: 'succeeded', items: 2, runs: 2 } }, replay } }).body.replace(/<!--.*?-->/g, '');
			const tileEnd = html.indexOf('</div>', html.indexOf('kf-node-tile'));
			const inside = (part: string) => {
				expect(html.split(part), `${part}, replay ${replay}`).toHaveLength(2);
				return html.indexOf(part) < tileEnd;
			};
			expect(inside('data-node-subtitle')).toBe(true);
			expect(inside('data-run-caption="mail"')).toBe(true);
			expect(html).toContain('text: message');
		}
	});
});
