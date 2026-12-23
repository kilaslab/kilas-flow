import type { Component } from 'svelte';

import Ban from '@lucide/svelte/icons/ban';
import Check from '@lucide/svelte/icons/check';
import CircleDashed from '@lucide/svelte/icons/circle-dashed';
import Clock from '@lucide/svelte/icons/clock';
import History from '@lucide/svelte/icons/history';
import LoaderCircle from '@lucide/svelte/icons/loader-circle';
import Minus from '@lucide/svelte/icons/minus';
import PencilLine from '@lucide/svelte/icons/pencil-line';
import Pin from '@lucide/svelte/icons/pin';
import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
import X from '@lucide/svelte/icons/x';

import * as m from '#lib/paraglide/messages.js';
import type { Connection, Definition, ExecutionNodeRunResource, Node } from '#lib/api/generated/models/index.js';
import { resolveDefinition } from './document';
import { resolvedPorts } from './ports';

/**
 * `skipped` names a node that did not run, as against one that ran and failed —
 * the inspector must not show those the same way.
 *
 * It arrives from two places and both mean the same thing to a reader. The
 * server sends it for a node the runner pruned because no incoming item channel
 * delivered anything, which is the untaken arm of a branch. The client falls
 * back to it for a node with no run record at all, which is a node the
 * execution never got as far as.
 */
export type NodeRunStatus = string | 'skipped';

/** Item shape carried on a node-run output port. */
type OutputItem = { json?: unknown; binary?: Record<string, BinaryReference> };

/**
 * What an item carries in place of a payload.
 *
 * The bytes live in the server's binary store, keyed by tenant, execution and
 * this id. Only this metadata comes with the run, so the inspector can list an
 * attachment without being handed a multi-megabyte response; the bytes are
 * fetched one file at a time when the reader asks (see `binary-file.ts`).
 */
export type BinaryReference = {
	id: string;
	fileName?: string;
	mediaType?: string;
	size?: number;
};

/** One attachment, with enough context to say which item it came off. */
export type Attachment = {
	/** Index of the output port slot the item sat on. */
	port: number;
	/** Index of the item within that slot. */
	item: number;
	/** The binary property name the node attached it under. */
	property: string;
	reference: BinaryReference;
};

/**
 * Every binary reference a node run produced, flattened for display.
 *
 * The list itself shows name, type and size; the bytes stay on the server
 * until View or Download fetches that one file.
 */
export function binaryAttachments(output: unknown): Attachment[] {
	if (!Array.isArray(output)) return [];

	const attachments: Attachment[] = [];
	output.forEach((slot, port) => {
		if (!Array.isArray(slot)) return;
		(slot as OutputItem[]).forEach((item, index) => {
			const binary = item?.binary;
			if (!binary || typeof binary !== 'object') return;
			for (const [property, reference] of Object.entries(binary)) {
				if (!reference || typeof reference !== 'object' || typeof reference.id !== 'string') continue;
				attachments.push({ port, item: index, property, reference });
			}
		});
	});
	return attachments;
}

/** The decimal unit ladder, one catalog message per rung, smallest first. */
const SIZE_UNITS: ((inputs: { value: string | number }) => string)[] = [
	m.executions_size_kilobytes,
	m.executions_size_megabytes,
	m.executions_size_gigabytes,
	m.executions_size_terabytes
];

/**
 * A byte count a person can read.
 *
 * Decimal units, because that is what every file manager and every download
 * dialog a user has seen reports, and an attachment is a file to them.
 */
export function formatBytes(size: number | undefined): string {
	if (size === undefined || !Number.isFinite(size) || size < 0) return m.executions_size_unknown();
	if (size < 1000) return m.executions_size_bytes({ value: size });
	let value = size / 1000;
	let unit = 0;
	while (value >= 1000 && unit < SIZE_UNITS.length - 1) {
		value /= 1000;
		unit += 1;
	}
	return SIZE_UNITS[unit]({ value: value < 10 ? value.toFixed(1) : Math.round(value) });
}

/**
 * Groups a node-run trace by node, each list in execution order.
 *
 * Every run is kept: a node inside a loop ran once per iteration, and collapsing
 * them to one row is what left those iterations unreachable in the UI — the
 * inspector showed a pruned tail row ("Not reached") over iterations that held
 * the data. Attempts of the same sequence sort after earlier ones, so a retry
 * stays with the run it retried.
 */
