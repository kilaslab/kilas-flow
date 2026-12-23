/**
 * The live "Result" under an expression field.
 *
 * The editor does not evaluate expressions itself: the server owns the
 * grammar, the budget and the `$env` allowlist, and answers what a template
 * gives for one item of a node's last run (`POST /executions/{id}/eval`).
 * This module holds the pieces around that call that need no DOM: which
 * items a run offers, which `$json` fields to complete, how a value reads,
 * and the debounce that keeps one request in flight per pause in typing.
 */

import { evalExpression } from '#lib/api/generated/executions/executions.js';
import { message } from '#lib/api/http.js';

import { fieldPathsFromValue } from './expression-assist.js';
import { runBranches } from './run-data.js';

/** What one evaluation came back with. */
export type PreviewAnswer = { state: 'value'; text: string } | { state: 'error'; text: string };

/** Evaluates a template for one item of the node's last run. */
export type PreviewEvaluator = (template: string, item: number, signal?: AbortSignal) => Promise<PreviewAnswer>;

/**
 * What an expression field can preview against.
 *
 * `not-run` is a node the last run never reached (or no run yet): the field
 * says so rather than showing nothing, because "nothing" reads as broken.
 */
export type ExpressionPreviewSource = { items: number; evaluate: PreviewEvaluator } | 'not-run';

/**
 * How many items a run received on its main input, the ones `item` can pick.
 *
 * A node with several inputs (Merge) is previewed against its first: the
 * server's `item` counts the run's input in the same order.
 */
export function previewItemCount(input: unknown): number {
	const branches = runBranches(input, 'in');
	if (!branches || branches.length === 0) return 0;
	const main = branches.find((branch) => branch.port === 'main') ?? branches[0];
	return main.items.length;
}

/**
 * `$json` field paths to complete, from the first items a node received, or,
 * for a node the run did not reach, from what its direct parents put out.
 * Merged across a few items so a field missing from the first still shows.
 */
export function previewFieldPaths(input: unknown, parentOutputs: readonly unknown[] = []): string[] {
	const paths = new Set<string>();
	const take = (items: { json: unknown }[]) => {
		for (const item of items.slice(0, 5)) for (const path of fieldPathsFromValue(item.json)) paths.add(path);
	};
	for (const branch of runBranches(input, 'in') ?? []) take(branch.items);
	if (paths.size === 0) {
		for (const output of parentOutputs) {
			const branches = runBranches(output, 'out') ?? [];
			// Only the first stream: for an IF that is "true", the usual way on.
			if (branches[0]) take(branches[0].items);
		}
	}
	return [...paths].slice(0, 40);
}

/**
 * A value as the Result line shows it. A string is shown as is, the way it
 * will land in the field; anything else as compact JSON.
 */
export function previewText(value: unknown): string {
	if (typeof value === 'string') return value;
	if (value === undefined) return '';
	try {
		return JSON.stringify(value) ?? String(value);
	} catch {
		return String(value);
	}
}

/**
 * Whether a template needs the server at all. Text with no `{{` is a literal
 * in a document, so it previews as itself; the server would read it as an
 * expression body and answer something else.
 */
export function needsEvaluation(template: string): boolean {
	return template.includes('{{');
}

/**
 * Debounces evaluations and drops answers that a later keystroke made stale,
 * so the line never flickers back to an older template's result.
 */
export function previewScheduler(evaluate: PreviewEvaluator, onAnswer: (answer: PreviewAnswer) => void, delay = 250) {
	let timer: ReturnType<typeof setTimeout> | undefined;
	let inFlight: AbortController | undefined;
	let latest = 0;
	// A request a later keystroke made stale is aborted, not just ignored:
	// each one makes the server load the execution and compile the template.
	const stop = () => {
		clearTimeout(timer);
		inFlight?.abort();
		inFlight = undefined;
		latest++;
	};
	return {
		request(template: string, item: number) {
			stop();
			const ticket = latest;
			timer = setTimeout(() => {
				const controller = new AbortController();
				inFlight = controller;
				evaluate(template, item, controller.signal)
					.catch((error: unknown): PreviewAnswer => ({ state: 'error', text: error instanceof Error ? error.message : String(error) }))
					.then((answer) => {
						if (ticket === latest && !controller.signal.aborted) onAnswer(answer);
					});
			}, delay);
		},
		cancel: stop
	};
}

/**
 * Which run of a node the server's `run` counts, for one row of the node's
 * trace. The server numbers runs as `pickRun` does: a runner-pruned `skipped`
 * row is not a run, and a later attempt replaces the run it retried. So a
 * row's own `runIndex` can point past the server's count in a loop with a
 * pruned iteration. An earlier attempt reads as the run its retry decided;
 * a skipped row has no run, and gives undefined. `group` is the node's rows
 * in trace order, as `nodeRunsByNode` returns them.
 */
export function evaluationRunNumber(
	group: readonly { status: string; attempt?: number }[],
	row: { status: string; attempt?: number }
): number | undefined {
	const attempt = (entry: { attempt?: number }) => (entry.attempt && entry.attempt > 1 ? entry.attempt : 1);
	const runs: number[] = [];
	const runOf: (number | undefined)[] = [];
	group.forEach((entry, position) => {
		const previous = position - 1;
		if (previous >= 0 && runs.length > 0 && runs[runs.length - 1] === previous && attempt(entry) > attempt(group[previous])) runs.pop();
		if (entry.status !== 'skipped') runs.push(position);
		runOf.push(entry.status !== 'skipped' ? runs.length - 1 : undefined);
	});
	const position = group.indexOf(row);
	return position < 0 ? undefined : runOf[position];
}

/**
 * The evaluator for one node run of a stored execution. A refusal (an unknown
 * node, a syntax error, a field the budget stopped) comes back as the
 * server's own reason, which is what the Result line shows.
 */
export function runEvaluator(executionId: string, nodeId: string, run: number): PreviewEvaluator {
	return async (template, item, signal) => {
		try {
			const answer = await evalExpression(executionId, { expression: template, nodeId, run, item }, { signal });
			if (answer.status !== 200) return { state: 'error', text: answer.data.detail || answer.data.title || '' };
			return { state: 'value', text: previewText(answer.data.value) };
		} catch (error) {
			return { state: 'error', text: message(error) };
		}
	};
}

/**
 * The fields a step will put out before it ever ran, for the steps that say so
 * in their settings: a form's answers arrive under its labels.
 */
export function declaredFieldPaths(node: { type: string; parameters?: unknown } | undefined): string[] {
	if (node?.type !== 'kilasflow.formTrigger' && node?.type !== 'kilasflow.form') return [];
	const fields = (node.parameters as { formFields?: { values?: unknown } } | undefined)?.formFields?.values;
	if (!Array.isArray(fields)) return [];
	return fields.flatMap((field: unknown) => {
		const { fieldLabel, fieldType } = (field ?? {}) as { fieldLabel?: unknown; fieldType?: unknown };
		return typeof fieldLabel === 'string' && fieldLabel.trim() !== '' && fieldType !== 'html' ? [fieldLabel.trim()] : [];
	});
}
