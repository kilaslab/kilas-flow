import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { render } from 'svelte/server';
import { afterEach, describe, expect, it } from 'vitest';

import { RAIL_WIDTH_DEFAULT, railWidth } from '#lib/workflow-editor/rail-width.svelte.js';

import ExecutionDetailSkeleton from './execution-detail-skeleton.svelte';

/**
 * FEAT-zhdxc4 AC4: an execution loads behind a skeleton shaped like the run
 * it stands for. The browser half is e2e/tests/skeletons.spec.ts.
 */
const html = () => render(ExecutionDetailSkeleton).body.replace(/<!--.*?-->/g, '');
const source = (path: string) => readFileSync(fileURLToPath(new URL(path, import.meta.url)), 'utf8');
const classLists = (markup: string) => [...markup.matchAll(/class="([^"]*)"/g)].map((match) => match[1]);

afterEach(() => {
	railWidth.px = RAIL_WIDTH_DEFAULT;
});

describe('the execution detail skeleton', () => {
	it('is marked busy and keeps the loading sentence for screen readers only', () => {
		const markup = html();
		expect(markup).toContain('data-testid="execution-detail-skeleton"');
		expect(markup).toContain('aria-busy="true"');
		expect(markup).toContain('<p role="status" class="sr-only">Loading execution…</p>');
		const visibleText = markup.replace(/<p role="status"[^>]*>.*?<\/p>/, '').replace(/<[^>]*>/g, '').trim();
		expect(visibleText).toBe('');
	});

	it('lays out its trace grid with the loaded trace’s own classes', () => {
		const lists = classLists(html());
		const trace = source('../workflow-editor/execution-trace.svelte');
		const grid = lists.find((list) => list.includes('lg:grid-cols-'));
		expect(grid).toBe('grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]');
		expect(trace).toContain(`<div class="${grid}" style="--rail: {railWidth.px}px">`);
		const canvasBox = lists.find((list) => list.includes('h-[34rem]'));
		expect(canvasBox).toBe('flex h-[34rem] flex-col overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[34rem]');
		expect(trace).toContain(`cn('${canvasBox}', canvasClass)`);
	});

	it('gives the node rail the user’s own width', () => {
		railWidth.px = 480;
		expect(html()).toContain('--rail: 480px');
	});

	it('draws the heading row at the height of its buttons and the three run figures', () => {
		const lists = classLists(html());
		expect(lists).toContain('flex h-7 items-center gap-2');
		expect(lists).toContain('grid grid-cols-3 gap-x-6 gap-y-1');
		expect(source('./execution-detail.svelte')).toContain('<dl class="grid grid-cols-3 gap-x-6 gap-y-1 text-[0.8125rem]">');
	});

	it('replaces the detail’s loading text', () => {
		const detail = source('./execution-detail.svelte');
		const pending = detail.slice(detail.indexOf('{#if execution.isPending}'), detail.indexOf('{:else if execution.isError'));
		expect(pending).toContain('<ExecutionDetailSkeleton />');
		expect(pending).not.toContain('m.executions_loading_execution()');
	});
});
