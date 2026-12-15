import { describe, expect, it } from 'vitest';

import { RUN_PARAM, runAfterRemoval, runEdgeClass, shownRun, withoutRun, workflowRunsHref } from './workflow-runs';

const rows = [{ id: 'exec_c' }, { id: 'exec_b' }, { id: 'exec_a' }];

describe('workflowRunsHref', () => {
	it('points at the workflow\'s Executions view', () => {
		expect(workflowRunsHref('wf_1')).toBe('/app/workflows/wf_1/executions');
	});

	it('opens one run when given its id', () => {
		expect(workflowRunsHref('wf_1', 'exec_9')).toBe(`/app/workflows/wf_1/executions?${RUN_PARAM}=exec_9`);
	});

	it('escapes both ids', () => {
		expect(workflowRunsHref('wf/1', 'exec 9')).toBe('/app/workflows/wf%2F1/executions?execution=exec%209');
	});

	it('treats an empty or null run id as none', () => {
		expect(workflowRunsHref('wf_1', '')).toBe('/app/workflows/wf_1/executions');
		expect(workflowRunsHref('wf_1', null)).toBe('/app/workflows/wf_1/executions');
	});
});

describe('shownRun', () => {
	it('shows the run the URL names, even one that is not loaded', () => {
		expect(shownRun('exec_b', rows)).toBe('exec_b');
		expect(shownRun('exec_older', rows)).toBe('exec_older');
	});

	it('falls back to the newest loaded run', () => {
		expect(shownRun('', rows)).toBe('exec_c');
		expect(shownRun(null, rows)).toBe('exec_c');
		expect(shownRun(undefined, rows)).toBe('exec_c');
	});

	it('shows nothing when nothing is named or loaded', () => {
		expect(shownRun('', [])).toBeNull();
	});
});

describe('runAfterRemoval', () => {
	it('moves to the next older run', () => {
		expect(runAfterRemoval(rows, 'exec_c')).toBe('exec_b');
		expect(runAfterRemoval(rows, 'exec_b')).toBe('exec_a');
	});

	it('moves up when the last row goes', () => {
		expect(runAfterRemoval(rows, 'exec_a')).toBe('exec_b');
	});

	it('leaves nothing when the only run goes', () => {
		expect(runAfterRemoval([{ id: 'exec_a' }], 'exec_a')).toBeNull();
	});

	it('falls back to the newest run for one that was not listed', () => {
		expect(runAfterRemoval(rows, 'exec_elsewhere')).toBe('exec_c');
		expect(runAfterRemoval([], 'exec_elsewhere')).toBeNull();
	});
});

describe('withoutRun', () => {
	it('drops the one run and keeps the order', () => {
		expect(withoutRun(rows, 'exec_b')).toEqual([{ id: 'exec_c' }, { id: 'exec_a' }]);
	});

	it('returns a copy when the run is not listed', () => {
		const result = withoutRun(rows, 'exec_x');
		expect(result).toEqual(rows);
		expect(result).not.toBe(rows);
	});
});

describe('runEdgeClass', () => {
	it('colours the card edge by status', () => {
		expect(runEdgeClass('succeeded')).toBe('border-l-(--kf-success)');
		expect(runEdgeClass('failed')).toBe('border-l-(--kf-danger)');
		expect(runEdgeClass('running')).toBe('border-l-(--kf-info)');
		expect(runEdgeClass('waiting')).toBe('border-l-(--kf-info)');
		expect(runEdgeClass('cancelled')).toBe('border-l-(--kf-warning)');
	});

	it('keeps an unknown status neutral', () => {
		expect(runEdgeClass('something-new')).toBe('border-l-border');
	});
});
