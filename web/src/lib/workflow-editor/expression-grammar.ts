import type { ExpressionGrammar } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * The expression surface the server accepts, fetched rather than duplicated.
 *
 * The editor used to hardcode its own root list and its own error message, so a
 * root added in Go was rejected in the editor until somebody remembered to edit
 * one particular component. Anything cached here comes from
 * `GET /api/v1/expression-grammar`, which is generated from the same Go
 * allowlist the evaluator uses.
 */
let grammar: ExpressionGrammar | null = null;

/** Records the grammar the server reported. */
export function setExpressionGrammar(next: ExpressionGrammar | undefined): void {
	grammar = next ?? null;
}

/**
 * Validates the roots used in a template.
 *
 * Returns null while the grammar has not loaded. Guessing with a stale local
 * list is what this replaces, so saying nothing is better than saying something
 * wrong — and the server is the authority either way.
 */
export function unknownExpressionRoot(text: string): string | null {
	const roots = expressionRoots();
	if (roots.length === 0) return null;
	const used = [...text.matchAll(/\{\{\s*(\$[A-Za-z0-9_]*\(?)/g)].map((match) => match[1]);
	for (const root of used) {
		// `$('Node')` is spelled `$(` in the allowlist, because it takes a
		// quoted argument rather than being a plain name.
		if (roots.includes(root)) continue;
		if (root.endsWith('(') && roots.includes(root.slice(0, -1))) continue;
		return root;
	}
	return null;
}

/** The roots to name in a hint, in the order the server listed them. */
export function expressionRoots(): string[] {
	return grammar?.roots ?? [];
}

/** The function names to name in a hint, in the order the server listed them. */
export function expressionFunctions(): string[] {
	return grammar?.functions ?? [];
}

/**
 * Best-effort expression check beyond the root allowlist: brace balance plus
 * unknown roots (delegated) plus names the served function list does not carry.
 *
 * The served list is whatever the engine's own allowlist reports, and it now
 * carries method names (`toUpperCase`), namespace members (`JSON.stringify`,
 * `Object.keys`, `Math.round`, `DateTime.now`) and the Luxon-style methods on a
 * DateTime (`toFormat`, `plus`) — the engine evaluates all of them, so the
 * check must never name them as missing. It flags only what the list does not
 * carry, which is how `require('fs')` and a misspelled method are caught. The
 * server remains the authority: this never claims a value, only flags shapes
 * the server will reject.
 */
export function validateExpressionShape(text: string): string | null {
	const opens = (text.match(/\{\{/g) ?? []).length;
	const closes = (text.match(/\}\}/g) ?? []).length;
	if (opens === 0) return m.canvas_expression_literal();
	if (opens !== closes) return m.canvas_expression_unbalanced();
	const unknown = unknownExpressionRoot(text);
	if (unknown) {
		const roots = expressionRoots();
		return roots.length > 0
			? m.canvas_expression_unknown_root({ name: unknown, roots: roots.join(', ') })
			: m.canvas_expression_unknown_root_bare({ name: unknown });
	}
	const functions = expressionFunctions();
	if (functions.length > 0) {
		for (const match of text.matchAll(/\.([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
			const name = match[1];
			if (!functions.includes(name)) {
				return m.canvas_expression_unknown_function({ name });
			}
		}
		for (const match of text.matchAll(/(^|[^\w$.)])([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
			const name = match[2];
			if (name === 'if' || name === 'for' || name === 'while' || name === 'function') continue;
			if (!functions.includes(name)) {
				return m.canvas_expression_unknown_function({ name });
			}
		}
	}
	return null;
}

/**
 * The node names a template reads through `$('Name')`, `$items('Name')` and
 * `$node['Name']`, in either quote style, inside its `{{ }}` parts only.
 *
 * Text outside the braces is sent as written, so a `$('…')` there is not a
 * reference. A backslash-escaped quote inside a name is read as the quote, the
 * way the evaluator reads the string. A name built at run time, such as
 * `$('Row ' + n)`, is not a literal and is left alone.
 */
export function referencedNodeNames(text: string): string[] {
	const names: string[] = [];
	for (const segment of text.matchAll(/\{\{([\s\S]*?)\}\}/g)) {
		const body = segment[1];
		for (const match of body.matchAll(/\$(?:items)?\(\s*(['"])((?:\\.|(?!\1)[^\\])*)\1\s*[),]/g)) {
			names.push(unescapeQuoted(match[2]));
		}
		for (const match of body.matchAll(/\$node\[\s*(['"])((?:\\.|(?!\1)[^\\])*)\1\s*\]/g)) {
			names.push(unescapeQuoted(match[2]));
		}
	}
	return names;
}

function unescapeQuoted(raw: string): string {
	return raw.replace(/\\(.)/g, '$1');
}

/**
 * The first node a template reads that the workflow does not have, or null.
 *
 * Only a name missing from the whole workflow is flagged. A node that exists
 * but runs on another branch, or feeds an agent this node is a tool of, can
 * still have output when this node runs, so whether it ran is the server's to
 * say. An empty list means the names are not known here, and says nothing.
 */
export function unknownNodeReference(text: string, workflowNodeNames: readonly string[]): string | null {
	if (workflowNodeNames.length === 0) return null;
	const known = new Set(workflowNodeNames);
	for (const name of referencedNodeNames(text)) {
		if (!known.has(name)) return name;
	}
	return null;
}
