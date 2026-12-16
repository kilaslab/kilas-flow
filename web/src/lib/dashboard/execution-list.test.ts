import { describe, expect, it } from 'vitest';

import {
	EXECUTIONS_PAGE_LIMIT,
	buildExecutionSearch,
	buildListExecutionsParams,
	customDataConditionProblem,
	executionListSummary,
	filterWorkflowOptions,
	hasActiveFilters,
	deletableSelection,
	isBackwardsDateRange,
	isDeletedWorkflow,
	isFinishedStatus,
	isStoppableStatus,
	normalizeCustomDataCondition,
	parseExecutionFilters,
	shouldPollHead,
	startBounds
} from './execution-list';

describe('parsing executions filters from the URL', () => {
	it('reads the status and workflow id the URL carries', () => {
		expect(parseExecutionFilters('?status=failed&workflowId=wf_1')).toEqual({
			status: 'failed',
			workflowId: 'wf_1',
			from: '',
			to: '',
			customData: ''
		});
	});

	it('accepts a query with or without the leading question mark', () => {
		expect(parseExecutionFilters('status=running')).toEqual({ status: 'running', workflowId: '', from: '', to: '', customData: '' });
	});

	it('drops an unknown status rather than echoing it into the filter', () => {
		expect(parseExecutionFilters('?status=bogus').status).toBe('');
	});

	it('reads the start-date range the URL carries', () => {
		expect(parseExecutionFilters('?from=2026-12-01&to=2026-12-03')).toMatchObject({
			from: '2026-12-01',
			to: '2026-12-03'
		});
	});

	// A hand-edited or mistyped date is dropped like an unknown status: the
	// input would show blank for it while the list silently filtered.
	it.each([['2026-02-31'], ['2026-13-01'], ['yesterday'], ['2026-1-5']])('drops %s, which is not a calendar day', (value) => {
		expect(parseExecutionFilters(`?from=${value}&to=${value}`)).toMatchObject({ from: '', to: '' });
	});

	it('reads an empty query as no filters', () => {
		expect(parseExecutionFilters('')).toEqual({ status: '', workflowId: '', from: '', to: '', customData: '' });
	});
});

describe('serialising executions filters back to the URL', () => {
	it('round-trips through the parser', () => {
		const filters = { status: 'waiting' as const, workflowId: 'wf_9', from: '', to: '', customData: '' };
		expect(parseExecutionFilters(`?${buildExecutionSearch(filters)}`)).toEqual(filters);
	});

	it('round-trips the start-date range', () => {
		const filters = { status: '' as const, workflowId: '', from: '2026-12-01', to: '2026-12-03', customData: '' };
		expect(buildExecutionSearch(filters)).toBe('from=2026-12-01&to=2026-12-03');
		expect(parseExecutionFilters(`?${buildExecutionSearch(filters)}`)).toEqual(filters);
	});

	it('omits unset filters so the URL stays short', () => {
		expect(buildExecutionSearch({ status: '', workflowId: '', from: '', to: '', customData: '' })).toBe('');
		expect(buildExecutionSearch({ status: 'failed', workflowId: '', from: '', to: '', customData: '' })).toBe('status=failed');
	});
});

describe('bounding the list by start date', () => {
	it('leaves both sides open when no date is set', () => {
		expect(startBounds({ from: '', to: '' })).toEqual({});
	});

	// Local midnights, so "the 3rd" is the viewer's 3rd whatever zone the
	// test runs in; the expectations are built the same way for that reason.
	it('starts at the first day and ends after the whole of the last', () => {
		expect(startBounds({ from: '2026-12-01', to: '2026-12-03' })).toEqual({
			startedAfter: new Date(2026, 11, 1).toISOString(),
			startedBefore: new Date(2026, 11, 4).toISOString()
		});
	});

	it('covers one whole day when both ends name it', () => {
		const bounds = startBounds({ from: '2026-12-31', to: '2026-12-31' });
		expect(bounds.startedAfter).toBe(new Date(2026, 11, 31).toISOString());
		// The day after the 31st is the 1st of the next year, not the 32nd.
		expect(bounds.startedBefore).toBe(new Date(2027, 0, 1).toISOString());
	});

	it('bounds one side alone', () => {
		expect(startBounds({ from: '2026-12-01', to: '' })).toEqual({ startedAfter: new Date(2026, 11, 1).toISOString() });
		expect(startBounds({ from: '', to: '2026-12-01' })).toEqual({ startedBefore: new Date(2026, 11, 2).toISOString() });
	});

	it('flags a range that ends before it begins, and only that', () => {
		expect(isBackwardsDateRange({ from: '2026-12-03', to: '2026-12-01' })).toBe(true);
		expect(isBackwardsDateRange({ from: '2026-12-01', to: '2026-12-01' })).toBe(false);
		expect(isBackwardsDateRange({ from: '2026-12-01', to: '' })).toBe(false);
		expect(isBackwardsDateRange({ from: '', to: '' })).toBe(false);
	});
});

