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
 * The rows of a run: the record's first, in the order their nodes first ran,
 * then whatever the live feed says about nodes the record does not hold yet.
 *
 * The same precedence as the canvas overlay (`runOverlayViews`): a row the
 * record holds is the truth and the feed only speaks for what it has not
 * caught up with. While a run is in flight the record is empty and the feed
 * is everything; once it ends the fetched record replaces it.
 */
export function runOverview(nodeRuns: ExecutionNodeRunResource[] | null | undefined, events: readonly ExecutionEvent[] = []): RunRow[] {
	const groups = [...nodeRunsByNode(nodeRuns)].sort(
		([, left], [, right]) => Math.min(...left.map((run) => run.sequence)) - Math.min(...right.map((run) => run.sequence))
	);
	const rows = groups.map(([nodeId, group]) => recordRow(nodeId, group));
	const recorded = new Set(rows.map((row) => row.nodeId));

	const live = new Map<string, RunRow>();
	const startedAt = new Map<string, string>();
	for (const event of events) {
		if (!isRunLifecycleEvent(event)) continue;
		if (event.type === 'execution.cancelled') {
			// The run stopped where it stood: what was running or waiting is
			// where the cancellation landed, not still in flight.
			for (const row of live.values()) {
				if (row.status === 'running' || row.status === 'waiting') row.status = 'cancelled';
			}
			continue;
		}
		const nodeId = event.nodeId;
		if (!nodeId || recorded.has(nodeId)) continue;
		let row = live.get(nodeId);
		if (!row) {
			row = { nodeId, status: 'running', durationMs: null, runs: 0 };
			live.set(nodeId, row);
		}
		switch (event.type) {
			case 'node.started':
				row.status = 'running';
				startedAt.set(nodeId, event.at);
				break;
			case 'node.completed':
			case 'node.failed': {
				row.status = event.status ?? (event.type === 'node.failed' ? 'failed' : 'succeeded');
				row.runs += 1;
				const spent = elapsed(startedAt.get(nodeId), event.at);
				if (spent !== null) row.durationMs = (row.durationMs ?? 0) + spent;
				startedAt.delete(nodeId);
				break;
			}
			case 'execution.waiting':
				row.status = 'waiting';
				break;
			default:
				break;
		}
	}
	return [...rows, ...live.values()];
}
