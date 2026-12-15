import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { pinnedNames, resolveDefinition } from './document';
import type { CanvasValidationIssue } from './validation';
import { propertyVisible, withDefaults } from './visibility';

/** The code a client-side required-parameter issue carries. */
export const REQUIRED_PARAMETER_CODE = 'required_parameter_empty';

/**
 * The required parameters a node shows and leaves empty, found while editing.
 *
 * The compiler refuses such a node only when the workflow runs or activates,
 * so until then a missing URL was invisible: the save went through and the
 * node looked fine. This reads the same `required` flag and the same
 * visibility rule the compiler uses (visibility.ts is a checked port of it),
 * so the canvas can mark the node and the inspector the field before anyone
 * presses Execute.
 *
 * It is deliberately narrower than the server, never wider: a value counts as
 * empty only when it is absent, null or a string of nothing but spaces. A
 * false alarm on a field the run would accept costs more trust than a missing
 * badge, so collections, lists, numbers and booleans are left to the server,
 * and so is everything a node's own validator checks beyond presence.
 */
export function missingRequiredParameters(node: WorkflowNode, definition: Definition | null | undefined): PropertyDefinition[] {
	// A disabled node never runs, and the compiler does not ask anything of it.
	if (!definition || node.disabled) return [];
	const properties = definition.parameters ?? [];
	const stored = node.parameters ?? {};
	const shown = withDefaults(properties, stored);
	const typeVersion = String(node.typeVersion ?? '');
	return properties.filter(
		(property) =>
			property.required &&
			property.kind !== 'notice' &&
			// The compiler asks only for a required field with no default of its
			// own (or one that holds a list); one with a default runs on that
			// default when nothing is stored, as an imported or API-made node does.
			(property.default == null || property.typeOptions?.multipleValues === true) &&
			propertyVisible(property, shown, typeVersion) &&
			isEmpty(stored[property.key])
	);
}

/** Whether a stored parameter value is empty for a required field. */
export function isEmpty(value: unknown): boolean {
	if (value === undefined || value === null) return true;
	return typeof value === 'string' && value.trim() === '';
}

/**
 * Every node of a document with a required field left empty, as canvas issues.
 *
 * A pinned node is skipped as the compiler skips it: its pinned items are its
 * output, so it never runs and never needs its parameters. The result is
 * cached per node object: the draft is immutable, so a keystroke replaces one
 * node and every other node's answer is reused.
 */
export function requiredParameterIssues(document: Document, definitions: Definition[]): CanvasValidationIssue[] {
	const pinned = pinnedNames(document);
	const issues: CanvasValidationIssue[] = [];
	for (const node of document.nodes ?? []) {
		if (pinned.has(node.name)) continue;
		const missing = cachedMissing(node, definitions);
		if (missing.length === 0) continue;
		issues.push({ code: REQUIRED_PARAMETER_CODE, nodeID: node.id, message: requiredMessage(missing) });
	}
	return issues;
}

/** The node badge's message: the field by name, or how many and which. */
export function requiredMessage(missing: PropertyDefinition[]): string {
	if (missing.length === 1) return m.editor_required_parameter({ label: missing[0].label });
	return m.editor_required_parameters({ count: missing.length, labels: missing.map((property) => property.label).join(', ') });
}

const cache = new WeakMap<WorkflowNode, { definitions: Definition[]; missing: PropertyDefinition[] }>();

function cachedMissing(node: WorkflowNode, definitions: Definition[]): PropertyDefinition[] {
	const held = cache.get(node);
	if (held && held.definitions === definitions) return held.missing;
	const missing = missingRequiredParameters(node, resolveDefinition(node.type, node.typeVersion, definitions));
	cache.set(node, { definitions, missing });
	return missing;
}