describe('deciding whether a row can be retried or deleted', () => {
	it.each([['succeeded'], ['failed'], ['cancelled']])('treats %s as finished', (status) => {
		expect(isFinishedStatus(status)).toBe(true);
	});

	// The API answers 409 for these: work in flight, or parked on a wait.
	it.each([['queued'], ['running'], ['cancelling'], ['waiting'], ['']])('treats %s as not finished', (status) => {
		expect(isFinishedStatus(status)).toBe(false);
	});

	it('never offers Stop and Retry for the same status', () => {
		for (const status of ['queued', 'running', 'cancelling', 'waiting', 'succeeded', 'failed', 'cancelled']) {
			expect(isStoppableStatus(status)).not.toBe(isFinishedStatus(status));
		}
	});
});

describe('choosing what a bulk delete removes', () => {
	const rows = [
		{ id: 'a', status: 'succeeded' },
		{ id: 'b', status: 'running' },
		{ id: 'c', status: 'failed' },
		{ id: 'd', status: 'waiting' },
		{ id: 'e', status: 'cancelled' }
	];

	it('deletes the finished rows of the selection and counts the rest', () => {
		expect(deletableSelection(rows, new Set(['a', 'b', 'c', 'd']))).toEqual({ ids: ['a', 'c'], unfinished: 2 });
	});

	it('ignores rows that are not selected', () => {
		expect(deletableSelection(rows, new Set(['e']))).toEqual({ ids: ['e'], unfinished: 0 });
	});

	// A selected id whose row is no longer loaded (deleted elsewhere, or
	// filtered away) is not something this page can vouch for.
	it('ignores a selected id that is no longer in the list', () => {
		expect(deletableSelection(rows, new Set(['gone']))).toEqual({ ids: [], unfinished: 0 });
	});
});

describe('deciding whether a row can be stopped', () => {
	it.each([['running'], ['queued'], ['waiting'], ['cancelling']])('treats %s as stoppable', (status) => {
		expect(isStoppableStatus(status)).toBe(true);
	});

	// Terminal states carry no run to cancel: a Stop button there would
	// answer 409 at best and a confusing no-op at worst.
	it.each([['succeeded'], ['failed'], ['cancelled'], ['']])('treats %s as not stoppable', (status) => {
		expect(isStoppableStatus(status)).toBe(false);
	});
});

describe('marking executions of deleted workflows', () => {
	const names = new Map([['wf_1', 'Orders']]);

	it('marks a row deleted once the workflow list has resolved without it', () => {
		expect(isDeletedWorkflow('wf_gone', true, names)).toBe(true);
	});

	it('withholds the marker while the workflow list is still loading', () => {
		expect(isDeletedWorkflow('wf_gone', false, names)).toBe(false);
	});

	it('never marks a known workflow, even after load', () => {
		expect(isDeletedWorkflow('wf_1', true, names)).toBe(false);
	});
});

describe('searching the workflow filter', () => {
	const options = [
		{ id: 'wf_1', name: 'Orders' },
		{ id: 'wf_2', name: 'Order refunds' },
		{ id: 'wf_3', name: 'Billing' }
	];

	it('matches names case-insensitively', () => {
		expect(filterWorkflowOptions(options, 'order').map((option) => option.id)).toEqual(['wf_1', 'wf_2']);
	});

	it('keeps every option when the search is blank', () => {
		expect(filterWorkflowOptions(options, '  ')).toHaveLength(3);
	});

	it('matches nothing the workspace does not hold', () => {
		expect(filterWorkflowOptions(options, 'zzz')).toEqual([]);
	});
});