export function nodeRunsByNode(
	nodeRuns: ExecutionNodeRunResource[] | null | undefined
): Map<string, ExecutionNodeRunResource[]> {
	const groups = new Map<string, ExecutionNodeRunResource[]>();
	for (const run of nodeRuns ?? []) {
		const group = groups.get(run.nodeId);
		if (group) group.push(run);
		else groups.set(run.nodeId, [run]);
	}
	for (const group of groups.values()) {
		group.sort((left, right) => left.sequence - right.sequence || left.attempt - right.attempt || left.startedAt.localeCompare(right.startedAt));
	}
	return groups;
}

/**
 * The runs a user can step through for one node: every run and retry, without
 * the bookkeeping row the runner leaves when it prunes a loop body's tail
 * (status `skipped`). Counting it put "Run 3 of 4" beside a badge that said
 * "3 runs". A node that was never reached keeps its one row, so the inspector
 * can still say so.
 */
export function selectableNodeRuns(group: ExecutionNodeRunResource[]): ExecutionNodeRunResource[] {
	const ran = group.filter((run) => run.status !== 'skipped');
	return ran.length > 0 ? ran : group;
}

/**
 * The run of a node whose data the inspector should show: the latest that
 * actually has one. A runner-pruned tail row (status `skipped`) decides
 * nothing — a node that ran three times and then had its bookkeeping row pruned
 * must not read "Not reached" — while a genuine retry (a later attempt that
 * failed or succeeded) still wins, because it is what decided the run.
 */
export function preferredNodeRun(group: ExecutionNodeRunResource[]): ExecutionNodeRunResource | null {
	for (let index = group.length - 1; index >= 0; index--) {
		if (group[index].status !== 'skipped') return group[index];
	}
	return group.length > 0 ? group[group.length - 1] : null;
}

/**
 * Reduces a node-run trace to the run that decides each node's status: the
 * latest attempt that is not a pruned `skipped` bookkeeping row.
 *
 * Retries append attempts rather than replacing them, so the canvas must show
 * the outcome that actually decided the run, not the first try.
 */
export function latestNodeRuns(
	nodeRuns: ExecutionNodeRunResource[] | null | undefined
): Map<string, ExecutionNodeRunResource> {
	const latest = new Map<string, ExecutionNodeRunResource>();
	for (const [nodeId, group] of nodeRunsByNode(nodeRuns)) {
		const preferred = preferredNodeRun(group);
		if (preferred) latest.set(nodeId, preferred);
	}
	return latest;
}

export function nodeRunStatus(nodeID: string, runs: Map<string, ExecutionNodeRunResource>): NodeRunStatus {
	return runs.get(nodeID)?.status ?? 'skipped';
}

/**
 * The node types that print to a console, which the Console tab is offered
 * for: the JavaScript Code node (`nodes/jscode.go`), and the Coding Agent node
 * (`nodes/coding_agent.go`), which prints what its agent does.
 */
const PRINTING_NODE_TYPES = new Set(['kilasflow.jsCode', 'kilasflow.codingAgent']);

export function printsToConsole(nodeType: string | undefined): boolean {
	return nodeType !== undefined && PRINTING_NODE_TYPES.has(nodeType);
}

/** One line a node printed, such as a Code node's `console.log`/`info`/`warn`/`error`/`debug`. */
export type ConsoleLine = { level: string; text: string; at?: string };

/** What a node's run printed, parsed off `NodeRun.Console` or one live `code.console` event's `data`. */
export type ConsoleDetail = { lines: ConsoleLine[]; truncated: boolean };

/**
 * Reads a node's console output from the server's untyped `unknown`.
 *
 * The API types `NodeRun.console` and a `code.console` event's `data` as
 * unknown — both carry the same `engine.ConsoleDetail` shape, so this one
 * parser reads both. A line with no text is dropped, and a missing level
 * reads as `log`, matching the Go side's own zero value.
 *
 * `null` means "nothing recorded", which is the case for every node that is
 * silent by nature as much as it is for one that printed nothing — the caller
 * tells those apart from the node's type, not from this parse.
 */
