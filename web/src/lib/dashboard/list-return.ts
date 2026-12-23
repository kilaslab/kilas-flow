import type { ExecutionSummary } from '#lib/api/generated/models/index.js';
import type { CursorPage } from '#lib/dashboard/cursor-page.js';

/**
 * The filters the executions list was last shown with, so "All executions" on
 * a run's page leads back to the list the run was opened from.
 */
let search = '';

export function rememberExecutionsList(query: string): void {
	search = query;
}

export function executionsListHref(): string {
	return `/executions${search ? `?${search}` : ''}`;
}

export interface HeldExecutions {
	page: CursorPage<ExecutionSummary>;
	search: string;
	y: number;
}

// The rows of the list last left, for the way back to it. Only the newest is
// kept, and only as long as the tab is not reloaded: a page snapshot itself is
// written to sessionStorage, which is no place for five hundred rows, and a
// reload has to show what the server says now.
let held: { key: number; list: HeldExecutions } | null = null;

/** Holds the list's rows and answers the key a page snapshot carries. */
export function holdExecutions(list: HeldExecutions): number {
	const key = Date.now();
	held = { key, list };
	return key;
}

export function takeExecutions(key: number | null): HeldExecutions | null {
	return held !== null && held.key === key ? held.list : null;
}
