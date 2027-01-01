import type { ExecutionNodeRunResource, ExecutionResource } from '#lib/api/generated/models/index.js';

import { hasStatus } from './save-feedback';

/** The editor-only chat start. Execute must never fire this node with `{}`. */
export const CHAT_TRIGGER_TYPE = 'kilasflow.chatTrigger';

export type ChatSendPayload = {
	action: 'sendMessage';
	sessionId: string;
	chatInput: string;
};

export function newChatSessionId(): string {
	return crypto.randomUUID();
}

export function chatTriggerIn<T extends { type: string }>(nodes: T[] | undefined | null): T | undefined {
	return (nodes ?? []).find((node) => node.type === CHAT_TRIGGER_TYPE);
}

export type ChatReply =
	| { kind: 'reply'; text: string }
	| { kind: 'error'; text: string; node?: string; detail?: string }
	| { kind: 'missing'; nodeId: string }
	/** A chat answered by Respond to Chat nodes whose run sent no message. */
	| { kind: 'silent' };

type NamedNode = { id?: string | null; name?: string | null };
type ChatNode = NamedNode & { type?: string; parameters?: unknown };

function asRecord(value: unknown): Record<string, unknown> | null {
	if (value === null || typeof value !== 'object' || Array.isArray(value)) return null;
	return value as Record<string, unknown>;
}

function fieldText(value: unknown): string | null {
	if (typeof value === 'string') return value === '' ? null : value;
	if (typeof value === 'number' || typeof value === 'boolean') return String(value);
	if (value !== null && typeof value === 'object') {
		try {
			return JSON.stringify(value);
		} catch {
			return null;
		}
	}
	return null;
}

function itemReply(json: Record<string, unknown> | null): string | null {
	if (!json) return null;
	const output = fieldText(json.output);
	if (output !== null) return output;
	return fieldText(json.text);
}

function firstItemJson(output: unknown): Record<string, unknown> | null {
	if (!Array.isArray(output)) return asRecord(output);
	for (const stream of output) {
		if (!Array.isArray(stream)) {
			const record = asRecord(stream);
			if (record) return asRecord(record.json) ?? record;
			continue;
		}
		for (const item of stream) {
			const record = asRecord(item);
			if (!record) continue;
			return asRecord(record.json) ?? record;
		}
	}
	return null;
}

function errorMessage(error: unknown): string | null {
	if (typeof error === 'string' && error.trim()) return error;
	const record = asRecord(error);
	if (record && typeof record.message === 'string' && record.message.trim()) return record.message;
	return null;
}

/**
 * A failed run, worded for the person chatting.
 *
 * The engine's message is built for logs: `execute node "AI Agent": model
 * turn 1: … 404: {"error":{"message":"model 'x' not found"}}`.
 * The panel names the node once, puts the provider's own sentence first, and
 * keeps the step that failed as a quieter detail line.
 */
function chatFailure(execution: ExecutionResource, nodes: NamedNode[]): ChatReply {
	const failedRun = [...(execution.nodeRuns ?? [])]
		.sort((a, b) => (b.sequence ?? 0) - (a.sequence ?? 0))
		.find((run) => run.status === 'failed');
	const raw = errorMessage(execution.error) ?? errorMessage(failedRun?.error) ?? `The run ${execution.status}.`;

	// The run's error opens with `execute node "<name>": `, and an executor's
	// own error usually opens with `node "<name>": ` after it; the inner one
	// wins when both are there.
	let message = raw;
	let node: string | undefined;
	const executed = /^execute node "([^"]*)":\s*/.exec(message);
	if (executed) {
		node = executed[1] || undefined;
		message = message.slice(executed[0].length);
	}
	const named = /^node "([^"]+)":\s*/.exec(message);
	if (named) {
		node = named[1];
		message = message.slice(named[0].length);
	}
	if (!node && failedRun) {
		node = nodes.find((candidate) => candidate.id === failedRun.nodeId)?.name ?? undefined;
	}

	const reply: ChatReply = { kind: 'error', text: message };
	const embedded = /^(.*?):\s*(\{[\s\S]*\})\s*$/.exec(message);
	if (embedded) {
		const provider = providerMessage(embedded[2]);
		if (provider) {
			reply.text = provider;
			reply.detail = embedded[1];
		}
	}
	if (node) reply.node = node;
	return reply;
}

/** The human sentence inside a provider's JSON error body, if there is one. */
function providerMessage(body: string): string | null {
	try {
		const parsed = JSON.parse(body) as unknown;
		const record = asRecord(parsed);
		const nested = asRecord(record?.error);
		return errorMessage(nested) ?? errorMessage(record) ?? (typeof record?.error === 'string' ? record.error : null);
	} catch {
		return null;
	}
}

/**
 * The memory sub-nodes an agent can keep a conversation in: Simple Memory,
 * kept by this server, and the Postgres and Redis chat memories, kept in the
 * customer's own database or Redis.
 */
export const CHAT_MEMORY_TYPES: ReadonlySet<string> = new Set([
	'kilasflow.memoryBuffer',
	'kilasflow.memoryPostgresChat',
	'kilasflow.memoryRedisChat'
]);