export function parseConsole(value: unknown): ConsoleDetail | null {
	if (value === null || typeof value !== 'object' || Array.isArray(value)) return null;
	const record = value as Record<string, unknown>;
	const lines: ConsoleLine[] = [];
	for (const line of Array.isArray(record.lines) ? record.lines : []) {
		if (line === null || typeof line !== 'object') continue;
		const { level, text, at } = line as Record<string, unknown>;
		if (typeof text !== 'string') continue;
		lines.push({ level: typeof level === 'string' && level ? level : 'log', text, at: typeof at === 'string' ? at : undefined });
	}
	const truncated = record.truncated === true;
	return lines.length > 0 || truncated ? { lines, truncated } : null;
}

/** The most warnings shown for a run: past these, one more line helps nobody. */
const MOST_WARNINGS = 20;

/** One thing a run wants looked at although it succeeded, and the step that said it. */
export type RunWarning = { nodeID: string; text: string };

/**
 * What the steps of a run warned about, each once, in the order they ran.
 *
 * A step whose own code prints (Code, Coding Agent) has a Console tab, and
 * what it calls a warning is its author's business; any other step warns only
 * when the server found something the run's status does not say, such as fields
 * a data table had no column for.
 */
export function runWarnings(
	nodeRuns: readonly { nodeId: string; console?: unknown }[] | null | undefined,
	nodes: readonly { id: string; type: string }[] | null | undefined
): RunWarning[] {
	const typeOf = new Map((nodes ?? []).map((node) => [node.id, node.type]));
	const warnings: RunWarning[] = [];
	const seen = new Set<string>();
	for (const run of nodeRuns ?? []) {
		if (!run.console || printsToConsole(typeOf.get(run.nodeId))) continue;
		for (const line of parseConsole(run.console)?.lines ?? []) {
			const key = `${run.nodeId}\u0000${line.text}`;
			if (line.level !== 'warn' || seen.has(key)) continue;
			seen.add(key);
			warnings.push({ nodeID: run.nodeId, text: line.text });
			if (warnings.length === MOST_WARNINGS) return warnings;
		}
	}
	return warnings;
}

/**
 * How many of the workflow's steps a finished run went through, or null when
 * it went through all of them and there is nothing to add. A step that is
 * switched off and a note on the canvas are not steps of the run.
 */
export function runStepCount(
	nodeRuns: readonly { nodeId: string; status: string }[] | null | undefined,
	nodes: readonly { id: string; type: string; disabled?: boolean }[] | null | undefined,
	definitions: readonly { type: string; inputs?: readonly unknown[] | null; outputs?: readonly unknown[] | null }[]
): { ran: number; total: number } | null {
	const notes = new Set(definitions.filter((definition) => !definition.inputs?.length && !definition.outputs?.length).map((definition) => definition.type));
	const steps = (nodes ?? []).filter((node) => !node.disabled && !notes.has(node.type));
	const reached = new Set((nodeRuns ?? []).filter((run) => run.status !== 'skipped').map((run) => run.nodeId));
	const ran = steps.filter((node) => reached.has(node.id)).length;
	return ran > 0 && ran < steps.length ? { ran, total: steps.length } : null;
}

/** warn and error stand out from ordinary output; debug recedes. */
export function consoleTone(level: string): string {
	switch (level) {
		case 'error':
			return 'text-destructive';
		case 'warn':
			return 'text-warning';
		case 'debug':
			return 'text-muted-foreground';
		default:
			return '';
	}
}

/**
 * Counts the items each connection carried, summed across a source node's runs.
 *
 * A node run's output is an array of port slots in the definition's declared
 * output order, so a connection's count is the length of the slot matching its
 * source port. A node inside a loop produced one run per iteration, and showing
 * only the last iteration's slot read as "0 items" over a loop that carried
 * five — so every iteration counts. Within one sequence the latest attempt
 * wins (a retry replaces its attempt, it does not add to it). Connections whose
 * source never recorded an output are left out entirely: "no data yet" must not
 * read as "zero items".
 */
