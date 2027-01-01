import type { Connection, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';

import type { AiCall } from './ai-log.svelte';
import { attachmentsOf, callRunStatus, callsThrough, isHandoff, parentRan } from './attachment-runs';
import type { ExecutionEvent } from './event-stream.svelte';
import { countNodeRuns, nodeRunsByNode, preferredNodeRun } from './execution';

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
	for (const run of group) {
		if (run.status === 'skipped') continue;
		const spent = elapsed(run.startedAt, run.finishedAt);
		if (spent !== null) durationMs = (durationMs ?? 0) + spent;
	}
	return { nodeId, status: decided?.status ?? 'skipped', durationMs, runs: countNodeRuns(group) };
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
	 * The sequences each node ended, and the runs it made, a skip aside. Both
	 * the record and the feed count a node's runs by their index, so a run
	 * announced twice — a wait that is then cancelled, a retry — is one run
	 * in both.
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
				if (event.sequence !== undefined) setOf(this.#ended, nodeId).add(event.sequence);
				const ran = setOf(this.#ran, nodeId);
				if (status !== 'skipped') ran.add(event.runIndex ?? 0);
				const runs = ran.size;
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

/** A line of the Logs column: a step of the run, or, indented under an AI node, what it used. */
export type StepRow = RunRow & {
	/** Unique in the list: a model called twice is two lines. */
	key: string;
	depth: 0 | 1;
};

/**
 * The Logs column's lines (BUG-q3jhz8): the run's steps in the order they ran,
 * each AI node followed by the sub-nodes it used.
 *
 * A sub-node's own row is the configuration it handed over before its agent
 * started, so it is not a step. Under the agent come, in this order: a
 * sub-node whose handoff failed; the ones no call names (a memory, a parser),
 * which did what their agent did; then each call, in the order it was made,
 * on the line of the model or tool it went through. A tool the model never
 * called is left out. When the agent keeps no call log (a chain, a
 * classifier), its models and tools are listed once, like a memory.
 */
export function stepRows(rows: RunRow[], connections: Connection[] | null | undefined, nodes: { id: string; name: string }[], calls: Iterable<AiCall>): StepRow[] {
	const attachments = attachmentsOf(connections);
	if (attachments.size === 0) return rows.map((row) => ({ ...row, key: row.nodeId, depth: 0 }));
	const names = new Map(nodes.map((node) => [node.id, node.name]));
	const rowOf = new Map(rows.map((row) => [row.nodeId, row]));
	const held = [...calls].sort((left, right) => Date.parse(left.startedAt) - Date.parse(right.startedAt));

	const lines: StepRow[] = [];
	for (const row of rows) {
		if (attachments.has(row.nodeId)) continue;
		lines.push({ ...row, key: row.nodeId, depth: 0 });
		const own = [...attachments].filter(([, attachment]) => attachment.parents.includes(row.nodeId));
		if (own.length === 0) continue;
		const child = (key: string, nodeId: string, status: string, durationMs: number | null): StepRow => ({ nodeId, status, durationMs, runs: 1, key: `${row.nodeId}/${key}`, depth: 1 });

		const followers: StepRow[] = [];
		const byCall = new Map<string, string>();
		for (const [nodeId, attachment] of own) {
			const handoff = rowOf.get(nodeId);
			if (!handoff) continue;
			if (!isHandoff(handoff.status)) {
				lines.push(child(nodeId, nodeId, handoff.status, handoff.durationMs));
				continue;
			}
			const through = callsThrough({ ...attachment, parents: [row.nodeId] }, names.get(nodeId) ?? '', held);
			if (through === null) {
				if (parentRan(row.status)) followers.push(child(nodeId, nodeId, 'succeeded', null));
			} else {
				for (const call of through) byCall.set(call.id, nodeId);
			}
		}
		lines.push(...followers);
		for (const call of held) {
			const nodeId = byCall.get(call.id);
			if (nodeId) lines.push(child(call.id, nodeId, callRunStatus(call.status), call.durationMs ?? null));
		}
	}
	return lines;
}