/**
 * Whether the conversation is remembered at all: a memory sub-node wired into
 * the graph. Without one every message starts fresh, and saying otherwise
 * misleads.
 */
export function chatHasMemory(
	nodes: { id?: string | null; type: string }[] | null | undefined,
	connections: { kind: string; source: { nodeId: string } }[] | null | undefined
): boolean {
	const memoryIDs = new Set((nodes ?? []).filter((node) => CHAT_MEMORY_TYPES.has(node.type) && node.id).map((node) => node.id));
	return (connections ?? []).some((connection) => connection.kind === 'ai_memory' && memoryIDs.has(connection.source.nodeId));
}

/** How long Simple Memory keeps a message when its node sets no age (DefaultRetention in internal/ai). */
const MEMORY_MINUTES_DEFAULT = 1440;

/**
 * How many minutes the connected memory keeps a message, the longest where
 * several are connected. Null when that is not known here: no memory, an age
 * set by an expression, or a memory in the customer's own Postgres or Redis.
 */
export function chatMemoryMinutes(
	nodes: { id?: string | null; type: string; parameters?: Record<string, unknown> | null }[] | null | undefined,
	connections: { kind: string; source: { nodeId: string } }[] | null | undefined
): number | null {
	const connected = new Set((connections ?? []).filter((connection) => connection.kind === 'ai_memory').map((connection) => connection.source.nodeId));
	const ages = (nodes ?? [])
		.filter((node) => node.id && connected.has(node.id))
		.map((node) => {
			if (node.type !== 'kilasflow.memoryBuffer') return null;
			const age = node.parameters?.maxAgeMinutes ?? 0;
			// The server drops a fraction of a minute, and reads 0 as not set.
			return typeof age === 'number' && age >= 0 ? Math.trunc(age) || MEMORY_MINUTES_DEFAULT : null;
		});
	return ages.length === 0 || ages.includes(null) ? null : Math.max(...(ages as number[]));
}

/**
 * The chat widget's reply: walk back succeeded node runs, skip the trigger and
 * skipped nodes, then read `output` and `text` from the item JSON. n8n's own
 * last-node rule fails when the chain ends on Set/HTTP/datastore; walking
 * back is what still finds the Agent or Chain that actually answered.
 */
export function chatReplyFromExecution(
	execution: ExecutionResource,
	chatTriggerNodeId: string,
	nodes: NamedNode[] = []
): ChatReply {
	if (execution.status === 'failed' || execution.status === 'cancelled') {
		return chatFailure(execution, nodes);
	}

	const runs = [...(execution.nodeRuns ?? [])].sort((a, b) => (b.sequence ?? 0) - (a.sequence ?? 0));
	let lastSucceeded: ExecutionNodeRunResource | undefined;
	for (const run of runs) {
		if (run.nodeId === chatTriggerNodeId) continue;
		if (run.status === 'skipped') continue;
		if (run.status !== 'succeeded') continue;
		lastSucceeded ??= run;
		const text = itemReply(firstItemJson(run.output));
		if (text !== null) return { kind: 'reply', text };
	}

	return { kind: 'missing', nodeId: lastSucceeded?.nodeId ?? '' };
}

/** The Chat Trigger's response mode that answers through Respond to Chat nodes. */
export const CHAT_RESPONSE_NODES = 'responseNodes';

/** The live event a Respond to Chat node sends its message under. */
export const CHAT_MESSAGE_EVENT = 'chat.message';

/** Whether a Chat Trigger answers through Respond to Chat nodes rather than with the run's last node. */
export function chatRespondsWithNodes(trigger: { parameters?: Record<string, unknown> | null } | null | undefined): boolean {
	const options = asRecord(trigger?.parameters?.options);
	return options?.responseMode === CHAT_RESPONSE_NODES;
}

/**
 * The message a node run sent, if it is a Respond to Chat node's: the server
 * keeps it as the run's response, `{chatMessage: "…"}`, the same field the
 * public chat streams (chatMessageOf in internal/webhook).
 */
export function chatMessageOfRun(run: Pick<ExecutionNodeRunResource, 'response'>): string | null {
	const response = asRecord(run.response);
	if (!response || !('chatMessage' in response)) return null;
	return typeof response.chatMessage === 'string' ? response.chatMessage : null;
}

/** One message a run's Respond to Chat nodes sent; `key` is its node and run, so a node in a loop sends several. */
export type SentChatMessage = { key: string; nodeId: string; text: string };

/**
 * Every message the run's Respond to Chat nodes sent, in the order they ran:
 * the succeeded node runs that carry one, by sequence. The public chat reads
 * the run the same way (sentChatMessages in internal/webhook), so the dock and
 * the widget show the same conversation.
 */
export function sentChatMessages(execution: Pick<ExecutionResource, 'nodeRuns'>): SentChatMessage[] {
	return [...(execution.nodeRuns ?? [])]
		.filter((run) => run.status === 'succeeded')
		.sort((a, b) => (a.sequence ?? 0) - (b.sequence ?? 0))
		.flatMap((run) => {
			const text = chatMessageOfRun(run);
			return text === null ? [] : [{ key: `${run.nodeId}#${run.sequence}`, nodeId: run.nodeId, text }];
		});
}

