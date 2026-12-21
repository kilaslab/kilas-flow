import type { ExecutionResource } from '#lib/api/generated/models/index.js';

import type { ExecutionEvent } from './event-stream.svelte';
import { isRunLifecycleEvent, runOverview, type RunRow } from './run-overview';

/**
 * The editor's latest run, as the Logs column lists it (FEAT-rwitwa).
 *
 * The editor feeds it the way it feeds the AI log: `apply` for each live
 * event, `settle` with the fetched execution once the run ends, `clear` when
 * the next run starts. It keeps only the lifecycle events the overview reads,
 * so a streaming reply's deltas never reach it.
 */
export class RunLog {
	events = $state.raw<ExecutionEvent[]>([]);
	execution = $state.raw<ExecutionResource | null>(null);

	readonly rows: RunRow[] = $derived(runOverview(this.execution?.nodeRuns, this.events));

	apply(event: ExecutionEvent): void {
		if (isRunLifecycleEvent(event)) this.events = [...this.events, event];
	}

	settle(execution: ExecutionResource): void {
		this.execution = execution;
	}

	clear(): void {
		this.events = [];
		this.execution = null;
	}
}
