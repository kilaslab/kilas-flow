import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';

import type { ExecutionEvent } from './event-stream.svelte';
import { nodeRunsByNode, preferredNodeRun } from './execution';

/**
 * One line of the Logs column's overview: a node the run reached, in the
 * order it was reached.
 */
export type RunRow = {
	nodeId: string;
	/** The raw status: a node-run status from the record, or `running`/`waiting`/`cancelled` off the live feed. */
	status: string;
	/** Time spent running, summed over every run of the node (a loop body runs once per item); null while none has finished. */
	durationMs: number | null;
	/** How many times it ran; a node that was only reached as a pruned branch ran zero times. */
	runs: number;
};

/**
 * The events the overview reads: a node starting and finishing, and the run
 * pausing or being cancelled. A streaming model sends hundreds of `ai.*`
 * deltas per reply, and keeping them out is what stops each one from
 * re-rendering the list.
 */
export function isRunLifecycleEvent(event: ExecutionEvent): boolean {
	return event.type === 'node.started' || event.type === 'node.completed' || event.type === 'node.failed' || event.type === 'execution.waiting' || event.type === 'execution.cancelled';
}

function elapsed(from: string | undefined, to: string | undefined): number | null {
	if (!from || !to) return null;
	const start = Date.parse(from);
	const end = Date.parse(to);
	if (Number.isNaN(start) || Number.isNaN(end)) return null;
	return Math.max(0, end - start);
}

function recordRow(nodeId: string, group: ExecutionNodeRunResource[]): RunRow {
	const decided = preferredNodeRun(group);
	let durationMs: number | null = null;
	const sequences = new Set<number>();
	for (const run of group) {
		if (run.status === 'skipped') continue;
		sequences.add(run.sequence);
		const spent = elapsed(run.startedAt, run.finishedAt);
		if (spent !== null) durationMs = (durationMs ?? 0) + spent;
	}
	return { nodeId, status: decided?.status ?? 'skipped', durationMs, runs: sequences.size };
}

/**
 * What the live feed has said about each node, folded one event at a time.
 *
 * Incremental because a loop over a thousand items sends thousands of node
 * events: re-reading the whole feed on each one would make a long run
 * quadratic. A row is replaced, never edited, when an event changes it, so a
 * list keyed by node redraws only the rows that changed.
 */
export class LiveRunFold {
	readonly rows = new Map<string, RunRow>();
	#startedAt = new Map<string, string>();
	/**
	 * The sequences each node ended, and those of them that count as a run
	 * (all but a skip): the record counts runs by distinct sequence, so the
	 * feed does too, and a run announced twice — a wait that is then
	 * cancelled, a retry — is one run in both.
	 */
	#ended = new Map<string, Set<number>>();
	#ran = new Map<string, Set<number>>();

	/** Takes one event; false when it says nothing the rows show. */
	apply(event: ExecutionEvent): boolean {
		if (!isRunLifecycleEvent(event)) return false;
		if (event.type === 'execution.cancelled') {
			// The run stopped where it stood: what was running or waiting is
			// where the cancellation landed, not still in flight.
			let changed = false;
			for (const row of this.rows.values()) {
				if (row.status !== 'running' && row.status !== 'waiting') continue;
				this.rows.set(row.nodeId, { ...row, status: 'cancelled' });
				changed = true;
			}
			return changed;
		}
		const nodeId = event.nodeId;
		if (!nodeId) return false;
		const row = this.rows.get(nodeId) ?? { nodeId, status: 'running', durationMs: null, runs: 0 };
		switch (event.type) {
			case 'node.started':
				// A start that arrives after its own run ended is late, not a
				// new run: it must not light a finished row up as running again.
				if (event.sequence !== undefined && this.#ended.get(nodeId)?.has(event.sequence)) return false;
				this.#startedAt.set(nodeId, event.at);
				this.rows.set(nodeId, { ...row, status: 'running' });
				return true;
			case 'node.completed':
			case 'node.failed': {
				const status = event.status ?? (event.type === 'node.failed' ? 'failed' : 'succeeded');
				const spent = elapsed(this.#startedAt.get(nodeId), event.at);
				this.#startedAt.delete(nodeId);
				let runs = row.runs;
				if (event.sequence === undefined) {
					if (status !== 'skipped') runs += 1;
				} else {
					setOf(this.#ended, nodeId).add(event.sequence);
					const ran = setOf(this.#ran, nodeId);
					if (status !== 'skipped' && !ran.has(event.sequence)) {
						ran.add(event.sequence);
						runs += 1;
					}
				}
				this.rows.set(nodeId, { ...row, status, runs, durationMs: spent === null ? row.durationMs : (row.durationMs ?? 0) + spent });
				return true;
			}
			default:
				// execution.waiting: the node paused for an approval, a timer or a call.
				this.rows.set(nodeId, { ...row, status: 'waiting' });
				return true;
		}
	}
}

function setOf(sets: Map<string, Set<number>>, key: string): Set<number> {
	let set = sets.get(key);
	if (!set) sets.set(key, (set = new Set()));
	return set;
}

/**
 * The rows of a run: the record's first, in the order their nodes first ran,
 * then what the live feed says about nodes the record does not hold yet.
 *
 * The same precedence as the canvas overlay (`runOverlayViews`): a row the
 * record holds is the truth and the feed only speaks for what it has not
 * caught up with. While a run is in flight the record is empty and the feed
 * is everything; once it ends the fetched record replaces it.
 */
export function runOverview(nodeRuns: ExecutionNodeRunResource[] | null | undefined, live: Iterable<RunRow> = []): RunRow[] {
	// Each group is in sequence order already, so its first run is when the
	// node was first reached.
	const groups = [...nodeRunsByNode(nodeRuns)].sort(([, left], [, right]) => left[0].sequence - right[0].sequence);
	const rows = groups.map(([nodeId, group]) => recordRow(nodeId, group));
	const recorded = new Set(rows.map((row) => row.nodeId));
	for (const row of live) if (!recorded.has(row.nodeId)) rows.push(row);
	return rows;
}
