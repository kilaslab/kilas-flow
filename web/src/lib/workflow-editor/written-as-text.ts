import { expressionRoots } from './expression-grammar.js';
import type { ExpressionValue } from './parameter.js';

/**
 * The node types that evaluate a `{{ }}` without the expression mark too, so that
 * nothing has to be said of one. The server has the same list (`evaluatesBraces`).
 */
const EVALUATES_BRACES = new Set([
	'kilasflow.gmail',
	'kilasflow.gmailTool',
	'kilasflow.googleSheets',
	'kilasflow.googleSheetsTool',
	'kilasflow.googleDrive',
	'kilasflow.airtable',
	'kilasflow.airtableTool',
	'kilasflow.microsoftExcel',
	'kilasflow.microsoftOutlook',
	'kilasflow.slack',
	'kilasflow.slackTool',
	'kilasflow.discord',
	'kilasflow.whatsApp',
	'kilasflow.vectorStorePinecone',
	'kilasflow.github',
	'kilasflow.notion',
	'kilasflow.linkedIn',
	'kilasflow.reddit',
	'kilasflow.supabase',
	'kilasflow.supabaseTool',
	'kilasflow.wordpress',
	'kilasflow.facebookGraphApi',
	'kilasflow.hackerNews',
	'kilasflow.openWeatherMap',
	'kilasflow.kilasflow',
	'kilasflow.apiTemplateIo',
	'kilasflow.codingAgent',
	'kilasflow.executionData',
	'kilasflow.stopAndError',
	'kilasflow.removeDuplicates',
]);

export function evaluatesBraces(nodeType: string): boolean {
	return EVALUATES_BRACES.has(nodeType);
}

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
	return new RegExp(`\\{\\{[^{}]*(?:${known})(?:[^\\w{}$][^{}]*)?\\}\\}`).test(value);
}

/** The expression that was meant, without the `=` that n8n writes before one. */
export function asMeant(text: string): ExpressionValue {
	return { mode: 'expression', value: text.replace(/^=/, '') };
}
