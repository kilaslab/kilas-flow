import type { AICall, ExecutionNodeRunResource, ExecutionResource } from '#lib/api/generated/models/index.js';

import type { ExecutionEvent } from './event-stream.svelte';

/**
 * What the chat panel shows while an agent or chain is still working.
 *
 * The run's final answer comes from the finished execution; this is only the
 * live picture in between — the text the model is streaming, and which tools
 * it has called — folded out of the execution's `ai.*` events so the panel can
 * show progress instead of a static "Running…".
 */
export type ChatToolStep = {
	/** Stable per call: the same tool may be called more than once. */
	key: string;
	/** The call's entry in the node run's log, where the finished run has its outcome. */
	call?: string;
	name: string;
	status: 'running' | 'done' | 'failed';
	input?: unknown;
	output?: unknown;
	error?: string;
};

export type ChatStreamState = {
	phase: 'idle' | 'thinking' | 'tool' | 'writing';
	/** Streamed text of the model turn in progress. */
	text: string;
	tools: ChatToolStep[];
};

type AIEventData = {
	kind?: string;
	iteration?: number;
	tool?: string;
	delta?: string;
	detail?: unknown;
	error?: string;
	/** The call-log entry the event stands for; both halves of a call carry its id. */
	call?: { id?: string } | null;
};

function aiData(event: ExecutionEvent): AIEventData | null {
	if (!event.type.startsWith('ai.')) return null;
	const data = event.data;
	if (data === null || typeof data !== 'object' || Array.isArray(data)) return {};
	return data as AIEventData;
}

export function reduceChatStream(events: ExecutionEvent[]): ChatStreamState {
	const state: ChatStreamState = { phase: 'idle', text: '', tools: [] };
	let iteration = -1;
	const calls = new Map<string, number>();
	// Which step a logged call is, so two calls to one tool that run at the
	// same time each get their own result, whichever comes back first.
	const stepOf = new Map<string, string>();

	for (const event of events) {
		const data = aiData(event);
		if (!data) continue;
		switch (event.type) {
			case 'ai.model.started': {
				// A new turn of the tool loop replaces whatever the previous turn
				// streamed: that text was the model thinking aloud before a tool
				// call, not the answer.
				const turn = data.iteration ?? iteration + 1;
				if (turn !== iteration) state.text = '';
				iteration = turn;
				state.phase = 'thinking';
				break;
			}
			case 'ai.model.delta': {
				const turn = data.iteration ?? iteration;
				if (turn !== iteration) {
					state.text = '';
					iteration = turn;
				}
				state.text += data.delta ?? '';
				if (state.text !== '') state.phase = 'writing';
				break;
			}
			case 'ai.model.failed':
				// Another model answers this turn from the start, so what the
				// failed one had written is not part of the answer.
				state.text = '';
				state.phase = 'thinking';
				break;
			case 'ai.tool.started': {
				const name = data.tool ?? 'tool';
				const count = (calls.get(name) ?? 0) + 1;
				calls.set(name, count);
				const step: ChatToolStep = { key: `${name}#${count}`, name, status: 'running' };
				if (data.detail !== undefined) step.input = data.detail;
				if (data.call?.id) {
					step.call = data.call.id;
					stepOf.set(data.call.id, step.key);
				}
				state.tools = [...state.tools, step];
				state.phase = 'tool';
				break;
			}
			case 'ai.tool.completed':
			case 'ai.tool.failed': {
				const name = data.tool ?? 'tool';
				const key = data.call?.id ? stepOf.get(data.call.id) : undefined;
				const index = key ? state.tools.findIndex((tool) => tool.key === key) : findLastRunning(state.tools, name);
				if (index < 0) break;
				const step = { ...state.tools[index] };
				if (event.type === 'ai.tool.completed') {
					step.status = 'done';
					if (data.detail !== undefined) step.output = data.detail;
				} else {
					step.status = 'failed';
					step.error = data.error ?? '';
				}
				state.tools = state.tools.map((existing, position) => (position === index ? step : existing));
				state.phase = state.tools.some((tool) => tool.status === 'running') ? 'tool' : 'thinking';
				break;
			}
			default:
				break;
		}
	}
	return state;
}

/**
 * The tools as a run left them. The stream can lose an event when the connection
 * drops, and a tool whose end it lost went on spinning in the finished message. The
 * run's own record has the outcome of each call, and no tool outlives its run.
 */
export function settledTools(tools: ChatToolStep[], execution: Pick<ExecutionResource, 'status' | 'nodeRuns'>): ChatToolStep[] {
	if (!tools.some((tool) => tool.status === 'running')) return tools;
	const calls = new Map((execution.nodeRuns ?? []).flatMap((run) => run.aiLog?.entries ?? []).map((call) => [call.id, call]));
	return tools.map((tool) => {
		const call = tool.call === undefined ? undefined : calls.get(tool.call);
		if (tool.status !== 'running') return tool;
		if (call?.status === 'failed') return { ...tool, status: 'failed', error: call.error ?? '' };
		if (call?.status === 'completed') return { ...tool, status: 'done', ...(call.output === undefined ? {} : { output: call.output }) };
		if (execution.status === 'succeeded') return { ...tool, status: 'done' };
		return execution.status === 'waiting' ? tool : { ...tool, status: 'failed', error: '' };
	});
}

/**
 * The same steps read back from a finished run's stored call logs, for a chat
 * restored after a reload. What a tool did inside itself is left out, as it
 * is live.
 */
export function toolStepsOfRun(nodeRuns: ExecutionNodeRunResource[] | null | undefined): ChatToolStep[] {
	const counts = new Map<string, number>();
	return [...(nodeRuns ?? [])]
		.sort((a, b) => (a.sequence ?? 0) - (b.sequence ?? 0))
		.flatMap((run) => {
			const calls = run.aiLog?.entries ?? [];
			const byId = new Map(calls.map((call) => [call.id, call]));
			const insideTool = (call: AICall): boolean => {
				const parent = call.parentId ? byId.get(call.parentId) : undefined;
				return parent !== undefined && (parent.kind === 'tool' || insideTool(parent));
			};
			return calls.filter((call) => call.kind === 'tool' && !insideTool(call));
		})
		.map((call) => {
			const count = (counts.get(call.name) ?? 0) + 1;
			counts.set(call.name, count);
			const step: ChatToolStep = { key: `${call.name}#${count}`, name: call.name, status: call.status === 'completed' ? 'done' : 'failed' };
			if (call.input !== undefined) step.input = call.input;
			if (call.output !== undefined) step.output = call.output;
			if (step.status === 'failed') step.error = call.error ?? '';
			return step;
		});
}

function findLastRunning(tools: ChatToolStep[], name: string): number {
	for (let index = tools.length - 1; index >= 0; index -= 1) {
		if (tools[index].name === name && tools[index].status === 'running') return index;
	}
	return -1;
}
