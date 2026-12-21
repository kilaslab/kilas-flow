import type { ExecutionResource } from '#lib/api/generated/models/index.js';

import type { ExecutionEvent } from './event-stream.svelte';
import { LiveRunFold, runOverview, type RunRow } from './run-overview';

/**
 * The editor's latest run, as the Logs column lists it (FEAT-rwitwa).
 *
 * The editor feeds it the way it feeds the AI log: `apply` for each live
 * event, `settle` with the fetched execution once the run ends, `clear` when
 * the next run starts. Each event is folded as it arrives and only the node
 * lifecycle counts, so neither a long loop nor a streaming reply's deltas
 * make the list do more than redraw the row an event is about.
 */
export class RunLog {
	execution = $state.raw<ExecutionResource | null>(null);

	#fold = new LiveRunFold();
	// The fold is plain data; this is what tells the list it changed.
	#version = $state(0);

	readonly rows: RunRow[] = $derived.by(() => {
		void this.#version;
		return runOverview(this.execution?.nodeRuns, this.#fold.rows.values());
	});

	apply(event: ExecutionEvent): void {
		if (this.#fold.apply(event)) this.#version += 1;
	}

	settle(execution: ExecutionResource): void {
		this.execution = execution;
	}

	clear(): void {
		this.#fold = new LiveRunFold();
		this.execution = null;
		this.#version += 1;
	}
}
