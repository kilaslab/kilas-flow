import type {
	ConvertFragmentInputBody,
	ImportIssue,
	ImportWorkflowInputBody,
	WorkflowReference
} from '#lib/api/generated/models/index.js';
import { RequestGuard } from '#lib/dashboard/request-guard.js';

/**
 * The n8n import dialog's "Called workflows" map: which KilasFlow workflow
 * stands in for each n8n workflow ID that an Execute Workflow node or a
 * workflow tool calls.
 *
 * The IDs come from the convert endpoint's `workflowReferences`, read by the
 * importer with the rule it maps them by, so the dialog never offers an ID
 * the map would not change. The browser only remembers what was picked for
 * each ID and builds the `workflowIds` the convert and import requests take.
 */

/** The most entries a `workflowIds` map may hold (the API's maxProperties). */
export const MAX_WORKFLOW_ID_MAPPINGS = 200;

/** What was picked per n8n workflow ID; an empty string is "not mapped". */
export type WorkflowIdChoices = Readonly<Record<string, string>>;

/**
 * The `workflowIds` map to send: only IDs the document calls, only those
 * mapped to a workflow, in the order the document calls them, and no more
 * than the API takes. Undefined when nothing is mapped, so the request
 * carries no empty map.
 */
export function chosenWorkflowIds(
	choices: WorkflowIdChoices,
	references: readonly Pick<WorkflowReference, 'n8nWorkflowId'>[]
): Record<string, string> | undefined {
	const chosen: Record<string, string> = {};
	let count = 0;
	for (const { n8nWorkflowId } of references) {
		if (count >= MAX_WORKFLOW_ID_MAPPINGS) break;
		const id = n8nWorkflowId.trim();
		const target = (choices[n8nWorkflowId] ?? '').trim();
		if (!id || !target || Object.hasOwn(chosen, id)) continue;
		chosen[id] = target;
		count++;
	}
	return count > 0 ? chosen : undefined;
}

/** Whether every mapping the API takes is used, so no further ID can be mapped. */
export function atMappingCap(
	choices: WorkflowIdChoices,
	references: readonly Pick<WorkflowReference, 'n8nWorkflowId'>[]
): boolean {
	return Object.keys(chosenWorkflowIds(choices, references) ?? {}).length >= MAX_WORKFLOW_ID_MAPPINGS;
}

/** The convert request that previews the document with the map applied. */
export function previewRequest(
	workflow: unknown,
	choices: WorkflowIdChoices,
	references: readonly Pick<WorkflowReference, 'n8nWorkflowId'>[]
): ConvertFragmentInputBody {
	const workflowIds = chosenWorkflowIds(choices, references);
	return { format: 'n8n', workflow, ...(workflowIds ? { workflowIds } : {}) };
}

/** The import request, carrying the map as the preview last showed it. */
export function importRequest(
	workflow: unknown,
	name: string | undefined,
	choices: WorkflowIdChoices,
	references: readonly Pick<WorkflowReference, 'n8nWorkflowId'>[]
): ImportWorkflowInputBody {
	const workflowIds = chosenWorkflowIds(choices, references);
	return { format: 'n8n', workflow, ...(name ? { name } : {}), ...(workflowIds ? { workflowIds } : {}) };
}

/**
 * The n8n IDs whose calls the preview still reports as blocking: unmapped,
 * or mapped while the node has another blocking problem with what it calls
 * (a sub-workflow read from a file or URL, say).
 */
export function blockedReferences(
	references: readonly WorkflowReference[],
	issues: readonly ImportIssue[]
): Set<string> {
	const blockedNodes = new Set(
		issues
			.filter((issue) => issue.severity === 'blocking' && (issue.field === 'workflowId' || issue.field === 'source'))
			.map((issue) => issue.nodeId ?? '')
	);
	return new Set(
		references
			.filter((reference) => (reference.nodes ?? []).some((node) => blockedNodes.has(node.id)))
			.map((reference) => reference.n8nWorkflowId)
	);
}

/**
 * Runs the dialog's preview after the input settles, and hands over only the
 * answer to the latest request: typing into the paste box or changing a
 * picker issues one convert call, not one per keystroke, and a slow earlier
 * answer never overwrites a later one.
 */
export class PreviewScheduler<T> {
	readonly #guard = new RequestGuard();
	readonly #delayMs: number;
	readonly #onSettled: (outcome: { value: T } | { error: unknown }) => void;
	#timer: ReturnType<typeof setTimeout> | null = null;

	constructor(delayMs: number, onSettled: (outcome: { value: T } | { error: unknown }) => void) {
		this.#delayMs = delayMs;
		this.#onSettled = onSettled;
	}

	/** Replaces whatever is waiting or in flight with this run. */
	request(run: () => Promise<T>): void {
		this.cancel();
		const token = this.#guard.start();
		this.#timer = setTimeout(() => {
			this.#timer = null;
			run().then(
				(value) => {
					if (this.#guard.holds(token)) this.#onSettled({ value });
				},
				(error: unknown) => {
					if (this.#guard.holds(token)) this.#onSettled({ error });
				}
			);
		}, this.#delayMs);
	}

	/** Drops the waiting run and any answer still in flight. */
	cancel(): void {
		if (this.#timer !== null) clearTimeout(this.#timer);
		this.#timer = null;
		this.#guard.start();
	}
}
