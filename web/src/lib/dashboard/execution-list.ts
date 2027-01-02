/**
 * Pure helpers for the executions list (BUG-6bqh51 ops slice).
 *
 * They live here rather than in `+page.svelte` so they are unit-testable
 * without a browser: URL parsing, the stoppable and finished sets, the
 * deleted-workflow marker rule, the start-date
 * range, the listing request (page size and filters), which selected rows a
 * bulk delete may remove, the auto-refresh poll decision and the "what this
 * list holds" line. The page owns fetching, polling and navigation; this module owns the
 * decisions.
 */
import * as m from '#lib/paraglide/messages.js';
import type { ListExecutionsParams } from '#lib/api/generated/models/index.js';

/** Statuses the list can filter by. Mirrors the page's STATUSES. */
export const EXECUTION_STATUSES = [
	'queued',
	'running',
	'cancelling',
	'waiting',
	'succeeded',
	'failed',
	'cancelled'
] as const;

export type ExecutionStatusFilter = (typeof EXECUTION_STATUSES)[number] | '';

export type ExecutionEnvironmentFilter = '' | 'production' | 'staging';

export interface ExecutionFilters {
	status: ExecutionStatusFilter;
	workflowId: string;
	/**
	 * The first and last calendar day a run may have started on, as the
	 * `YYYY-MM-DD` a date input holds, in the viewer's own time zone. Empty
	 * leaves that side open.
	 */
	from: string;
	to: string;
	/**
	 * One custom data condition, as the API's `customData` parameter takes
	 * it: `key=value` for runs that carry that value,
	 * or a bare `key` for any value. Empty sets no condition.
	 */
	customData: string;
	/** One side of the workflows: their published revisions, or the ones on staging. Empty is both. */
	environment: ExecutionEnvironmentFilter;
}

/** No filter set: the newest executions of every workflow. */
export const NO_EXECUTION_FILTERS: ExecutionFilters = {
	status: '',
	workflowId: '',
	from: '',
	to: '',
	customData: '',
	environment: ''
};

/**
 * A custom data condition as typed, tidied: spaces around the key and around
 * the `=` are dropped, because no key can hold one. The value keeps its own
 * spaces, since a saved value can.
 */
export function normalizeCustomDataCondition(text: string): string {
	const trimmed = text.trim();
	const separator = trimmed.indexOf('=');
	if (separator === -1) return trimmed;
	return `${trimmed.slice(0, separator).trim()}=${trimmed.slice(separator + 1).trimStart()}`;
}

/**
 * Which half of a custom data condition can match nothing — the key, which no
 * Execution Data node could have saved, or a value longer than a saved one —
 * or `null` when it can match. Mirrors the server's check
 * (internal/execution/custom_data.go), so the page says so before it asks
 * instead of showing the API's refusal.
 */
export function customDataConditionProblem(condition: string): 'key' | 'value' | null {
	if (condition === '') return null;
	const separator = condition.indexOf('=');
	const key = separator === -1 ? condition : condition.slice(0, separator);
	const value = separator === -1 ? '' : condition.slice(separator + 1);
	if (!/^[A-Za-z0-9_]{1,50}$/.test(key)) return 'key';
	if ([...value].length > 255) return 'value';
	return null;
}

/**
 * Statuses a run can still be stopped from. Mirrors the detail page's
 * `stoppable`, so list rows and the detail header agree on when Stop shows.
 */
const STOPPABLE_STATUS: Record<string, true> = {
	running: true,
	queued: true,
	waiting: true,
	cancelling: true
};

/** Whether a Stop control makes sense for this execution status. */
export function isStoppableStatus(status: string): boolean {
	return STOPPABLE_STATUS[status] === true;
}

/**
 * Whether a run has finished: the only state the API retries or deletes from.
 * Mirrors `finishedExecution` in internal/api/handlers/execution_retry.go, and
 * is the complement of the stoppable set, so a row offers Stop or Retry and
 * Delete, never both.
 */
export function isFinishedStatus(status: string): boolean {
	return status === 'succeeded' || status === 'failed' || status === 'cancelled';
}

/**
 * Which of the selected rows a bulk delete may remove.
 *
 * A selection can hold runs that have not finished — the row was ticked while
 * it ran, or "select all" swept it up — and the API refuses to delete those.
 * They are counted rather than silently dropped, so the confirmation can say
 * how many runs it will remove and how many it will leave.
 */