export function edgeItemCounts(
	connections: Connection[] | null | undefined,
	nodes: Node[] | null | undefined,
	definitions: Definition[],
	nodeRuns: ExecutionNodeRunResource[] | null | undefined
): Map<string, number> {
	const nodeByID = new Map((nodes ?? []).map((node) => [node.id, node]));
	const counts = new Map<string, number>();
	const groups = nodeRunsByNode(nodeRuns);

	for (const connection of connections ?? []) {
		const source = nodeByID.get(connection.source.nodeId);
		if (!source) continue;
		const definition = resolveDefinition(source.type, source.typeVersion, definitions);
		if (!definition) continue;
		// resolvedPorts, not the bare definition: the error branch of a node on
		// "continue using error output" is a port the compiler adds, and the
		// items it carried belong on the edge just as much as a success run's.
		const portIndex = resolvedPorts(source, definition).outputs.findIndex((port) => port.name === connection.source.port);
		if (portIndex < 0) continue;

		const latestAttemptBySequence = new Map<number, ExecutionNodeRunResource>();
		for (const run of groups.get(connection.source.nodeId) ?? []) {
			const current = latestAttemptBySequence.get(run.sequence);
			if (!current || run.attempt > current.attempt) latestAttemptBySequence.set(run.sequence, run);
		}

		let total = 0;
		let recorded = false;
		for (const run of latestAttemptBySequence.values()) {
			if (!Array.isArray(run.output)) continue;
			const slot = run.output[portIndex];
			if (!Array.isArray(slot)) continue;
			total += (slot as OutputItem[]).length;
			recorded = true;
		}
		if (recorded) counts.set(connection.id, total);
	}
	return counts;
}

export function executionDurationMs(execution: { startedAt: string; finishedAt?: string }): number | null {
	if (!execution.finishedAt) return null;
	const started = Date.parse(execution.startedAt);
	const finished = Date.parse(execution.finishedAt);
	if (Number.isNaN(started) || Number.isNaN(finished)) return null;
	return finished - started;
}

export function formatDuration(milliseconds: number | null | undefined): string {
	if (milliseconds === null || milliseconds === undefined || Number.isNaN(milliseconds)) {
		return m.executions_duration_unknown();
	}
	if (milliseconds < 1000) return m.executions_duration_milliseconds({ value: Math.round(milliseconds) });
	if (milliseconds < 60_000) {
		return m.executions_duration_seconds({ value: Math.round(milliseconds / 100) / 10 });
	}
	const minutes = Math.floor(milliseconds / 60_000);
	const seconds = Math.round((milliseconds % 60_000) / 1000);
	return m.executions_duration_minutes_seconds({ minutes, seconds });
}

/** A recorded value as indented JSON, for a payload or an error shown whole. */
export function prettyJSON(value: unknown): string {
	if (value === undefined || value === null) return 'null';
	try {
		return JSON.stringify(value, null, 2);
	} catch {
		return String(value);
	}
}

/**
 * What the server writes before a node's own words: `node "Send": ` on the
 * node's record, `execute node "Send": ` on the run's (engine nodeFailure).
 */
const NODE_PREFIX = /^(?:execute )?node "((?:[^"\\]|\\.)*)": (?=\S)/;

/**
 * What it writes before a service's own explanation of a refused call
 * (internal/routing refusedCall): `POST /api/messages returned 409 (resource
 * conversation, operation send): `. Only when an explanation follows; a refusal
 * without one has nothing better to show than its status.
 */
const REFUSED_CALL_PREFIX = /^[A-Z]+ \S* ?returned \d{3}(?: \([^()]*\))?: (?=\S)/;

/**
 * A recorded failure as a reader needs it: `sentence` is what went wrong, in
 * the words of whoever refused, and `node` is the node that failed, for a place
 * that does not name it already. The request, its status and the error code are
 * in the record, which RecordedError unfolds whole.
 */
