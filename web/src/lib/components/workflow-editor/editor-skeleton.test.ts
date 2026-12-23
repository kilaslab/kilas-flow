import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import CanvasSkeleton from './canvas-skeleton.svelte';
import EditorSkeleton from './editor-skeleton.svelte';

/**
 * FEAT-zhdxc4 AC4: the editor loads behind a skeleton of itself, not a line
 * of text. SSR needs no DOM, as in `webhook-address.test.ts`; the browser
 * half (the skeleton shows, the swap shifts nothing, the sheen stands still
 * under reduced motion) is e2e/tests/skeletons.spec.ts.
 */
function html(markup: string): string {
	return markup.replace(/<!--.*?-->/g, '');
}

const source = (path: string) => readFileSync(fileURLToPath(new URL(path, import.meta.url)), 'utf8');

/** The class lists of every element in `markup`. */
const classLists = (markup: string) => [...markup.matchAll(/class="([^"]*)"/g)].map((match) => match[1].split(/\s+/));

describe('the editor skeleton', () => {
	const markup = html(render(EditorSkeleton).body);

	it('is marked busy and keeps the loading sentence for screen readers only', () => {
		expect(markup).toContain('data-testid="editor-skeleton"');
		expect(markup).toContain('aria-busy="true"');
		expect(markup).toMatch(/<p role="status" class="sr-only">Loading workflow editor…<\/p>/);
		// The sentence is the only text: every block is hidden from the accessibility tree.
		const visibleText = markup.replace(/<p role="status"[^>]*>.*?<\/p>/, '').replace(/<[^>]*>/g, '').trim();
		expect(visibleText).toBe('');
	});

	it('has the loaded editor’s 40 px toolbar row and a canvas that fills the rest', () => {
		const lists = classLists(markup);
		const toolbar = lists.find((list) => list.includes('h-10'));
		expect(toolbar).toEqual(expect.arrayContaining(['flex', 'h-10', 'shrink-0', 'border-b', 'border-border', 'bg-card', 'px-2']));
		const canvas = lists.find((list) => list.includes('bg-(--kf-canvas)'));
		expect(canvas).toEqual(expect.arrayContaining(['min-h-0', 'flex-1']));
		// The same row the editor draws: workflow-editor.svelte's header carries these classes.
		const editor = source('./workflow-editor.svelte');
		expect(editor).toContain('<header class="flex h-10 shrink-0 items-center gap-1 overflow-x-auto border-b border-border bg-card px-2');
		// On a phone both are two rows high.
		expect(toolbar).toContain('max-sm:h-19');
		expect(editor).toContain("{header ? 'max-sm:h-19 ");
	});

	it('draws its toolbar controls at the controls’ own sizes, in the one skeleton style', () => {
		const blocks = classLists(markup).filter((list) => list.includes('kf-skeleton'));
		expect(blocks.length).toBeGreaterThan(10);
		// 28 px buttons (h-7 / size-7) and the 24 px back link.
		expect(blocks.filter((list) => list.includes('size-7') || list.includes('h-7')).length).toBeGreaterThanOrEqual(9);
		expect(blocks.some((list) => list.includes('size-6'))).toBe(true);
		for (const list of blocks) {
			expect(list).not.toContain('animate-pulse');
			expect(list.some((token) => token.startsWith('bg-'))).toBe(false);
		}
	});

	it('holds no place for an inspector, which is closed when the editor opens', () => {
		expect(markup).not.toContain('--kf-inspector-w');
		expect(markup).not.toContain('border-l');
	});

	it('replaces the editor page’s loading text', () => {
		const page = source('../../../routes/(dashboard)/app/workflows/[id]/+page.svelte');
		const pending = page.slice(page.indexOf('{#if nodeTypes.isPending'), page.indexOf('{:else if (workflow.isError'));
		expect(pending).toContain('<EditorSkeleton />');
		expect(pending).not.toContain('m.workflows_editor_loading()');
	});
});

describe('the canvas skeleton', () => {
	it('draws three faint step tiles at the canvas node size', () => {
		const markup = html(render(CanvasSkeleton, { props: {} }).body);
		const tiles = classLists(markup).filter((list) => list.includes('size-(--kf-node-size)'));
		expect(tiles).toHaveLength(3);
		for (const tile of tiles) expect(tile).toContain('kf-skeleton');
		expect(markup).toContain('var(--kf-grid-dot)');
	});

	it('says what is loading only when given a sentence, and is busy only then', () => {
		const quiet = html(render(CanvasSkeleton, { props: {} }).body);
		expect(quiet).not.toContain('role="status"');
		expect(quiet).not.toContain('aria-busy');
		const said = html(render(CanvasSkeleton, { props: { label: 'Loading the graph', testid: 'graph' } }).body);
		expect(said).toContain('<p role="status" class="sr-only">Loading the graph</p>');
		expect(said).toContain('aria-busy="true"');
		expect(said).toContain('data-testid="graph"');
	});

	it('stands in for an execution’s graph while it loads', () => {
		const trace = source('./execution-trace.svelte');
		expect(trace).not.toMatch(/<p[^>]*>\{m\.executions_loading_graph\(\)\}<\/p>/);
		expect(trace.match(/<CanvasSkeleton class="h-full" testid="execution-graph-skeleton" label=\{m\.executions_loading_graph\(\)\} \/>/g)).toHaveLength(2);
	});
});
