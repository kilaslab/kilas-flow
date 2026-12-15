import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { pinnedNames, resolveDefinition } from './document';
import type { CanvasValidationIssue } from './validation';
import { propertyVisible, withDefaults } from './visibility';

/** The code a client-side required-parameter issue carries. */
export const REQUIRED_PARAMETER_CODE = 'required_parameter_empty';

/** The code the compiler gives a required parameter a node leaves unfilled. */
export const SERVER_REQUIRED_CODE = 'config.required';

/**
 * The required parameters a node shows and leaves unfilled, found while editing.
 *
 * The compiler refuses such a node only when the workflow runs or activates,
 * so until then a missing URL was invisible: the save went through and the
 * node looked fine. This asks exactly what the compiler asks, by the same
 * three rules: which parameters are required (`required`, no default of its
 * own or a list), which of them the node's configuration shows (visibility.ts,
 * a checked port of the Go evaluator) and which stored values leave one
 * unfilled (`requiredValueMissing`, a checked port of
 * internal/property/required.go). The shared fixture
 * internal/property/testdata/required.json pins all three on both sides, so a
 * badge here is a refusal there and no badge here is no refusal there.
 */
export function missingRequiredParameters(node: WorkflowNode, definition: Definition | null | undefined): PropertyDefinition[] {
	// A disabled node never runs, and the compiler does not ask anything of it.
	if (!definition || node.disabled) return [];
	return missingRequiredProperties(definition.parameters ?? [], node.parameters ?? {}, String(node.typeVersion ?? ''));
}

/** The property-list half of missingRequiredParameters, which the fixture pins. */
export function missingRequiredProperties(properties: PropertyDefinition[], stored: Record<string, unknown>, typeVersion: string): PropertyDefinition[] {
	const shown = withDefaults(properties, stored);
	return properties.filter(
		(property) =>
			property.required &&
			property.kind !== 'notice' &&
			// The compiler asks only for a required field with no default of its
			// own (or one that holds a list); one with a default runs on that
			// default when nothing is stored, as an imported or API-made node does.
			(property.default == null || property.typeOptions?.multipleValues === true) &&
			propertyVisible(property, shown, typeVersion) &&
			requiredValueMissing(property, stored[property.key])
	);
}

/**
 * Whether a stored value leaves a required property unfilled: the port of
 * `property.RequiredValueMissing`.
 *
 * Missing is absent or null, blank text, an expression with a blank body, a
 * resource locator with nothing chosen, an empty list, and a list-valued
 * fixedCollection with no entry in any group. A number (0 too), a boolean
 * (false too) and any other object are filled: what a collection or a
 * condition set holds is the node's own validator's to check.
 */
export function requiredValueMissing(property: Pick<PropertyDefinition, 'kind' | 'typeOptions'>, value: unknown): boolean {
	if (blank(value)) return true;
	if (isExpressionMarker(value)) return false;
	if (property.kind === 'resourceLocator') {
		// Read as LocatorIsSet reads it: a bare string is an ID, an object has
		// to carry the sentinel, and anything else names nothing.
		if (typeof value === 'string') return false;
		if (isObject(value) && value.__rl === true) return blank(value.value);
		return true;
	}
	if (property.kind === 'fixedCollection' && property.typeOptions?.multipleValues === true && isObject(value)) return !anyEntry(value);
	return false;
}

/** The part of the rule every kind shares. */
function blank(value: unknown): boolean {
	if (value === undefined || value === null) return true;
	if (typeof value === 'string') return value.trim() === '';
	if (Array.isArray(value)) return value.length === 0;
	if (isExpressionMarker(value)) return value.value.trim() === '';
	return false;
}

/** A group holding something other than a list counts as an entry, as on the server. */
function anyEntry(groups: Record<string, unknown>): boolean {
	return Object.values(groups).some((entries) => entries !== null && entries !== undefined && (!Array.isArray(entries) || entries.length > 0));
}