describe('separating "nothing yet" from "no match"', () => {
	it('reports no active filters on a fresh page', () => {
		expect(hasActiveFilters({ status: '', workflowId: '', from: '', to: '', customData: '' })).toBe(false);
	});

	it('reports a filter as soon as any control is set', () => {
		expect(hasActiveFilters({ status: 'failed', workflowId: '', from: '', to: '', customData: '' })).toBe(true);
		expect(hasActiveFilters({ status: '', workflowId: 'wf_1', from: '', to: '', customData: '' })).toBe(true);
		expect(hasActiveFilters({ status: '', workflowId: '', from: '2026-12-01', to: '', customData: '' })).toBe(true);
		expect(hasActiveFilters({ status: '', workflowId: '', from: '', to: '2026-12-01', customData: '' })).toBe(true);
	});
});

describe('building an executions listing request', () => {
	it('always asks for the explicit page size', () => {
		expect(buildListExecutionsParams({ status: '', workflowId: '', from: '', to: '', customData: '' }).limit).toBe(EXECUTIONS_PAGE_LIMIT);
	});

	// The API rejects a limit above 100 (MaxExecutionPageSize in
	// internal/repository/executions.go, `maximum:"100"` on the operation), so
	// the constant has to stay inside that even if someone raises it later.
	it('keeps the page size within what the API allows', () => {
		expect(EXECUTIONS_PAGE_LIMIT).toBeGreaterThan(0);
		expect(EXECUTIONS_PAGE_LIMIT).toBeLessThanOrEqual(100);
	});

	it('omits filters and a cursor that are not set', () => {
		expect(buildListExecutionsParams({ status: '', workflowId: '', from: '', to: '', customData: '' })).toEqual({
			limit: EXECUTIONS_PAGE_LIMIT
		});
	});

	// The API takes the status as a repeated query parameter, not a string.
	it('sends the status as the array the API expects', () => {
		expect(buildListExecutionsParams({ status: 'failed', workflowId: '', from: '', to: '', customData: '' })).toEqual({
			limit: EXECUTIONS_PAGE_LIMIT,
			status: ['failed']
		});
	});

	it('sends the start-date range as the instants the API bounds by', () => {
		expect(buildListExecutionsParams({ status: '', workflowId: '', from: '2026-12-01', to: '2026-12-01', customData: '' })).toEqual({
			limit: EXECUTIONS_PAGE_LIMIT,
			startedAfter: new Date(2026, 11, 1).toISOString(),
			startedBefore: new Date(2026, 11, 2).toISOString()
		});
	});

	it('passes the workflow filter as a plain id', () => {
		expect(buildListExecutionsParams({ status: '', workflowId: 'wf_9', from: '', to: '', customData: '' })).toEqual({
			limit: EXECUTIONS_PAGE_LIMIT,
			workflowId: 'wf_9'
		});
	});

	// The API takes custom data as a repeated query parameter of conditions.
	it('sends the custom data condition as the array the API expects', () => {
		expect(
			buildListExecutionsParams({ status: '', workflowId: '', from: '', to: '', customData: 'orderId=A-1' })
		).toEqual({ limit: EXECUTIONS_PAGE_LIMIT, customData: ['orderId=A-1'] });
	});

	it('passes the cursor through', () => {
		expect(buildListExecutionsParams({ status: '', workflowId: '', from: '', to: '', customData: '' }, 'after:run_9')).toEqual({
			limit: EXECUTIONS_PAGE_LIMIT,
			cursor: 'after:run_9'
		});
	});
});

describe('deciding whether the newest page should be polled', () => {
	const idle = {
		enabled: true,
		loading: false,
		loadingMore: false,
		hidden: false,
		failedFirstLoad: false
	};

	// The trap (a): the page used to stop polling as soon as the list carried a
	// cursor, which is every workspace with more runs than fit on one page. The
	// signals carry nothing about cursors or loaded rows, so a paged-on list
	// cannot switch the poll off here.
	it('polls while idle even when more pages exist', () => {
		expect(shouldPollHead(idle)).toBe(true);
	});

	it('does not poll with auto-refresh off', () => {
		expect(shouldPollHead({ ...idle, enabled: false })).toBe(false);
	});

	it('does not poll while a first load is in flight', () => {
		expect(shouldPollHead({ ...idle, loading: true })).toBe(false);
	});

	it('does not poll while Load more is in flight', () => {
		expect(shouldPollHead({ ...idle, loadingMore: true })).toBe(false);
	});

	// The trap (c): the page read document.hidden once, so polling never came
	// back after the tab had been in the background.
	it('does not poll while the tab is hidden', () => {
		expect(shouldPollHead({ ...idle, hidden: true })).toBe(false);
	});

	it('does not poll while a first-load failure owns the surface', () => {
		expect(shouldPollHead({ ...idle, failedFirstLoad: true })).toBe(false);
	});
});

