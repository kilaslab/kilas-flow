import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { EXECUTION_TRIGGERS } from '#lib/workflow-editor/execution.js';
import {
	EMBED_RUNS_PAGE_LIMIT,
	NO_EMBED_RUN_FILTERS,
	TRACE_POLL_INTERVAL_MS,
	embedRunsParams,
	embedRunsPath,
	embedRunsSearch,
	parseEmbedRunFilters,
	parseExecutionParam,
	traceRefetchInterval
} from './executions';

describe('parseExecutionParam', () => {
	it('leaves a frame without ?execution= on its own surface', () => {
		expect(parseExecutionParam('')).toEqual({ kind: 'none' });
		expect(parseExecutionParam('?status=failed')).toEqual({ kind: 'none' });
	});

	it('reads a server execution id, trimmed', () => {
		const id = 'exec_01929a4e-7b1c-7d3e-9f00-1234567890ab';
		expect(parseExecutionParam(`?execution=${id}`)).toEqual({ kind: 'id', id });
		expect(parseExecutionParam(new URLSearchParams({ execution: `  ${id} ` }))).toEqual({ kind: 'id', id });
	});

	it('refuses a value that could address another endpoint', () => {
		// The generated client interpolates the id into the request path
		// unescaped, so a slash or a dot segment must never reach it; the
		// host still asked for a trace, so the answer is "invalid", not "none".
		for (const raw of ['', '   ', '../workflows/wf-1', 'a/b', '..', '.', 'exec?x=1', 'exec#x', 'a b', 'x'.repeat(129)]) {
			expect(parseExecutionParam(new URLSearchParams({ execution: raw })), raw).toEqual({ kind: 'invalid' });
		}
	});
});

describe('parseEmbedRunFilters', () => {
	it('reads one status and one trigger', () => {
		expect(parseEmbedRunFilters('?status=failed&trigger=webhook')).toEqual({ status: 'failed', trigger: 'webhook' });
		expect(parseEmbedRunFilters('trigger=hostEvent')).toEqual({ status: '', trigger: 'hostEvent' });
	});

	it('drops values the server would refuse instead of opening on an error', () => {
		expect(parseEmbedRunFilters('?status=broken&trigger=Webhook')).toEqual(NO_EMBED_RUN_FILTERS);
	});
});

describe('the list URL', () => {
	it('carries only the filters that are set, and the open run', () => {
		expect(embedRunsSearch(NO_EMBED_RUN_FILTERS)).toBe('');
		expect(embedRunsSearch({ status: 'failed', trigger: '' })).toBe('status=failed');
		expect(embedRunsSearch({ status: 'failed', trigger: 'schedule' }, 'exec_1')).toBe('status=failed&trigger=schedule&execution=exec_1');
	});

	it('round-trips through the parsers, so closing a trace restores the filters', () => {
		const filters = { status: 'succeeded', trigger: 'poll' } as const;
		const search = embedRunsSearch(filters, 'exec_9');
		expect(parseEmbedRunFilters(search)).toEqual(filters);
		expect(parseExecutionParam(search)).toEqual({ kind: 'id', id: 'exec_9' });
	});

	it('stays on the frame route of the session workflow', () => {
		expect(embedRunsPath('wf 1', NO_EMBED_RUN_FILTERS)).toBe('/embed/wf%201/executions');
		expect(embedRunsPath('wf-1', { status: '', trigger: 'manual' }, 'exec_2')).toBe('/embed/wf-1/executions?trigger=manual&execution=exec_2');
	});
});

describe('embedRunsParams', () => {
	it('always names the session workflow, which the scope gate requires of an embed listing', () => {
		expect(embedRunsParams('wf-1', NO_EMBED_RUN_FILTERS)).toEqual({ workflowId: 'wf-1', limit: EMBED_RUNS_PAGE_LIMIT });
	});

	it('maps the filters onto the API query and passes the cursor through', () => {
		expect(embedRunsParams('wf-1', { status: 'waiting', trigger: 'hostEvent' }, 'cursor-2')).toEqual({
			workflowId: 'wf-1',
			limit: EMBED_RUNS_PAGE_LIMIT,
			status: ['waiting'],
			trigger: 'hostEvent',
			cursor: 'cursor-2'
		});
	});
});

describe('traceRefetchInterval', () => {
	it('re-reads a run that has not finished, because an embed cannot stream it', () => {
		for (const status of ['queued', 'running', 'waiting', 'cancelling']) {
			expect(traceRefetchInterval(status)).toBe(TRACE_POLL_INTERVAL_MS);
		}
	});

	it('leaves a finished run, and a run not yet read, alone', () => {
		for (const status of ['succeeded', 'failed', 'cancelled', undefined, null, '']) {
			expect(traceRefetchInterval(status)).toBe(false);
		}
	});
});

describe('EXECUTION_TRIGGERS', () => {
	it('is every trigger the server records a run with', () => {
		// The filter offers this list; a trigger the server gained and this
		// list lacks would be a run the embed cannot filter for.
		const records = readFileSync(fileURLToPath(new URL('../../../../internal/execution/records.go', import.meta.url)), 'utf8');
		const declared = [...records.matchAll(/^\s*Trigger\w+\s+Trigger\s*=\s*"([^"]+)"/gm)].map((match) => match[1]).sort();
		expect(declared.length).toBeGreaterThan(0);
		expect([...EXECUTION_TRIGGERS].sort()).toEqual(declared);
	});
});
