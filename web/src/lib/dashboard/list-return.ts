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