describe('saying what the executions list holds', () => {
	it('says how many are loaded and that more exist', () => {
		expect(executionListSummary({ count: 50, hasMore: true, filtered: false })).toBe(
			'Showing the newest 50 executions. More are available.'
		);
	});

	it('says the loaded rows match the filters when they are on', () => {
		expect(executionListSummary({ count: 50, hasMore: true, filtered: true })).toBe(
			'Showing the newest 50 executions matching these filters. More are available.'
		);
	});

	it('says the list is complete once no cursor remains', () => {
		expect(executionListSummary({ count: 12, hasMore: false, filtered: false })).toBe(
			'Showing all 12 executions.'
		);
	});

	it('keeps the filter wording when the complete list is filtered', () => {
		expect(executionListSummary({ count: 12, hasMore: false, filtered: true })).toBe(
			'Showing all 12 executions matching these filters.'
		);
	});

	it('reads a one-row list in the singular', () => {
		expect(executionListSummary({ count: 1, hasMore: false, filtered: false })).toBe(
			'Showing the only execution.'
		);
	});

	it('keeps the singular with a filter on', () => {
		expect(executionListSummary({ count: 1, hasMore: false, filtered: true })).toBe(
			'Showing the only execution matching these filters.'
		);
	});

	// The grammar trap: "the newest 1 executions" reads wrong, so a single
	// loaded row with more behind it drops the count instead of pluralising it.
	it('drops the count for a single row with more behind it', () => {
		expect(executionListSummary({ count: 1, hasMore: true, filtered: false })).toBe(
			'Showing the newest execution. More are available.'
		);
	});

	// The line describes the loaded rows and nothing else: a total the server
	// never sent would be a number the page cannot know.
	it('never states a total it was not given', () => {
		for (const count of [0, 1, 2, 50, 618]) {
			for (const hasMore of [true, false]) {
				for (const filtered of [true, false]) {
					const text = executionListSummary({ count, hasMore, filtered });
					expect(text).not.toMatch(/of \d+/);
					expect(text).not.toContain('total');
				}
			}
		}
	});
});

describe('the custom data filter', () => {
	it('round-trips a condition through the URL', () => {
		const filters = { status: '' as const, workflowId: '', from: '', to: '', customData: 'note=a=b, c' };
		expect(buildExecutionSearch(filters)).toBe('customData=note%3Da%3Db%2C+c');
		expect(parseExecutionFilters(`?${buildExecutionSearch(filters)}`)).toEqual(filters);
		expect(hasActiveFilters(filters)).toBe(true);
	});

	it('drops the spaces no key can hold and keeps the value as typed', () => {
		expect(normalizeCustomDataCondition('  orderId = A 1 ')).toBe('orderId=A 1');
		expect(normalizeCustomDataCondition(' customer ')).toBe('customer');
		expect(normalizeCustomDataCondition('')).toBe('');
	});

	it.each([
		['orderId=A-1', null],
		['customer', null],
		['', null],
		['order id=1', 'key'],
		['=A-1', 'key'],
		['k'.repeat(51), 'key'],
		[`note=${'é'.repeat(255)}`, null],
		[`note=${'v'.repeat(256)}`, 'value']
	])('judges %s', (condition, problem) => {
		expect(customDataConditionProblem(condition)).toBe(problem);
	});

	it('drops a condition from the URL that could match nothing', () => {
		expect(parseExecutionFilters('?customData=order%20id%3D1').customData).toBe('');
		expect(parseExecutionFilters('?customData=%20orderId%20%3D%20A-1').customData).toBe('orderId=A-1');
	});
});