const RESPOND_TO_CHAT_TYPE = 'kilasflow.respondToChat';

/** What the person wrote to start a chat's run; null for a run that is no chat's. */
export function chatInputOfRun(execution: Pick<ExecutionResource, 'input'>): string | null {
	const input = asRecord(execution.input);
	return typeof input?.chatInput === 'string' ? input.chatInput : null;
}

/** One part of a run as its record tells the conversation: what the run said, and what was written to it. */
export type ChatTurn =
	| ChatReply
	/** The person's answer to a question the run waited on. */
	| { kind: 'answer'; text: string }
	/** A question that is over. The record keeps the answer, not the question. */
	| { kind: 'asked' }
	/** A question nobody answered before its run was cancelled. */
	| { kind: 'unanswered' };

/**
 * The conversation a run's record holds after the message that started it,
 * for a chat read back after a reload. A run without Respond to Chat nodes
 * gives the one reply the live chat shows (chatReplyFromExecution).
 */
export function chatTurnsOfRun(execution: ExecutionResource, chatTriggerNodeId: string, nodes: ChatNode[] = [], respondsWithNodes = false): ChatTurn[] {
	const turns: ChatTurn[] = [];
	for (const run of [...(execution.nodeRuns ?? [])].sort((a, b) => (a.sequence ?? 0) - (b.sequence ?? 0))) {
		const sent = run.status === 'succeeded' ? chatMessageOfRun(run) : null;
		if (sent !== null) {
			turns.push({ kind: 'reply', text: sent });
			continue;
		}
		const node = nodes.find((candidate) => candidate.id === run.nodeId);
		if (node?.type !== RESPOND_TO_CHAT_TYPE) continue;
		if (run.status === 'cancelled') turns.push({ kind: 'unanswered' });
		if (run.status !== 'succeeded') continue;
		turns.push({ kind: 'asked' });
		const text = firstItemJson(run.output)?.chatInput;
		// Past its limit a question passes on the items it got, so the same
		// text coming out is no answer.
		const limited = asRecord(asRecord(node.parameters)?.options)?.limitWaitTime !== undefined;
		const lapsed = limited && text === firstItemJson(asRecord(run.input)?.main)?.chatInput;
		if (typeof text === 'string' && !lapsed) turns.push({ kind: 'answer', text });
	}
	const question = waitingChatQuestion(execution);
	if (question !== null) return [...turns, { kind: 'reply', text: question }];
	if (turns.length === 0 && !respondsWithNodes) return [chatReplyFromExecution(execution, chatTriggerNodeId, nodes)];
	if (turns.at(-1)?.kind === 'unanswered') return turns;
	if (execution.status === 'failed' || execution.status === 'cancelled') return [...turns, chatFailure(execution, nodes)];
	return turns.length > 0 ? turns : [{ kind: 'silent' }];
}

/** The message a live `chat.message` event carries, while the run that sent it is still going. */
export function liveChatMessage(event: { type: string; data?: unknown }): string | null {
	if (event.type !== CHAT_MESSAGE_EVENT) return null;
	const data = asRecord(event.data);
	return data && typeof data.chatMessage === 'string' ? data.chatMessage : null;
}

/**
 * The replies of a chat answered by Respond to Chat nodes: each message the
 * run sent (less those already `shown`, for a run the chat resumed), then the
 * question it waits on, or the failure when it failed. A run that finished without
 * sending anything answers nothing, which the dock says rather than falling
 * back to the last node's output, which the public chat would never show.
 */
export function chatResponderReplies(execution: ExecutionResource, nodes: NamedNode[] = [], shown: ReadonlySet<string> = new Set()): ChatReply[] {
	const replies: ChatReply[] = sentChatMessages(execution)
		.filter((message) => !shown.has(message.key))
		.map((message) => ({ kind: 'reply', text: message.text }));
	const question = waitingChatQuestion(execution);
	if (question !== null) {
		replies.push({ kind: 'reply', text: question });
	} else if (execution.status === 'failed' || execution.status === 'cancelled') {
		replies.push(chatFailure(execution, nodes));
	} else if (replies.length === 0) {
		replies.push({ kind: 'silent' });
	}
	return replies;
}

/**
 * Whether an answer was refused because it came after the question's own
 * limit (`until`): the run went on without it, so the same message starts a
 * new run, as the public chat's does. A run its workflow does not keep is gone
 * (404) once it has finished. The same refusal of a question with no limit is
 * a failure like any other.
 */
export function chatReplyTooLate(error: unknown, until: string | undefined): boolean {
	return until !== undefined && (hasStatus(error, 409) || hasStatus(error, 404));
}

/**
 * The question a run waiting on a Respond to Chat node asked, which the
 * chat's next message answers; null when the run is not waiting on the chat.
 */
export function waitingChatQuestion(execution: Pick<ExecutionResource, 'status' | 'waitingChatMessage'>): string | null {
	return execution.status === 'waiting' && typeof execution.waitingChatMessage === 'string' ? execution.waitingChatMessage : null;
}