export function describeError(error: unknown): { sentence: string; node?: string } {
	let sentence = errorMessage(error);
	let node: string | undefined;
	// Runs recorded before the server stopped naming a node twice name it twice.
	for (let named = NODE_PREFIX.exec(sentence); named; named = NODE_PREFIX.exec(sentence)) {
		node = named[1].replace(/\\(["\\])/g, '$1');
		sentence = sentence.slice(named[0].length);
	}
	return { sentence: sentence.replace(REFUSED_CALL_PREFIX, ''), ...(node ? { node } : {}) };
}

/** Why a finished run did not succeed, in the one line the editor has for it. */
export function runFailureLine(execution: { status: string; error?: unknown }): string {
	if (errorMessage(execution.error, '') === '') return m.workflows_execution_status({ status: statusLabel(execution.status).toLowerCase() });
	const { node, sentence } = describeError(execution.error);
	return node ? `${node}: ${sentence}` : sentence;
}

function errorMessage(error: unknown, fallback: string = m.executions_run_failed()): string {
	if (typeof error === 'string') return error;
	if (error !== null && typeof error === 'object') {
		const record = error as Record<string, unknown>;
		if (typeof record.message === 'string' && record.message) return record.message;
		if (typeof record.code === 'string' && record.code) return record.code;
	}
	return fallback;
}

/**
 * What a waiting execution offers its reader.
 *
 * A run that asks somebody something (an agent's tool call that needs a yes, a
 * message sent for approval) shows the question and the page that answers it.
 *
 * Only an approval wait has a decision to record, so only it gets the approval
 * page; the API links one for no other mode. A timer wait says when it
 * resumes. Anything else waits on a call to its resume URL.
 */
export type WaitingNotice = { kind: 'question'; question: string; url?: string } | { kind: 'approval'; approvalUrl: string } | { kind: 'timer'; resumeAt: string } | { kind: 'call' };

export function waitingNotice(execution: { approvalUrl?: string; resumeAt?: string; resumeUrl?: string; waitingQuestion?: string }): WaitingNotice {
	if (execution.waitingQuestion) return { kind: 'question', question: execution.waitingQuestion, url: execution.resumeUrl };
	if (execution.approvalUrl) return { kind: 'approval', approvalUrl: execution.approvalUrl };
	if (execution.resumeAt) return { kind: 'timer', resumeAt: execution.resumeAt };
	return { kind: 'call' };
}

/** A calendar day (2001-05-12), which has no time zone to be moved by. */
export function formatDay(value: string, locale?: string): string {
	return new Date(`${value}T00:00:00Z`).toLocaleDateString(locale, { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' });
}

export function formatTimestamp(value: string | undefined, locale?: string): string {
	if (!value) return m.executions_timestamp_unknown();
	const date = new Date(value);
	// Year 1 is robfig/cron's zero time, not a real run: an impossible cron
	// used to have it stored as lastRunAt/nextRunAt and shown as "Jan 1,
	// 07:07:12" (BUG-g7ffj1). It reads the same as no timestamp at all.
	if (Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) {
		return m.executions_timestamp_unknown();
	}
	// `locale` is the embed's: a host that named its editor's language wants
	// its dates in it too. Left out, the browser's own locale decides, which
	// is what the dashboard has always done.
	return date.toLocaleString(locale, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

/**
 * The semantic register a status renders in (FEAT-r8ph93).
 *
 * The brand accent is reserved for the primary action, selection, focus and
 * links; a status — run state, workflow state, revision role — always speaks
 * in one of the four state hues or in neutral, whatever surface paints it.
 * `waiting` rides `info` because it is a run in flight that paused for input,
 * not a fault; `cancelled`/`cancelling` ride `warning` because a person
 * stopped them, which is news even when nothing failed.
 */
export type StatusToken = 'success' | 'danger' | 'warning' | 'info' | 'neutral';

/** The one status→token map every status-painting surface reads. */
export function statusToken(status: string): StatusToken {
	switch (status) {
		case 'succeeded':
		case 'published':
		case 'active':
			return 'success';
		case 'failed':
			return 'danger';
		case 'running':
		case 'queued':
		case 'waiting':
			return 'info';
		case 'cancelled':
		case 'cancelling':
		case 'unpublished':
			return 'warning';
		default:
			// skipped, pinned, reused, draft, paused, the server's trigger tokens and
			// anything unknown: neutral, never the accent.
			return 'neutral';
	}
}

/** Utility classes per register, on the *-subtle tokens the contrast pairs hold. */
const TONE_CLASSES: Record<StatusToken, string> = {
	success: 'bg-(--kf-success-subtle) text-(--kf-success) border-(--kf-success)/30',
	danger: 'bg-(--kf-danger-subtle) text-(--kf-danger) border-(--kf-danger)/30',
	warning: 'bg-(--kf-warning-subtle) text-(--kf-warning) border-(--kf-warning)/30',
	info: 'bg-(--kf-info-subtle) text-(--kf-info) border-(--kf-info)/30',
	neutral: 'bg-muted text-muted-foreground border-border'
};

/**
 * Tailwind classes per status, so list rows and canvas badges agree.
 *
 * Every register paints its text on its own subtle tint, which is the pair
 * tokens.contrast.test.ts holds at ≥4.5:1 in both themes — the failed text no
 * longer needs the old foreground mix-in, and running/waiting no longer borrow
 * the accent.
 */
export function statusTone(status: string): string {
	return TONE_CLASSES[statusToken(status)];
}

/**
 * The glyph a status renders with, or null for one this map does not know
 * (the caller draws a dot). A status never travels on colour alone.
 */
const STATUS_ICONS: Record<string, Component> = {
	succeeded: Check,
	published: Check,
	active: Check,
	failed: X,
	running: LoaderCircle,
	queued: Clock,
	waiting: Clock,
	cancelled: Ban,
	cancelling: CircleDashed,
	unpublished: Ban,
	skipped: Minus,
	pinned: Pin,
	reused: History,
	draft: PencilLine
};

export function statusIcon(status: string): Component | null {
	return STATUS_ICONS[status] ?? null;
}

/**
 * The status labels the catalogs carry, including the client-only `skipped`.
 *
 * Declared rather than switched on, so every message keeps a reference the
 * tree-shaker can see, and a status with no entry (`manual`, `schedule` — the
 * server's trigger tokens) falls through to the capitalised token below.
 */
const STATUS_LABELS: Partial<Record<string, () => string>> = {
	queued: m.executions_status_queued,
	running: m.executions_status_running,
	cancelling: m.executions_status_cancelling,
	waiting: m.executions_status_waiting,
	succeeded: m.executions_status_succeeded,
	failed: m.executions_status_failed,
	cancelled: m.executions_status_cancelled,
	skipped: m.executions_status_skipped,
	pinned: m.executions_status_pinned,
	reused: m.executions_status_reused
};

/** Human label for a status, including the client-only `skipped`. */
export function statusLabel(status: string): string {
	return STATUS_LABELS[status]?.() ?? status.charAt(0).toUpperCase() + status.slice(1);
}

/**
 * The trigger tokens a run is recorded with, mirroring `execution.Trigger` in
 * internal/execution/records.go and the filter `parseExecutionTrigger`
 * accepts, in the order a filter offers them.
 */
export const EXECUTION_TRIGGERS = ['manual', 'webhook', 'schedule', 'poll', 'hostEvent', 'tool', 'subworkflow'] as const;

export type ExecutionTrigger = (typeof EXECUTION_TRIGGERS)[number];

const TRIGGER_LABELS: Record<ExecutionTrigger, () => string> = {
	manual: m.executions_trigger_manual,
	webhook: m.executions_trigger_webhook,
	schedule: m.executions_trigger_schedule,
	poll: m.executions_trigger_poll,
	hostEvent: m.executions_trigger_host_event,
	tool: m.executions_trigger_tool,
	subworkflow: m.executions_trigger_subworkflow
};

/**
 * Human label for a run's trigger, in the reader's language.
 *
 * The dashboard still prints triggers through `statusLabel`'s capitalised
 * fallback; the embedded run list and trace use this, because a host that
 * asked for Indonesian must not get "HostEvent". A token this build does not
 * know (a trigger added server-side later) falls back the same way.
 */
export function triggerLabel(trigger: string): string {
	return (TRIGGER_LABELS as Partial<Record<string, () => string>>)[trigger]?.() ?? statusLabel(trigger);
}

/**
 * The run-state visual language (FEAT-4bvcrb): the handful of treatments a
 * node tile can wear for a run, on the editor canvas and on the replay alike.
 *
 * A raw status folds into one of these so the two canvases cannot drift: each
 * state is drawn by `run-state-decoration.svelte` plus the `data-run-state`
 * rules in app.css, and carries a shape of its own (badge silhouette, ring,
 * border style) so it never travels on hue alone. `disabled` and `pinned` are
 * the other two states of the language; they belong to the document rather
 * than to a run, so they ride `data-disabled` and the pin badge instead.
 */
export type RunState = 'running' | 'success' | 'warning' | 'error' | 'waiting' | 'skipped';

/** Why a node that succeeded still reads as a warning. */
export type RunIssue = 'tolerated' | 'empty';

/** What one node shows for a run. */
export type NodeRunView = {
	/** The raw status: a server node-run status, or `waiting`/`running` off the live feed. */
	status: string;
	/** Items the node put out, summed over its ports and its runs; a loop entry counts each item once. */
	items?: number;
	/** How many times the node ran; a loop body runs once per iteration. */
	runs?: number;
	/** When a timer wait resumes (RFC 3339). */
	resumeAt?: string;
	issue?: RunIssue;
};

export function runState(view: Pick<NodeRunView, 'status' | 'issue'> | null | undefined): RunState | null {
	if (!view) return null;
	switch (view.status) {
		case 'succeeded':
			return view.issue ? 'warning' : 'success';
		case 'reused':
			// Fed from the last run by a partial one: it has data, so it reads
			// as a success, and the caption says where the data came from.
			return 'success';
		case 'failed':
			return 'error';
		case 'running':
		case 'queued':
			return 'running';
		case 'waiting':
			return 'waiting';
		case 'cancelled':
		case 'cancelling':
			return 'warning';
		case 'skipped':
			return 'skipped';
		default:
			// `pinned` (the node never ran; its pin was fed) and anything
			// unknown: no run treatment. The pin badge speaks for the first.
			return null;
	}
}

const RUN_STATE_ICONS: Record<Exclude<RunState, 'skipped'>, Component> = {
	running: LoaderCircle,
	success: Check,
	warning: TriangleAlert,
	error: X,
	waiting: Clock
};

/** The badge glyph of a run state; `skipped` has no badge. */
export function runStateIcon(state: RunState | null): Component | null {
	return state && state !== 'skipped' ? RUN_STATE_ICONS[state] : null;
}

/**
 * The state in words, for assistive technology and the badge's tooltip:
 * "Succeeded, 3 items, 2 runs". The same parts the badge and the caption draw.
 */
export function runStateLabel(view: NodeRunView): string {
	const parts = [statusLabel(view.status)];
	if (view.issue === 'tolerated') parts.push(m.canvas_run_issue_tolerated());
	if (view.issue === 'empty') parts.push(m.canvas_run_issue_empty());
	else if (view.items !== undefined) parts.push(m.common_item_count({ count: view.items }));
	if ((view.runs ?? 0) > 1) parts.push(m.canvas_run_count({ count: view.runs! }));
	if (view.resumeAt) parts.push(m.executions_waiting_until({ time: formatTimestamp(view.resumeAt) }));
	return parts.join(', ');
}

/**
 * The line under a node's name that a badge has no room for: why a success
 * reads as a warning, how often a loop body ran, and when a timer wait
 * resumes. The reason is here rather than only in the badge's tooltip, which
 * a touch or keyboard user never sees.
 */
export function runCaption(view: NodeRunView | null | undefined): string | null {
	if (!view) return null;
	if (view.status === 'waiting' && view.resumeAt) return m.executions_waiting_until({ time: formatTimestamp(view.resumeAt) });
	const parts: string[] = [];
	if (view.status === 'succeeded' && view.issue === 'tolerated') parts.push(m.canvas_run_issue_tolerated());
	if (view.status === 'succeeded' && view.issue === 'empty') parts.push(m.canvas_run_issue_empty());
	// A partial run fed this node's output from the last run instead of
	// executing it: the count is real, the run is not this one's.
	if (view.status === 'reused') parts.push(m.canvas_run_reused());
	if ((view.runs ?? 0) > 1) parts.push(m.canvas_run_count({ count: view.runs! }));
	return parts.length > 0 ? parts.join(', ') : null;
}

/** A node that keeps going past its own failure, as `onErrorMode` reads it (internal/engine/runner.go). */
function toleratesFailure(node: Node): 'branch' | 'regular' | null {
	const settings = (node.settings ?? {}) as Record<string, unknown>;
	if (settings['onError'] === 'continueErrorOutput') return 'branch';
	if (settings['onError'] === 'continueRegularOutput') return 'regular';
	if (settings['onError'] === undefined && settings['continueOnFail'] === true) return 'regular';
	return null;
}

/**
 * Folds a node-run trace into what each node shows.
 *
 * The status is the run that decided the node (`preferredNodeRun`); the item
 * count sums every port of every run, the latest attempt of each sequence, the
 * way `edgeItemCounts` sums an edge. A loop entry is the exception: its `loop`
 * port hands each batch to the body and its `done` port hands the same items
 * on again, so it counts what left on `done` once the loop finished, and what
 * it has dispatched so far until then (`loopEntryItems`).
 *
 * A node that succeeded only because it was told to continue past a failure
 * is marked so it reads as a warning rather than a clean success. So is one
 * that put out nothing at all on ports something could have read, unless zero
 * is an ordinary answer for it (`emptyIsNormal`).
 */
export function nodeRunViews(nodes: Node[] | null | undefined, definitions: Definition[], nodeRuns: ExecutionNodeRunResource[] | null | undefined): Map<string, NodeRunView> {
	const nodeByID = new Map((nodes ?? []).map((node) => [node.id, node]));
	const views = new Map<string, NodeRunView>();
	for (const [nodeId, group] of nodeRunsByNode(nodeRuns)) {
		const decided = preferredNodeRun(group);
		if (!decided) continue;
		const view: NodeRunView = { status: decided.status };

		const latestBySequence = new Map<number, ExecutionNodeRunResource>();
		for (const run of group) {
			if (run.status === 'skipped') continue;
			const current = latestBySequence.get(run.sequence);
			if (!current || run.attempt >= current.attempt) latestBySequence.set(run.sequence, run);
		}
		if (latestBySequence.size > 0) view.runs = latestBySequence.size;

		const node = nodeByID.get(nodeId);
		const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : null;
		const ports = node && definition ? resolvedPorts(node, definition).outputs : [];
		const tolerance = node ? toleratesFailure(node) : null;
		const runs = [...latestBySequence.values()];
		let items = 0;
		let recorded = false;
		let tolerated = false;
		for (const run of runs) {
			if (!Array.isArray(run.output)) continue;
			recorded = true;
			(run.output as unknown[]).forEach((slot, index) => {
				if (!Array.isArray(slot)) return;
				items += slot.length;
				if (tolerance === 'branch' && ports[index]?.name === 'error' && slot.length > 0) tolerated = true;
				if (tolerance === 'regular' && (slot as OutputItem[]).some((item) => isRecord(item?.json) && item.json.error !== undefined)) tolerated = true;
			});
		}
		if (recorded && definition?.loopEntry) items = loopEntryItems(runs, ports);
		if (recorded) view.items = items;
		if (decided.status === 'succeeded') {
			if (tolerated) view.issue = 'tolerated';
			else if (recorded && items === 0 && ports.some((port) => port.kind === 'main') && !emptyIsNormal(node, ports, runs)) view.issue = 'empty';
		}
		views.set(nodeId, view);
	}
	return views;
}

/**
 * Nodes whose job is to pick items, so that picking none is an answer rather
 * than a sign something went wrong: a Filter whose conditions matched nothing,
 * a dedupe that found every item already seen.
 */
const SELECTING_NODE_TYPES = new Set(['kilasflow.filter', 'kilasflow.removeDuplicates']);

/**
 * Whether a node that put out nothing still did what it was asked. Zero items
 * is normal for a node that received none, for a node that selects items, and
 * for a router (IF, Switch, Loop), whose branches are taken or not by design.
 * The input is read off the trace; a run that recorded none keeps the warning.
 */
function emptyIsNormal(node: Node | undefined, ports: { kind: string }[], runs: ExecutionNodeRunResource[]): boolean {
	if (node && SELECTING_NODE_TYPES.has(node.type)) return true;
	if (ports.filter((port) => port.kind === 'main').length > 1) return true;
	let known = false;
	let received = 0;
	for (const run of runs) {
		if (!isRecord(run.input)) continue;
		known = true;
		for (const slot of Object.values(run.input)) if (Array.isArray(slot)) received += slot.length;
	}
	return known && received === 0;
}

/**
 * What a loop entry put out, counted once. Every iteration sends a batch out
 * on `loop` and nothing on `done`; the run that finishes sends everything the
 * body handed back out on `done` and nothing on `loop`. Summing both ports
 * counts each item twice, so a loop over 5 items read 10.
 */
function loopEntryItems(runs: ExecutionNodeRunResource[], ports: { name: string }[]): number {
	const done = ports.findIndex((port) => port.name === 'done');
	const loop = ports.findIndex((port) => port.name === 'loop');
	let dispatched = 0;
	let finished: number | null = null;
	for (const run of runs) {
		if (!Array.isArray(run.output)) continue;
		const output = run.output as unknown[];
		const out = loop >= 0 && Array.isArray(output[loop]) ? (output[loop] as unknown[]).length : 0;
		dispatched += out;
		if (done >= 0 && Array.isArray(output[done]) && out === 0) finished = (finished ?? 0) + (output[done] as unknown[]).length;
	}
	return finished ?? dispatched;
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === 'object' && !Array.isArray(value);
}
