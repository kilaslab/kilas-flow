import type { ExecutionResource } from '#lib/api/generated/models/index.js';

import type { ExecutionEvent } from './event-stream.svelte';
import { waitingNotice } from './execution';
import { LiveRunFold, runOverview, type RunRow } from './run-overview';

/** What a waiting run asks of a person, and the page they answer on. Without a question the page is a form. */
export type RunAsking = { question?: string; url?: string };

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
	/** What the run asks a person while it waits, and the page that answers it. */
	asking = $state.raw<RunAsking | null>(null);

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

	/** A look at the run while it goes on. */
	watch(execution: ExecutionResource): void {
		const notice = execution.status === 'waiting' ? waitingNotice(execution) : null;
		if (notice?.kind === 'question') this.asking = { question: notice.question, url: notice.url };
		else this.asking = notice?.kind === 'form' ? { url: notice.url } : null;
	}

	settle(execution: ExecutionResource): void {
		this.execution = execution;
		this.watch(execution);
	}

	clear(): void {
		this.#fold = new LiveRunFold();
		this.execution = null;
		this.asking = null;
		this.#version += 1;
	}
}
