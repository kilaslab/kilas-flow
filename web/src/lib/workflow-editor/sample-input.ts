import type { Definition, Node as WorkflowNode } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { resolveDefinition } from './document';
import { executableTriggerNodes } from './run-trigger';

/**
 * Sample input for a manual run of a webhook-triggered workflow (FEAT-bfrkyk).
 *
 * Execute on a workflow that starts at a webhook used to run at once with an
 * empty item and report success: a green run built on no data, which is the
 * opposite of what a person debugging the flow needs. Now Execute asks for the
 * request first, as JSON, and the run starts from it. The text is kept per
 * workflow and trigger in this browser, so the second run starts from the
 * first one's payload. A trigger with pinned data needs no prompt: the pin
 * already is its output.
 */

/** The largest sample the editor keeps in local storage. */
export const SAMPLE_INPUT_STORAGE_LIMIT = 64 * 1024;

/**
 * The trigger whose run needs a sample request, when there is one: the
 * trigger Execute will start from, if it is a webhook trigger (its definition
 * declares a webhook; chat never runs from Execute) and has no pinned data.
 *
 * Execute starts from one trigger when it names one, or when the workflow has
 * exactly one; with several and none chosen every trigger runs, and that run
 * is not prompted for, as no single request would describe it.
 */
export function sampleInputTrigger(
	nodes: WorkflowNode[],
	definitions: Definition[],
	triggerNodeId: string | undefined,
	pinData: Record<string, unknown> | undefined
): WorkflowNode | undefined {
	const executable = executableTriggerNodes(nodes, definitions);
	const trigger = triggerNodeId ? executable.find((node) => node.id === triggerNodeId) : executable.length === 1 ? executable[0] : undefined;
	if (!trigger) return undefined;
	if (!resolveDefinition(trigger.type, trigger.typeVersion, definitions)?.webhook) return undefined;
	if (pinData && Object.hasOwn(pinData, trigger.name)) return undefined;
	return trigger;
}

/** The text a first sample starts from: the parts of a request a flow reads. */
export function defaultSampleInput(): string {
	return JSON.stringify({ headers: {}, query: {}, body: {} }, null, 2);
}

export type SampleInputResult = { value: Record<string, unknown>; error?: undefined } | { error: string; value?: undefined };

/** Reads the sample: one JSON object, which becomes the trigger's item. */
export function parseSampleInput(text: string): SampleInputResult {
	if (text.trim() === '') return { error: m.editor_sample_input_error_empty() };
	let parsed: unknown;
	try {
		parsed = JSON.parse(text);
	} catch (error) {
		return { error: m.editor_sample_input_error_syntax({ detail: error instanceof Error ? error.message : String(error) }) };
	}
	if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return { error: m.editor_sample_input_error_shape() };
	return { value: parsed as Record<string, unknown> };
}

function storageKey(workflowId: string, triggerName: string): string {
	return `kilasflow.sample-input.${workflowId}.${triggerName}`;
}

/** The sample last run for this trigger in this browser, if any. */
export function storedSampleInput(workflowId: string, triggerName: string): string | undefined {
	if (!workflowId || typeof localStorage === 'undefined') return undefined;
	try {
		return localStorage.getItem(storageKey(workflowId, triggerName)) ?? undefined;
	} catch {
		return undefined;
	}
}

/**
 * Keeps the sample for the next run. A sample larger than the limit is not
 * kept, and a storage that refuses (private mode, full) is not an error: the
 * run has already been asked for, and losing the convenience is all it costs.
 */
export function storeSampleInput(workflowId: string, triggerName: string, text: string): void {
	if (!workflowId || typeof localStorage === 'undefined') return;
	if (text.length > SAMPLE_INPUT_STORAGE_LIMIT) return;
	try {
		localStorage.setItem(storageKey(workflowId, triggerName), text);
	} catch {
		// See above: storage is a convenience here.
	}
}
