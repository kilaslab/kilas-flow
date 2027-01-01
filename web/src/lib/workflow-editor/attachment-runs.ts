import type { Connection, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';

import { callsOfEvent, mergeCall, type AiCall } from './ai-log.svelte';
import type { ExecutionEvent } from './event-stream.svelte';

/**
 * What a run did with the sub-nodes of its AI nodes (BUG-q3jhz8).
 *
 * The engine runs every chat model, memory and tool attached to an agent
 * before the agent, only to hand over its configuration (runner.go
 * configReady), and each handoff is a node run of its own. Read as a run, it
 * lit up every tool with "1 item" whether the model called it or not, and
 * listed the agent after all of them. What a sub-node did is the agent's
 * calls through it: the canvas and the Logs column read those instead.
 */

/** A node wired only into other nodes' attachment ports, and the nodes it configures. */
export type Attachment = { kind: string; parents: string[] };

/**
 * The sub-nodes of a graph: every node whose connections out are all
 * attachments. A node that also sends items on the item channel (Embeddings
 * used as a step) is a step, and its runs are its own.
 */
export function attachmentsOf(connections: Connection[] | null | undefined): Map<string, Attachment> {
	const attachments = new Map<string, Attachment>();
	const stepsToo = new Set<string>();
	for (const connection of connections ?? []) {
		const source = connection.source.nodeId;
		if (connection.kind === 'main') {
			stepsToo.add(source);
			continue;
		}
		let attachment = attachments.get(source);
		if (!attachment) attachments.set(source, (attachment = { kind: connection.kind, parents: [] }));
		if (!attachment.parents.includes(connection.target.nodeId)) attachment.parents.push(connection.target.nodeId);
	}
	for (const id of stepsToo) attachments.delete(id);
	return attachments;
}

/**
 * The model and tool calls of a run, from its record and its live feed. A
 * stored call wins over what the feed said about it, as in AiLog.seed.
 */
export function runCalls(nodeRuns: ExecutionNodeRunResource[] | null | undefined, events: ExecutionEvent[] = []): AiCall[] {
	const calls = new Map<string, AiCall>();
	for (const event of events) {
		if (!event.nodeId) continue;
		for (const call of callsOfEvent(event)) calls.set(call.id, mergeCall(calls.get(call.id), call, event.nodeId));
	}
	for (const run of nodeRuns ?? []) {
		for (const call of run.aiLog?.entries ?? []) calls.set(call.id, { ...call, nodeId: run.nodeId });
	}
	return [...calls.values()];
}

/**
 * The calls a sub-node took part in, or null when its parents keep no call
 * log to tell (only the agent loop logs calls; a chain or a classifier does
 * not) or it is not the kind a call names (a memory, a parser, a retriever).
 * Then it did whatever its parent did.
 */
export function callsThrough(attachment: Attachment, name: string, calls: AiCall[]): AiCall[] | null {
	if (attachment.kind !== 'ai_languageModel' && attachment.kind !== 'ai_tool') return null;
	if (!calls.some((call) => attachment.parents.includes(call.nodeId))) return null;
	return calls.filter((call) =>
		attachment.parents.includes(call.nodeId) && (attachment.kind === 'ai_languageModel' ? call.kind === 'model' && !call.parentId : call.kind === 'tool' && call.source === name)
	);
}

/** A call's status in the words a node run uses. */
export function callRunStatus(status: string): string {
	return status === 'completed' ? 'succeeded' : status;
}

/** What several calls add up to: the one in flight, else a failure, else success. */
export function callsRunStatus(calls: AiCall[]): string {
	for (const status of ['running', 'waiting', 'failed'] as const) if (calls.some((call) => call.status === status)) return status;
	return 'succeeded';
}

/** Whether a node's status says it is running or ran to the end. */
export function parentRan(status: string | undefined): boolean {
	return status === 'succeeded' || status === 'running' || status === 'reused';
}

/**
 * Whether a sub-node's own row is its handoff and nothing more. A handoff
 * that failed, or that a pruned branch skipped, is kept: that is the node's
 * own outcome, and the failure must stay where the author looks for it.
 */
export function isHandoff(status: string | undefined): boolean {
	return status === undefined || status === 'succeeded' || status === 'running';
}
