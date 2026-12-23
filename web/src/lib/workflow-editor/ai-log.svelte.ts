import { SvelteMap } from 'svelte/reactivity';

import type { AICall, Connection, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
import type { ExecutionEvent } from './event-stream.svelte';

/** One model or tool call, and the node whose run made it. */
export type AiCall = AICall & { nodeId: string };

/**
 * The most calls one node keeps on screen. It is the server's own bound on a
 * stored log (`MaxCallLogEntries` in internal/ai/calllog.go), so a live run
 * and its replay stop at the same row.
 */
export const MAX_CALLS_PER_NODE = 1000;

/** The key a node's top-level calls are listed under. */
export function rootKey(nodeId: string): string {
	return `node:${nodeId}`;
}

function isCall(value: unknown): value is AICall {
	return typeof value === 'object' && value !== null && typeof (value as AICall).id === 'string' && typeof (value as AICall).kind === 'string';
}

/**
 * The call-log entries one live event carries: the half of a call the event
 * stands for, and the whole calls a tool made while it ran.
 */
export function callsOfEvent(event: ExecutionEvent): AICall[] {
	if (!event.type.startsWith('ai.') || typeof event.data !== 'object' || event.data === null) return [];
	const data = event.data as { call?: unknown; nested?: unknown };
	const calls: AICall[] = [];
	if (isCall(data.call)) calls.push(data.call);
	if (Array.isArray(data.nested)) calls.push(...data.nested.filter(isCall));
	return calls;
}

/**
 * Folds a later half of a call into what is held.
 *
 * A call is published when it starts and again when it ends, and each half
 * carries only its own fields, so the later one is laid over the earlier.
 */
export function mergeCall(held: AiCall | undefined, update: AICall, nodeId: string): AiCall {
	if (!held) return { ...update, nodeId };
	const truncated = held.truncated || update.truncated ? { ...held.truncated, ...update.truncated } : undefined;
	return { ...held, ...update, nodeId, ...(truncated ? { truncated } : {}) };
}

/**
 * The calls a canvas's run made, keyed so one event redraws one row.
 *
 * The panel that shows them reads a call by its id and a parent's children by
 * the parent's id, through reactive maps: an event writes the one call it is
 * about, and appends to one list when the call is new. Folding the feed into
 * a fresh tree per event — what the node overlay could afford for a few dozen
 * tiles — would re-render hundreds of rows for every token batch.
 */
export class AiLog {
	readonly calls = new SvelteMap<string, AiCall>();
	/** Child call ids by parent: a call's id, or `rootKey(nodeId)`. */
	readonly children = new SvelteMap<string, string[]>();
	/** Calls made past the per-node limit, by node. */
	readonly dropped = new SvelteMap<string, number>();

	#counts = new Map<string, number>();
	#overflow = new Set<string>();
	#fed = 0;

	/** The nodes that have calls, in the order their first call arrived. */
	get nodeIds(): string[] {
		const ids: string[] = [];
		for (const key of this.children.keys()) if (key.startsWith('node:')) ids.push(key.slice(5));
		return ids;
	}

	apply(nodeId: string, update: AICall): void {
		const held = this.calls.get(update.id);
		if (held) {
			this.calls.set(update.id, mergeCall(held, update, nodeId));
			return;
		}
		const count = this.#counts.get(nodeId) ?? 0;
		if (count >= MAX_CALLS_PER_NODE) {
			if (!this.#overflow.has(update.id)) {
				this.#overflow.add(update.id);
				this.dropped.set(nodeId, (this.dropped.get(nodeId) ?? 0) + 1);
			}
			return;
		}
		this.#counts.set(nodeId, count + 1);
		this.calls.set(update.id, mergeCall(undefined, update, nodeId));
		// A call whose parent never arrived is still a call: it is listed at
		// the top rather than lost.
		const parent = update.parentId && this.calls.has(update.parentId) ? update.parentId : rootKey(nodeId);
		this.children.set(parent, [...(this.children.get(parent) ?? []), update.id]);
	}

	applyEvent(event: ExecutionEvent): void {
		if (!event.nodeId) return;
		for (const call of callsOfEvent(event)) this.apply(event.nodeId, call);
	}

	/**
	 * Applies the events of a growing feed that have not been applied yet. A
	 * feed that got shorter is another run's, and starts the log over.
	 */
	applyFeed(events: ExecutionEvent[]): void {
		if (events.length < this.#fed) this.clear();
		for (let index = this.#fed; index < events.length; index += 1) this.applyEvent(events[index]);
		this.#fed = events.length;
	}

	/**
	 * Takes the stored logs of a fetched trace. The record wins over what the
	 * feed said: a stored call replaces the live one whole.
	 */
	seed(nodeRuns: ExecutionNodeRunResource[] | null | undefined): void {
		for (const run of nodeRuns ?? []) {
			if (!run.aiLog) continue;
			for (const call of run.aiLog.entries ?? []) {
				if (this.calls.has(call.id)) this.calls.set(call.id, { ...call, nodeId: run.nodeId });
				else this.apply(run.nodeId, call);
			}
			if (run.aiLog.droppedEntries) this.dropped.set(run.nodeId, Math.max(this.dropped.get(run.nodeId) ?? 0, run.aiLog.droppedEntries));
		}
	}

	clear(): void {
		this.calls.clear();
		this.children.clear();
		this.dropped.clear();
		this.#counts.clear();
		this.#overflow.clear();
		this.#fed = 0;
	}
}

/** One tree of calls on screen: a node's, or the ones a sub-node took part in. */
export type CallGroup = {
	key: string;
	/** The node the calls belong to; names the tree and heads it. */
	name: string;
	roots: string[];
	/** Lists `roots` alone, without the calls under them. */
	flat?: boolean;
	/** Calls made past the per-node limit. */
	dropped?: number;
};

/** What a sub-node of an AI node shows in place of its config descriptor. */
export type SubNodeCalls = {
	/** The AI nodes this sub-node is attached to. */
	parents: string[];
	kind: 'model' | 'tool';
};

const SUB_NODE_KINDS: Record<string, 'model' | 'tool'> = { ai_languageModel: 'model', ai_tool: 'tool' };

/**
 * Whether a node is a chat model or a tool attached to an AI node, and which.
 *
 * Such a node's own run produced only the descriptor it hands the agent; what
 * it did during the run is the calls the agent made through it.
 */
export function subNodeCalls(connections: Connection[] | null | undefined, nodeId: string): SubNodeCalls | null {
	let kind: 'model' | 'tool' | null = null;
	const parents: string[] = [];
	for (const connection of connections ?? []) {
		if (connection.source.nodeId !== nodeId) continue;
		const attached = SUB_NODE_KINDS[connection.kind];
		if (!attached) continue;
		kind ??= attached;
		if (attached === kind && !parents.includes(connection.target.nodeId)) parents.push(connection.target.nodeId);
	}
	return kind ? { parents, kind } : null;
}

/** Whether a graph has a node that calls a model or a tool, and so can have a log. */
export function hasAiNodes(connections: Connection[] | null | undefined): boolean {
	return (connections ?? []).some((connection) => connection.kind === 'ai_languageModel' || connection.kind === 'ai_tool');
}

/**
 * The ids of the calls a sub-node took part in: every model call of the AI
 * nodes a chat model is attached to, or the tool calls a tool node provided.
 */
export function callIdsOfSubNode(log: AiLog, attached: SubNodeCalls, nodeName: string): string[] {
	const ids: string[] = [];
	const visit = (key: string) => {
		for (const id of log.children.get(key) ?? []) {
			const call = log.calls.get(id);
			if (call && call.kind === attached.kind && (attached.kind === 'model' ? !call.parentId : call.source === nodeName)) ids.push(id);
			visit(id);
		}
	};
	for (const parent of attached.parents) visit(rootKey(parent));
	return ids;
}

/** What tells a model call apart from the other calls to the same model. */
export type CallTag = { kind: 'step' | 'repair' | 'summary'; n: number };

/**
 * The tag a model call's row carries beside its name: the turn of an agent's
 * loop it was, which repair of a chain's answer, or that it only shortened the
 * conversation. Without it an agent's
 * second turn and a chain's retry read as the same row as the call before
 * them, told apart only by where they sit.
 *
 * A first answer carries no tag, because it is the call every item makes and
 * a repair beside it is what stands out. A tool call, a model call a tool
 * made, and a call from a log stored before calls said why carry none either.
 */
export function callTag(call: Pick<AICall, 'kind' | 'purpose' | 'iteration'>): CallTag | null {
	if (call.kind !== 'model') return null;
	const iteration = call.iteration ?? 0;
	if (call.purpose === 'step' && iteration > 0) return { kind: 'step', n: iteration };
	// A repair's iteration is its attempt, and the first attempt was the
	// answer, so attempt 2 is the first repair.
	if (call.purpose === 'repair' && iteration > 1) return { kind: 'repair', n: iteration - 1 };
	if (call.purpose === 'summary') return { kind: 'summary', n: iteration };
	return null;
}

/** Token counts as text: "312 tokens", or nothing when the provider sent none. */
export function totalTokens(call: Pick<AICall, 'usage'>): number | null {
	const usage = call.usage;
	if (!usage) return null;
	const total = usage.totalTokens || (usage.promptTokens ?? 0) + (usage.completionTokens ?? 0);
	return total > 0 ? total : null;
}

/** A tool call's input or a model's tool request, as text a person can read. */
export function payloadText(value: unknown): string {
	if (value === undefined || value === null) return '';
	if (typeof value === 'string') return value;
	return JSON.stringify(value, null, 2);
}
