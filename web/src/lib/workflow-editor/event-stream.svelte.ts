import type { Definition, Document, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
import { attachmentsOf, callsRunStatus, callsThrough, isHandoff, parentRan, runCalls } from './attachment-runs';
import { edgeItemCounts, nodeRunViews, parseConsole, type ConsoleDetail, type NodeRunView } from './execution';
import type { EdgeRunView } from './run-overlay.svelte';

/** One standardized execution event as it arrives on the live feed. */
export type ExecutionEvent = {
	id: number;
	type: string;
	executionId: string;
	workflowId?: string;
	nodeId?: string;
	status?: string;
	sequence?: number;
	/** On `node.completed` and `node.failed`: which run of the node it is, from 0. Its tries share it. */
	runIndex?: number;
	at: string;
	data?: unknown;
	/** The event had data that is not sent here. The run itself has it. */
	dataOmitted?: boolean;
};

/**
 * Every event name the execution stream sends.
 *
 * The server names each frame, and `EventSource` only delivers a named frame
 * to a listener for that name, so a name missing here is silently never seen.
 * `execution.event` is the server's fallback name for a type registered after
 * this client was built; its payload still carries the real `type`.
 */
export const EXECUTION_EVENT_NAMES = [
	'execution.started',
	'execution.completed',
	'execution.failed',
	'execution.cancelled',
	'execution.waiting',
	'node.started',
	'node.output',
	'node.completed',
	'node.failed',
	'workflow.saved',
	'webhook.response',
	'code.console',
	'ai.model.started',
	'ai.model.delta',
	'ai.model.completed',
	'ai.model.failed',
	'ai.tool.started',
	'ai.tool.completed',
	'ai.tool.failed',
	'ai.tool.waiting',
	'ai.tool.progress',
	'ai.agent.completed',
	'ai.agent.failed',
	'execution.event'
] as const;

const TERMINAL = new Set(['execution.completed', 'execution.failed', 'execution.cancelled']);

export function isTerminal(type: string): boolean {
	return TERMINAL.has(type);
}

/**
 * The statuses an execution never leaves.
 *
 * The distinction from `isTerminal` matters at the point of subscription: an
 * event *type* is terminal when it arrives, while a *status* read from the
 * durable trace is terminal before anything arrives. A finished run has
 * nothing left to stream, and opening a source for it costs a connection that
 * lives until the server hangs up.
 */
const TERMINAL_STATUSES: Record<string, true> = {
	succeeded: true,
	failed: true,
	cancelled: true
};

/** Whether a trace status means the run will never emit another event. */
export function isTerminalStatus(status: string | null | undefined): status is string {
	return typeof status === 'string' && TERMINAL_STATUSES[status] === true;
}

/**
 * Whether the run begins again with this event: a worker took it over, or it went
 * back to the queue for want of memory. What it did since its last wait comes again.
 */
export function startsOver(event: ExecutionEvent): boolean {
	return event.type === 'execution.started' && (event.data as { recovered?: unknown } | undefined)?.recovered === true;
}

/** Whether the run is in the queue again until other large runs leave it the memory. */
export function waitsForMemory(event: ExecutionEvent): boolean {
	return startsOver(event) && event.status === 'queued';
}

/**
 * Which start over an event is, to tell one from the next. A server that restarts
 * numbers its events from 1 again, so the number alone can be that of an earlier one.
 */
export function startOverKey(event: ExecutionEvent): string {
	return `${event.id} ${event.at}`;
}

/** The events that still describe the run once it starts over. */
export function beforeStartingOver(events: ExecutionEvent[]): ExecutionEvent[] {
	return events.slice(0, events.findLastIndex((event) => event.type === 'execution.waiting') + 1);
}

/**
 * Live execution feed.
 *
 * `EventSource` handles reconnection and resends Last-Event-ID on its own, so
 * a dropped connection resumes where it left off rather than replaying the run
 * from the start. The stream is closed explicitly on a terminal event: the
 * server closes too, and without this the browser would reconnect forever to a
 * run that already finished.
 *
 * `live` is what the durable trace already says about the run. A finished
 * execution is never streamed: the trace is complete, and a subscription for
 * it would hold an idle connection open for as long as the page is.
 */
export function executionEvents(executionID: () => string, live: () => boolean = () => true) {
	let events = $state<ExecutionEvent[]>([]);
	let connected = $state(false);
	let finished = $state(false);
	// Every read of the run changes what these look at. The stream opens anew only
	// when their answer does.
	const id = $derived(executionID());
	const open = $derived(live());

	$effect(() => {
		if (!id || !open) return;

		events = [];
		connected = false;
		finished = false;

		const source = new EventSource(`/api/v1/executions/${encodeURIComponent(id)}/events`);
		const onOpen = () => (connected = true);
		const onMessage = (message: MessageEvent<string>) => {
			let event: ExecutionEvent;
			try {
				event = JSON.parse(message.data) as ExecutionEvent;
			} catch {
				return;
			}
			events = [...(startsOver(event) ? beforeStartingOver(events) : events), event];
			if (isTerminal(event.type)) {
				finished = true;
				source.close();
				connected = false;
			}
		};

		source.addEventListener('open', onOpen);
		// The server names each event, so there is no default `message` type to
		// listen on; every known name routes to the same handler.
		for (const name of EXECUTION_EVENT_NAMES) {
			source.addEventListener(name, onMessage as EventListener);
		}
		source.addEventListener('error', () => (connected = false));

		return () => source.close();
	});

	return {
		get events() {
			return events;
		},
		get connected() {
			return connected;
		},
		get finished() {
			return finished;
		}
	};
}

/**
 * Folds live events into node statuses.
 *
 * The durable trace stays authoritative; this only fills in what has happened
 * since it was fetched, so a refresh and a live update converge on the same
 * picture.
 */
export function applyEvents(
	runs: Map<string, ExecutionNodeRunResource>,
	events: ExecutionEvent[]
): Map<string, string> {
	const statuses = new Map<string, string>();
	for (const [nodeID, run] of runs) statuses.set(nodeID, run.status);
	for (const event of events) {
		if (event.type === 'execution.cancelled') {
			// The run stopped where it stood: a node the feed last left waiting
			// or running is where the cancellation landed, not still in flight.
			for (const [nodeID, status] of statuses) {
				if (status === 'waiting' || status === 'running') statuses.set(nodeID, 'cancelled');
			}
			continue;
		}
		if (!event.nodeId || !event.status) continue;
		statuses.set(event.nodeId, event.status);
	}
	return statuses;
}

/**
 * Folds every `code.console` event a node has emitted on the live feed into
 * one ordered console.
 *
 * This is what a manual run shows before the node's own run row exists in the
 * fetched trace: the trace is only refetched once the whole execution ends
 * (see the execution detail page), so for as long as a run is in flight this
 * is the only place a Code node's `console.log` output comes from. Once the
 * trace is refetched, the caller prefers `parseConsole` on the persisted
 * `NodeRun.console` instead — see FEAT-x9gq0s's notes for why the two are not
 * merged.
 */
export function liveConsole(nodeID: string, events: ExecutionEvent[]): ConsoleDetail {
	const lines: ConsoleDetail['lines'] = [];
	let truncated = false;
	for (const event of events) {
		if (event.type !== 'code.console' || event.nodeId !== nodeID) continue;
		const detail = parseConsole(event.data);
		if (!detail) continue;
		lines.push(...detail.lines);
		truncated = truncated || detail.truncated;
	}
	return { lines, truncated };
}

/** The execution-level status implied by the latest event, if any. */
export function latestExecutionStatus(events: ExecutionEvent[]): string | null {
	for (let index = events.length - 1; index >= 0; index -= 1) {
		const event = events[index];
		if (event.type.startsWith('execution.') && event.status) return event.status;
	}
	return null;
}

/** The wait modes that end on their own at a known time (internal/engine/approval.go). */
const TIMER_WAIT_MODES: Record<string, true> = { interval: true, until: true };

/**
 * The node-run rows the live feed has delivered that the fetched trace does
 * not hold yet.
 *
 * A `node.completed` or `node.failed` event is published after its row is
 * durable and carries the same sequence, status and projected output, so it
 * stands in for the row until the trace is fetched again. A row the trace
 * already has wins: it is the record, and the event is its announcement.
 */
function liveRows(nodeRuns: ExecutionNodeRunResource[] | null | undefined, events: ExecutionEvent[]): ExecutionNodeRunResource[] {
	const rows = [...(nodeRuns ?? [])];
	const held = new Set(rows.map((row) => `${row.nodeId}\u0000${row.sequence}`));
	const announced = new Map<string, ExecutionNodeRunResource>();
	for (const event of events) {
		if ((event.type !== 'node.completed' && event.type !== 'node.failed') || !event.nodeId || !event.status || !event.sequence) continue;
		const key = `${event.nodeId}\u0000${event.sequence}`;
		if (held.has(key)) continue;
		announced.set(key, { nodeId: event.nodeId, sequence: event.sequence, attempt: 1, runIndex: event.runIndex ?? 0, status: event.status, output: event.data, startedAt: event.at });
	}
	return [...rows, ...announced.values()];
}

/**
 * What a canvas shows for a run: one view per node and per connection.
 *
 * The fetched trace and the live feed fold into the same picture, so the
 * editor canvas (events only, then the finished trace) and the replay (trace,
 * then events) read one function. Counts come from the rows; the feed adds
 * what no row can say yet — that a node is running, or suspended in a wait and
 * until when.
 */
export function runOverlayViews(
	document: Pick<Document, 'nodes' | 'connections'>,
	definitions: Definition[],
	nodeRuns: ExecutionNodeRunResource[] | null | undefined,
	events: ExecutionEvent[] = []
): { nodes: Map<string, NodeRunView>; edges: Map<string, EdgeRunView> } {
	const rows = liveRows(nodeRuns, events);
	const nodes = nodeRunViews(document.nodes, definitions, rows);

	// The last thing the feed said about each node, in order: a node that
	// started again after finishing is running, and one that finished after
	// waiting is no longer waiting.
	const live = new Map<string, { status: string; resumeAt?: string }>();
	for (const event of events) {
		if (event.type === 'execution.cancelled') {
			for (const [nodeID, state] of live) {
				if (state.status === 'waiting' || state.status === 'running') live.set(nodeID, { status: 'cancelled' });
			}
			continue;
		}
		if (!event.nodeId) continue;
		if (event.type === 'execution.waiting') {
			const detail = (event.data ?? {}) as { mode?: unknown; expiresAt?: unknown; continuesAtLimit?: unknown };
			// A person's answer can have a limit too, at which the run goes on without it.
			const goesOn = (typeof detail.mode === 'string' && TIMER_WAIT_MODES[detail.mode] === true) || detail.continuesAtLimit === true;
			live.set(event.nodeId, goesOn && typeof detail.expiresAt === 'string' ? { status: 'waiting', resumeAt: detail.expiresAt as string } : { status: 'waiting' });
			continue;
		}
		if (event.type.startsWith('node.') && event.status) live.set(event.nodeId, { status: event.status });
	}
	for (const [nodeID, state] of live) {
		// A finished node's status is the rows' to decide (a pruned tail row
		// must not unseat the run that has data); the feed only speaks for a
		// node still in flight, or stopped where it stood.
		if (state.status !== 'running' && state.status !== 'waiting' && state.status !== 'cancelled') continue;
		const view = nodes.get(nodeID);
		if (state.status === 'cancelled' && view && view.status !== 'running' && view.status !== 'waiting') continue;
		const next: NodeRunView = { ...view, status: state.status };
		delete next.issue;
		if (state.resumeAt) next.resumeAt = state.resumeAt;
		nodes.set(nodeID, next);
	}

	// A sub-node's own row is the configuration it handed its agent before
	// the agent started (BUG-q3jhz8). What it did is the calls made through it.
	const attachments = attachmentsOf(document.connections);
	if (attachments.size > 0) {
		const calls = runCalls(nodeRuns, events);
		const names = new Map((document.nodes ?? []).map((node) => [node.id, node.name]));
		for (const [nodeID, attachment] of attachments) {
			if (!isHandoff(nodes.get(nodeID)?.status)) continue;
			const through = callsThrough(attachment, names.get(nodeID) ?? '', calls);
			if (through === null) {
				if (attachment.parents.some((parent) => parentRan(nodes.get(parent)?.status))) nodes.set(nodeID, { status: 'succeeded' });
				else nodes.delete(nodeID);
			} else if (through.length > 0) nodes.set(nodeID, { status: callsRunStatus(through), runs: through.length });
			else nodes.delete(nodeID);
		}
	}

	const edges = new Map<string, EdgeRunView>();
	const counts = edgeItemCounts(document.connections, document.nodes, definitions, rows);
	for (const connection of document.connections ?? []) {
		// An attachment wire carries configuration, not items.
		if (attachments.has(connection.source.nodeId)) continue;
		const items = counts.get(connection.id);
		const running = connection.kind === 'main' && nodes.get(connection.source.nodeId)?.status === 'running';
		if (items === undefined && !running) continue;
		const view: EdgeRunView = {};
		if (items !== undefined) view.items = items;
		if (running) view.running = true;
		edges.set(connection.id, view);
	}
	return { nodes, edges };
}
