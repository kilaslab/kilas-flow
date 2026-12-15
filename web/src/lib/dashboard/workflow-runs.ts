import { statusToken, type StatusToken } from '#lib/workflow-editor/execution.js';

/**
 * A workflow's Executions view: its runs in a list on the left and the run
 * picked there on the right, as n8n lays out a workflow's executions. These
 * are the decisions that view makes, kept out of the page so they can be
 * read and tested on their own.
 */

/** The query parameter that names the run the view shows. */
export const RUN_PARAM = 'execution';

/** Where a workflow's Executions view lives, optionally open on one run. */
export function workflowRunsHref(workflowId: string, executionId?: string | null): string {
	const base = `/app/workflows/${encodeURIComponent(workflowId)}/executions`;
	return executionId ? `${base}?${RUN_PARAM}=${encodeURIComponent(executionId)}` : base;
}

/**
 * The run the right-hand pane shows.
 *
 * The one the URL names wins, even when it is not among the loaded rows: a
 * link to an older run must open that run, not the newest. With none named,
 * the newest loaded run; with nothing loaded, nothing.
 */
export function shownRun(requested: string | null | undefined, rows: readonly { id: string }[]): string | null {
	if (requested) return requested;
	return rows[0]?.id ?? null;
}

/**
 * The run to show once one has been deleted from the list: the one that
 * moved into its place (the next older run), else the one above it when it
 * was the last row, else none. A run that was not in the list leaves the
 * newest one.
 */
export function runAfterRemoval(rows: readonly { id: string }[], removedId: string): string | null {
	const at = rows.findIndex((row) => row.id === removedId);
	if (at === -1) return rows[0]?.id ?? null;
	return rows[at + 1]?.id ?? rows[at - 1]?.id ?? null;
}

/** The rows without one run, for the list after that run was deleted. */
export function withoutRun<T extends { id: string }>(rows: readonly T[], removedId: string): T[] {
	return rows.filter((row) => row.id !== removedId);
}

/**
 * The left edge a run card is drawn with, in the status's colour, so a
 * column of failures reads at a glance. The status is also written on the
 * card: colour is never the only sign.
 */
const EDGE_CLASSES: Record<StatusToken, string> = {
	success: 'border-l-(--kf-success)',
	danger: 'border-l-(--kf-danger)',
	warning: 'border-l-(--kf-warning)',
	info: 'border-l-(--kf-info)',
	neutral: 'border-l-border'
};

export function runEdgeClass(status: string): string {
	return EDGE_CLASSES[statusToken(status)];
}