export function deletableSelection(
	rows: readonly { id: string; status: string }[],
	selected: ReadonlySet<string>
): { ids: string[]; unfinished: number } {
	const ids: string[] = [];
	let unfinished = 0;
	for (const row of rows) {
		if (!selected.has(row.id)) continue;
		if (isFinishedStatus(row.status)) ids.push(row.id);
		else unfinished += 1;
	}
	return { ids, unfinished };
}

/** A calendar day as a date input writes it, and only if that day exists. */
function parseDay(value: string): Date | null {
	const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
	if (!match) return null;
	const [year, month, day] = [Number(match[1]), Number(match[2]), Number(match[3])];
	// Local midnight: "runs on the 3rd" means the viewer's 3rd, not UTC's.
	const date = new Date(year, month - 1, day);
	// The Date constructor rolls 02-31 over into March; a day that does not
	// round-trip is not a day.
	if (date.getFullYear() !== year || date.getMonth() !== month - 1 || date.getDate() !== day) return null;
	return date;
}

/** Whether the start-date range ends before it begins. */
export function isBackwardsDateRange(filters: Pick<ExecutionFilters, 'from' | 'to'>): boolean {
	const from = parseDay(filters.from);
	const to = parseDay(filters.to);
	return from !== null && to !== null && to.getTime() < from.getTime();
}

/**
 * The start-date range as the API takes it: half-open instants, from the first
 * day's local midnight up to the local midnight after the last day, so the
 * whole of the last day is included.
 */
export function startBounds(filters: Pick<ExecutionFilters, 'from' | 'to'>): {
	startedAfter?: string;
	startedBefore?: string;
} {
	const from = parseDay(filters.from);
	const to = parseDay(filters.to);
	const bounds: { startedAfter?: string; startedBefore?: string } = {};
	if (from) bounds.startedAfter = from.toISOString();
	if (to) bounds.startedBefore = new Date(to.getFullYear(), to.getMonth(), to.getDate() + 1).toISOString();
	return bounds;
}

/**
 * Reads the list filters from a URL query. Unknown statuses are dropped
 * rather than echoed into the select, so a bookmarked typo shows "All"
 * instead of a filter that matches nothing. A date that is not a real
 * calendar day is dropped the same way, and so is a custom data condition
 * no saved pair could match.
 */
export function parseExecutionFilters(search: string): ExecutionFilters {
	const params = new URLSearchParams(search.startsWith('?') ? search.slice(1) : search);
	const rawStatus = params.get('status') ?? '';
	const status: ExecutionStatusFilter = (EXECUTION_STATUSES as readonly string[]).includes(rawStatus)
		? (rawStatus as ExecutionStatusFilter)
		: '';
	const day = (key: string) => {
		const raw = params.get(key) ?? '';
		return parseDay(raw) ? raw : '';
	};
	return {
		status,
		workflowId: params.get('workflowId') ?? '',
		from: day('from'),
		to: day('to'),
		customData: customDataCondition(params.get('customData') ?? ''),
		environment: environmentFilter(params.get('environment'))
	};
}

function environmentFilter(raw: string | null): ExecutionEnvironmentFilter {
	return raw === 'production' || raw === 'staging' ? raw : '';
}

/**
 * A custom data condition from the URL, dropped when it can match nothing,
 * as an unknown status or a date that is not a day is.
 */
function customDataCondition(raw: string): string {
	const condition = normalizeCustomDataCondition(raw);
	return customDataConditionProblem(condition) === null ? condition : '';
}

/** Serialises filters back to a query string (without the leading `?`). */
export function buildExecutionSearch(filters: ExecutionFilters): string {
	const params = new URLSearchParams();
	if (filters.status) params.set('status', filters.status);
	if (filters.workflowId) params.set('workflowId', filters.workflowId);
	if (filters.from) params.set('from', filters.from);
	if (filters.to) params.set('to', filters.to);
	if (filters.customData) params.set('customData', filters.customData);
	if (filters.environment) params.set('environment', filters.environment);
	return params.toString();
}