function isObject(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isExpressionMarker(value: unknown): value is { mode: 'expression'; value: string } {
	return isObject(value) && value.mode === 'expression' && typeof value.value === 'string';
}

/**
 * One issue per required field a node leaves unfilled, across a document,
 * each named by the field's label ("URL is required").
 *
 * A pinned node is skipped as the compiler skips it: its pinned items are its
 * output, so it never runs and never needs its parameters. The answer is
 * cached per node object: the draft is immutable, so a keystroke replaces one
 * node and every other node's answer is reused.
 */
export function requiredParameterIssues(document: Document, definitions: Definition[]): CanvasValidationIssue[] {
	const pinned = pinnedNames(document);
	const issues: CanvasValidationIssue[] = [];
	for (const node of document.nodes ?? []) {
		if (pinned.has(node.name)) continue;
		for (const property of cachedMissing(node, definitions)) {
			issues.push({ code: REQUIRED_PARAMETER_CODE, nodeID: node.id, parameter: property.key, message: m.editor_required_parameter({ label: property.label }) });
		}
	}
	return issues;
}

const cache = new WeakMap<WorkflowNode, { definitions: Definition[]; missing: PropertyDefinition[] }>();

function cachedMissing(node: WorkflowNode, definitions: Definition[]): PropertyDefinition[] {
	const held = cache.get(node);
	if (held && held.definitions === definitions) return held.missing;
	const missing = missingRequiredParameters(node, resolveDefinition(node.type, node.typeVersion, definitions));
	cache.set(node, { definitions, missing });
	return missing;
}

/**
 * Puts the live required-field issues and the server's issues together, so a
 * field is reported once.
 *
 * The compiler's own required-parameter issue names a node and a field
 * (`config.required` at `/nodes/N/parameters/url`), and the live check asks the
 * same question by the same rule. So wherever the editor can answer it (the
 * node is on the canvas and its type is in the catalogue) the live answer
 * stands in for the server's: while the field is still unfilled, the server's
 * line becomes the readable one ("Call API: URL is required"); once it is
 * filled, the line goes, without waiting for the next save or run. A server
 * issue the editor cannot answer is kept as the server wrote it.
 *
 * `list` is what the issue list and the run toast show: the server's issues,
 * so a field only the live check found is not listed until the server says
 * so. `canvas` is what the node badges read: every live issue and every
 * server issue that is not one of them.
 */
export function mergeRequiredIssues(
	server: CanvasValidationIssue[],
	live: CanvasValidationIssue[],
	document: Pick<Document, 'nodes'>,
	definitions: Definition[]
): { list: CanvasValidationIssue[]; canvas: CanvasValidationIssue[] } {
	const liveByField = new Map(live.filter((issue) => issue.nodeID && issue.parameter).map((issue) => [fieldKey(issue.nodeID!, issue.parameter!), issue]));
	const nodes = new Map((document.nodes ?? []).map((node) => [node.id, node]));
	const listed = new Set<string>();
	const list: CanvasValidationIssue[] = [];
	const canvas: CanvasValidationIssue[] = [...live];
	for (const issue of server) {
		const node = issue.code === SERVER_REQUIRED_CODE && issue.nodeID && issue.parameter ? nodes.get(issue.nodeID) : undefined;
		if (!node || !resolveDefinition(node.type, node.typeVersion, definitions)) {
			list.push(issue);
			canvas.push(issue);
			continue;
		}
		const key = fieldKey(node.id, issue.parameter!);
		const current = liveByField.get(key);
		// Filled since the server answered, or already listed once.
		if (!current || listed.has(key)) continue;
		listed.add(key);
		list.push({ ...current, code: SERVER_REQUIRED_CODE, message: m.editor_issue_on_node({ node: node.name, message: current.message }) });
	}
	return { list, canvas };
}

function fieldKey(nodeID: string, parameter: string): string {
	return `${nodeID}\u0000${parameter}`;
}
