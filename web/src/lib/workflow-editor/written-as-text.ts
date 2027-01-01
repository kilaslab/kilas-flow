import { expressionRoots } from './expression-grammar.js';
import type { ExpressionValue } from './parameter.js';

/**
 * Whether a fixed text holds a `{{ }}` that reads something only an expression knows,
 * such as `$json`. Without the expression mark the step takes the braces as they are:
 * a condition compares them and matches nothing. The editor marks an expression as it
 * is typed, so such a text comes from an agent, the API or another tool.
 *
 * `{{name}}` is some other service's template and is left alone, as the server leaves
 * it alone when it checks a workflow (`textExpressionWarnings`).
 */
export function writtenAsText(value: unknown): value is string {
	const roots = expressionRoots();
	if (typeof value !== 'string' || roots.length === 0 || !value.includes('{{')) return false;
	const known = roots.map((root) => root.replace(/[$()]/g, '\\$&')).join('|');
	return new RegExp(`\\{\\{[^{}]*(?:${known})[^{}]*\\}\\}`).test(value);
}

/** The expression that was meant, without the `=` that n8n writes before one. */
export function asMeant(text: string): ExpressionValue {
	return { mode: 'expression', value: text.replace(/^=/, '') };
}
