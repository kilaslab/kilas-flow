import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';

import BinaryFileActions from './binary-file-actions.svelte';
import NodeRunData from './node-run-data.svelte';

/**
 * Server-rendered markup: what the buttons offer before anything is fetched.
 * Fetching and the dialog's states are covered by `binary-file.test.ts` and
 * the editor's end-to-end test, which drive a real server.
 */
function actions(props: { mediaType?: string | null; fileName?: string | null; property?: string }): string {
	return render(BinaryFileActions, {
		props: { executionId: 'exec_1', binaryId: 'bin_1', property: 'data', ...props }
	}).body.replace(/<!--.*?-->/g, '');
}

describe('the file actions', () => {
	it('offers View and Download for a type that can be shown', () => {
		const markup = actions({ mediaType: 'image/png', fileName: 'chart.png' });

		expect(markup).toContain('data-testid="binary-file-view"');
		expect(markup).toContain('aria-label="View chart.png"');
		expect(markup).toContain('data-testid="binary-file-download"');
		expect(markup).toContain('aria-label="Download chart.png"');
	});

	it('offers only Download for a type that could run script', () => {
		for (const mediaType of ['text/html', 'image/svg+xml', 'application/octet-stream', null]) {
			const markup = actions({ mediaType, fileName: 'page.html' });

			expect(markup, String(mediaType)).not.toContain('data-testid="binary-file-view"');
			expect(markup, String(mediaType)).toContain('data-testid="binary-file-download"');
		}
	});

	it('names a file without a name of its own after its property', () => {
		const markup = actions({ mediaType: 'text/plain', fileName: undefined, property: 'report' });

		expect(markup).toContain('aria-label="Download report"');
	});

	it('fetches nothing to render', () => {
		// No dialog content is in the page until View opens it.
		expect(actions({ mediaType: 'image/png' })).not.toContain('binary-file-preview');
	});
});

describe('a run with attachments', () => {
	const run = {
		nodeId: 'code',
		attempt: 1,
		runIndex: 0,
		sequence: 1,
		status: 'success',
		startedAt: '2026-12-15T08:00:00Z',
		finishedAt: '2026-12-15T08:00:01Z',
		output: [[{ json: {}, binary: { data: { id: 'bin_1', fileName: 'notes.txt', mediaType: 'text/plain', size: 12 } } }]]
	} satisfies ExecutionNodeRunResource;

	function runData(executionId: string | null, status = 'success'): string {
		return render(NodeRunData, { props: { run: { ...run, status }, nodeKey: 'code', executionId } }).body.replace(/<!--.*?-->/g, '');
	}

	it('lets each attachment be viewed and downloaded when the execution is known', () => {
		const markup = runData('exec_1');

		expect(markup).toContain('notes.txt');
		expect(markup).toContain('aria-label="View notes.txt"');
		expect(markup).toContain('aria-label="Download notes.txt"');
	});

	it('only lists attachments when it is not', () => {
		const markup = runData(null);

		expect(markup).toContain('notes.txt');
		expect(markup).not.toContain('binary-file-actions');
	});

	it('only lists the files of a pinned node, which this run never held', () => {
		const markup = runData('exec_1', 'pinned');

		expect(markup).toContain('notes.txt');
		expect(markup).not.toContain('binary-file-actions');
	});
});
