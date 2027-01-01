import type { Definition, Document, Node as WorkflowNode } from '#lib/api/generated/models/index.js';
import { currentLocale } from '#lib/i18n/locale.svelte.js';
import * as m from '#lib/paraglide/messages.js';

import { resolveDefinition } from './document';
import { expressionRoots, expressionSyntaxError, unknownExpressionRoot, unknownNodeReference, unterminatedExpression } from './expression-grammar';
import type { CanvasValidationIssue } from './validation';

/** The code a client-side expression issue carries. */
export const EXPRESSION_ISSUE_CODE = 'expression_problem';

/**
 * Every node with an expression that fails whatever item reaches it, as canvas
 * issues: the node badge, beside the required-field one.
 *
 * The field already says so under the expression; a node badge is what makes
 * it findable without opening each node, which is what `workflow validate`
 * reports on the server. Only what this side can decide exactly is badged: a
 * `{{` that never closes, a body that is not a JavaScript expression (which
 * the server's parser, a JavaScript subset, refuses too; expression-syntax.ts
 * says what is left to the server), a root the served grammar does not have,
 * and a node name the workflow does not have. The function list is the
 * server's: the field's check for it scans text inside string literals too,
 * and a badge is no place for a guess.
 *
 * A disabled node never evaluates its parameters and is skipped. Results are
 * cached per node object, so a keystroke recomputes one node.
 */
export function expressionIssues(document: Document, definitions: Definition[]): CanvasValidationIssue[] {
	const names = (document.nodes ?? []).map((node) => node.name);
	// The names are part of each node's answer: renaming or deleting another
	// node can make a reference unknown, or known again. Keyed once per call,
	// not once per node.
	const namesKey = names.join('\u0000');
	const issues: CanvasValidationIssue[] = [];
	for (const node of document.nodes ?? []) {
		const message = cachedProblem(node, definitions, names, namesKey);
		if (message) issues.push({ code: EXPRESSION_ISSUE_CODE, nodeID: node.id, message });
	}
	return issues;
}

/**
 * The problem one expression has, or null: one message, the first that
 * applies. A template that does not parse has no root or name worth naming
 * yet, and the server reports its parse error alone.
 */
export function expressionProblem(text: string, workflowNodeNames: readonly string[]): string | null {
	if (unterminatedExpression(text)) return m.canvas_expression_unbalanced();
	const syntax = expressionSyntaxError(text);
	if (syntax) return syntax;
	const root = unknownExpressionRoot(text);
	if (root) {
		const roots = expressionRoots();
		return roots.length > 0
			? m.canvas_expression_unknown_root({ name: root, roots: roots.join(', ') })
			: m.canvas_expression_unknown_root_bare({ name: root });
	}
	const missing = unknownNodeReference(text, workflowNodeNames);
	return missing === null ? null : m.canvas_expression_unknown_node({ name: missing });
}

type Site = { path: (string | number)[]; text: string };

/** Every expression marker in a parameter tree, keys sorted as the server sorts them. */
function expressionSites(value: unknown, path: (string | number)[], sites: Site[]): void {
	if (isExpressionMarker(value)) {
		sites.push({ path, text: value.value });
		return;
	}
	if (Array.isArray(value)) {
		value.forEach((entry, index) => expressionSites(entry, [...path, index], sites));
	} else if (value !== null && typeof value === 'object') {
		const object = value as Record<string, unknown>;
		for (const key of Object.keys(object).sort()) expressionSites(object[key], [...path, key], sites);
	}
}

function isExpressionMarker(value: unknown): value is { mode: 'expression'; value: string } {
	if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
	const marker = value as Record<string, unknown>;
	return marker.mode === 'expression' && typeof marker.value === 'string';
}

/**
 * The field a path sits in, as the panel labels it: the property's label, and
 * for a Set row the row's name (`Fields to Set → x`). Deeper places are named
 * by their property; the server's message names them in full.
 */
function parameterLabel(node: WorkflowNode, definition: Definition | null | undefined, path: (string | number)[]): string {
	const key = String(path[0]);
	const property = definition?.parameters?.find((candidate) => candidate.key === key);
	const label = property?.label?.trim() ? property.label : key;
	if (property?.kind === 'assignmentCollection' && path[1] === 'assignments' && typeof path[2] === 'number') {
		const container = (node.parameters ?? {})[key] as { assignments?: unknown } | undefined;
		const rows = Array.isArray(container?.assignments) ? container.assignments : [];
		const row = rows[path[2]] as { name?: unknown } | undefined;
		const named = row?.name;
		const text = isExpressionMarker(named) ? named.value : named;
		const name = typeof text === 'string' && text.trim() !== '' ? text : m.canvas_expression_row({ position: path[2] + 1 });
		return `${label} → ${name}`;
	}
	return label;
}

function nodeProblem(node: WorkflowNode, definitions: Definition[], names: readonly string[]): string | null {
	if (node.disabled) return null;
	const sites: Site[] = [];
	const parameters = node.parameters ?? {};
	for (const key of Object.keys(parameters).sort()) expressionSites(parameters[key], [key], sites);
	if (sites.length === 0) return null;
	const definition = resolveDefinition(node.type, node.typeVersion, definitions);
	for (const site of sites) {
		const problem = expressionProblem(site.text, names);
		if (problem) return m.canvas_expression_in_parameter({ parameter: parameterLabel(node, definition, site.path), problem });
	}
	return null;
}

/**
 * Each node's last answer. The answer is a message in the UI's language, so
 * the locale is part of the key: switching it re-words every badge rather
 * than leaving the old language on nodes nobody has edited since.
 */
const cache = new WeakMap<WorkflowNode, { definitions: Definition[]; names: string; locale: string; problem: string | null }>();

function cachedProblem(node: WorkflowNode, definitions: Definition[], names: readonly string[], namesKey: string): string | null {
	const locale = currentLocale();
	const hit = cache.get(node);
	if (hit && hit.definitions === definitions && hit.names === namesKey && hit.locale === locale) return hit.problem;
	const problem = nodeProblem(node, definitions, names);
	cache.set(node, { definitions, names: namesKey, locale, problem });
	return problem;
}