/**
 * Whether the workflow behind an execution row should read as deleted.
 *
 * The executions API returns only the id, and the name comes from the
 * workflows list. A missing name while that list is still loading means
 * nothing — it becomes "deleted" only once the list has resolved and the
 * id is still absent (soft-deleted workflows leave their executions).
 */
export function isDeletedWorkflow(
	workflowId: string,
	workflowsLoaded: boolean,
	names: ReadonlyMap<string, string>
): boolean {
	if (!workflowId) return false;
	if (!workflowsLoaded) return false;
	return !names.has(workflowId);
}

/** Whether any filter is set — what separates "nothing yet" from "no match". */
export function hasActiveFilters(filters: ExecutionFilters): boolean {
	return (
		filters.status !== '' ||
		filters.workflowId !== '' ||
		filters.from !== '' ||
		filters.to !== '' ||
		filters.customData !== '' ||
		filters.environment !== ''
	);
}

/**
 * The page size the executions list asks for.
 *
 * Twice the server default of 25 and half the API maximum of 100
 * (`MaxExecutionPageSize`, internal/repository/executions.go:38, and
 * `maximum:"100"` on the operation), so the first load, every "Load more" and
 * every auto-refresh agree on one number instead of taking whatever the server
 * happens to default to.
 */
export const EXECUTIONS_PAGE_LIMIT = 50;

/** How often the executions list refreshes its newest page while it is idle. */
export const HEAD_POLL_INTERVAL_MS = 5000;

/**
 * The query for one executions listing request.
 *
 * Status, workflow, the start-date range and custom data are server-side
 * filters, so they narrow the whole history rather than the rows that happen
 * to be loaded, and unset ones are left out of the query rather than sent
 * empty.
 */
export function buildListExecutionsParams(filters: ExecutionFilters, cursor = ''): ListExecutionsParams {
	return {
		limit: EXECUTIONS_PAGE_LIMIT,
		...(filters.status ? { status: [filters.status] } : {}),
		...(filters.workflowId ? { workflowId: filters.workflowId } : {}),
		...startBounds(filters),
		...(filters.customData ? { customData: [filters.customData] } : {}),
		...(filters.environment ? { environment: filters.environment } : {}),
		...(cursor ? { cursor } : {})
	};
}

export interface HeadPollSignals {
	/** Auto-refresh is on. */
	enabled: boolean;
	/** A first load or a manual Refresh is in flight. */
	loading: boolean;
	/** "Load more" is in flight. */
	loadingMore: boolean;
	/** The tab is in the background. */
	hidden: boolean;
	/** A first-load failure is on screen that only the reader's retry may clear. */
	failedFirstLoad: boolean;
}

/**
 * Whether the auto-refresh poll should run now.
 *
 * Deliberately says nothing about cursors or loaded rows: polling used to stop
 * the moment the list carried a cursor — which is every workspace with more
 * runs than fit on one page — and a poll that merges into what is loaded
 * (`mergeHead` in cursor-page.ts) is what makes polling a paged list safe.
 */
export function shouldPollHead(signals: HeadPollSignals): boolean {
	return (
		signals.enabled &&
		!signals.loading &&
		!signals.loadingMore &&
		!signals.hidden &&
		!signals.failedFirstLoad
	);
}

/**
 * One line saying what the executions list is showing.
 *
 * It counts the rows that are loaded and nothing else: the listing is read page
 * by page, so the page holds no total and printing one would be a number the
 * server never sent. Choosing the sentence lives here, so the page renders one
 * expression.
 */
export function executionListSummary(input: {
	count: number;
	hasMore: boolean;
	filtered: boolean;
}): string {
	const { count, hasMore, filtered } = input;
	if (count === 0) return filtered ? m.executions_showing_none_matching() : m.executions_showing_none();
	// The singular cases drop the count rather than pluralise it: "the newest 1
	// executions" reads wrong, and there is only one way to say it right.
	if (count === 1 && hasMore) return filtered ? m.executions_showing_newest_one_matching() : m.executions_showing_newest_one();
	if (count === 1) return filtered ? m.executions_showing_only_matching() : m.executions_showing_only();
	if (hasMore) return filtered ? m.executions_showing_newest_matching({ count }) : m.executions_showing_newest({ count });
	return filtered ? m.executions_showing_all_matching({ count }) : m.executions_showing_all({ count });
}
