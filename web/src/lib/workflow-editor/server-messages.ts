import * as m from '#lib/paraglide/messages.js';

import type { CanvasValidationIssue } from './validation';

/**
 * The server's sentences in the editor's language.
 *
 * The API answers in English, because one deployment serves editors in several
 * languages and most callers are programs. The editor is read by a person, so
 * the sentences a person meets while saving, activating and reading a run are
 * said again here in the language they chose. A sentence this table does not
 * know is shown as the server wrote it: an English explanation is worth more
 * than a translated "something went wrong".
 *
 * In a sentence, `{q}` is a name in quotes, `{n}` a number and `{*}` any text;
 * each is handed to the message in order. server-messages.test.ts holds every
 * sentence to the Go sources, so rewording one there fails here.
 */
export const SERVER_SENTENCES: readonly [sentence: string, say: (...parts: string[]) => string][] = [
	['workflow validation failed', () => m.server_workflow_invalid()],
	['workflow draft is invalid', () => m.server_workflow_invalid()],
	['workflow node {q} is disconnected from the trigger', (node) => m.server_step_disconnected({ node })],
	['workflow node {q} requires an incoming {q} connection', (node) => m.server_step_needs_input({ node })],
	['node {q} requires a connection on port {q}', (node, port) => m.server_step_needs_port({ node, port })],
	['node {q} requires a {*} credential', (node) => m.server_step_needs_credential({ node })],
	['workflow graph must contain at least one node', () => m.server_no_steps()],
	['workflow graph must contain at least one trigger root', () => m.server_no_trigger()],
	['workflow trigger must not have incoming connections', () => m.server_trigger_has_input()],
	['workflow graph must not contain a cycle, except {*}', () => m.server_cycle()],
	['workflow graph must not contain duplicate connections', () => m.server_duplicate_connection()],
	['a workflow may contain only one When chat message received node', () => m.server_one_chat_trigger()],
	['the tool name must be small letters, numbers and underscores, starting with a letter, at most 64, such as check_order_status', () => m.server_tool_name()],
	[
		'request target is not allowed: {*} address {*}: this server keeps workflows away from its own machine and network; whoever runs it can allow this one by adding {q} to outbound.allowed_private_endpoints',
		(_, address, endpoint) => m.server_private_address({ address, endpoint })
	],
	['a schedule needs at least one trigger rule', () => m.server_schedule_rule()],
	['a field to set has no name: name it, or remove its row', () => m.server_set_field_name()],
	['a tool needs a description that says when to use it: the agent decides from it', () => m.server_tool_description()],
	['input {n} needs a name of letters, numbers and underscores, not starting with a number, at most 64', (index) => m.server_tool_input_name({ index })],
	['the input {q} is listed twice', (name) => m.server_tool_input_twice({ name })],
	['another workflow already publishes a tool named {*}: rename one of them', (name) => m.server_tool_taken({ name })],
	['workflow {*} already publishes a tool named {*}: rename one of them', (_, name) => m.server_tool_taken({ name })],
	['another workflow already serves this webhook path: change the path on one of them', () => m.server_webhook_taken()],
	['workflow {*} already serves this webhook path: change the path on one of them', () => m.server_webhook_taken()],
	['Not saved, because the data table has no column with this name: {*}', (fields) => m.server_fields_not_saved({ fields })],
	[
		'none of the incoming fields can be saved in this data table, because it has no column with this name: {*}. Rename the fields to match the columns, or map each column instead',
		(fields) => m.server_no_field_matches({ fields })
	],
	['{q} takes the names of fields, not an expression: {*}', (label, todo) => m.server_names_not_expression({ label, todo: namesTodo(todo) })],
	['no item has a field called {*}, so there is nothing to compare', (fields) => m.server_no_item_has_field({ fields })],
	['the data table this step uses no longer exists: choose another one, or this step fails each time it runs', () => m.server_table_gone()],
	['the data table has no column {q}: open this step and choose its columns again, or it fails each time it runs', (column) => m.server_column_gone({ column })],
	['the column {q} cannot be filled in by this step: remove it, or this step fails each time it runs', (column) => m.server_column_not_writable({ column })],
	['the data table needs a value in the column {q}, and this step gives it none: fill it in, or no new row is saved', (column) => m.server_column_required({ column })],
	['the column {q} takes {*} and is empty: fill it in, or this step fails each time it runs', (column, takes) => m.server_column_empty({ column, takes: columnTakes(takes) })],
	['the column {q} takes {*}, and the text {q} is not that: change it, or this step fails each time it runs', (column, takes, value) => m.server_column_text({ column, takes: columnTakes(takes), value })],
	['the column {q} takes {*}, and the value {q} is not that: change it, or this step fails each time it runs', (column, takes, value) => m.server_column_value({ column, takes: columnTakes(takes), value })],
	['the rows cannot be sorted by the column {q}, because it takes {*}: choose another column, or this step fails each time it runs', (column, takes) => m.server_column_not_sortable({ column, takes: columnTakes(takes) })],
	['the column {q} is filled with {q} as plain text, so that text is saved and not the value: switch the column to Expression', (column, value) => m.server_column_plain_text({ column, value })],
	['the condition on the column {q} compares with {q} as plain text, not with the value: switch the condition to Expression', (column, value) => m.server_condition_plain_text({ column, value })],
	['the condition on the column {q} does not fit it, because it takes {*}: change the condition, or this step fails each time it runs', (column, takes) => m.server_condition_misfit({ column, takes: columnTakes(takes) })],
	['the column {q} cannot be counted up, because it takes {*}: choose a number column, or this step fails each time it runs', (column, takes) => m.server_column_not_counter({ column, takes: columnTakes(takes) })],
	['this editor was not given access to a data table; the app it is part of decides which ones it can use', () => m.server_no_table_granted()],
	['data table {q} lacks columns that {q} has: {*}. A step that uses one fails on staging.', (table, production, columns) => m.staging_notice_columns({ table, production, columns })],
	['staging runs another revision by now: look at it again, then promote it', () => m.staging_notice_changed()],
	['there is no earlier published revision to go back to', () => m.staging_notice_no_previous()],
	['email address or password is incorrect', () => m.server_sign_in_wrong()],
	['too many sign-in attempts; wait and try again', () => m.server_sign_in_too_many()],
	['too many attempts; wait and try again', () => m.server_sign_in_too_many()],
	['sign-in is busy; try again shortly', () => m.server_sign_in_busy()],
	["that is not this server's setup code", () => m.server_setup_code_wrong()],
	["creating the owner account takes the setup code from the server's log", () => m.server_setup_code_missing()],
	['the accounts of this server changed while this one was created: try again', () => m.server_setup_changed()],
	['there is nothing to set up here: this server already has an owner or keys in use, or runs with sign-in switched off', () => m.server_setup_done()],
	['this server already has an account with that address: use its password, or another address', () => m.server_setup_email_taken()],
	["this workspace has {n} connected apps and can't have more: disconnect one in Settings first", (count) => m.server_apps_full({ count })]
];

/** What to write in place of an expression where a step takes the names of fields. */
function namesTodo(todo: string): string {
	const [, fixed, written] = /^(switch it to Fixed and )?write ([^]*)$/.exec(todo) ?? [];
	if (written === undefined) return todo;
	const name = written === 'the name itself, such as id' ? m.server_names_itself() : written;
	return fixed ? m.server_names_switch({ name }) : m.server_names_write({ name });
}

/** What a data table column of each type takes, by the server's words for it. */
const COLUMN_TAKES: Record<string, () => string> = {
	text: m.server_takes_text,
	'a number': m.server_takes_number,
	'true or false': m.server_takes_boolean,
	'a date and time': m.server_takes_date,
	'a whole number': m.server_takes_integer,
	'a decimal number': m.server_takes_decimal,
	'a date': m.server_takes_dateonly,
	'one of its options': m.server_takes_options,
	'a JSON value': m.server_takes_json,
	'the id of a row': m.server_takes_reference,
	'a file': m.server_takes_file
};

function columnTakes(words: string): string {
	return COLUMN_TAKES[words]?.() ?? words;
}

/** What the server puts in front of a sentence to say which step or item it is about. */
const WRAPPERS: readonly [sentence: string, say: (part: string, message: string) => string][] = [
	['node {q} configuration is invalid: {*}', (node, message) => m.server_about_step({ node, message })],
	['node {q} setting is invalid: {*}', (node, message) => m.server_about_step({ node, message })],
	['node {q}: {*}', (node, message) => m.server_about_step({ node, message })],
	['item {n}: {*}', (item, message) => m.server_about_item({ item, message })],
	// What an HTTP call that never left is wrapped in: the sentence names the address itself.
	...['Get', 'Post', 'Put', 'Patch', 'Delete', 'Head', 'Options'].map((method): (typeof WRAPPERS)[number] => [`${method} {q}: {*}`, (_, message) => message])
];

// A quoted name ends at its first quote that is not escaped. A name put in the
// place of an id by withNodeNames is not escaped, and one with a quote in it is
// then left in English rather than guessed at: the name is its author's text.
const PARTS: Record<string, string> = { '{q}': '"((?:[^"\\\\]|\\\\.)*)"', '{n}': '(\\d+)', '{*}': '([^]+)' };

function matcher(sentence: string): RegExp {
	const body = sentence
		.split(/(\{[qn*]\})/)
		.map((part) => PARTS[part] ?? part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
		.join('');
	return new RegExp(`^${body}$`);
}

const known = SERVER_SENTENCES.map(([sentence, say]) => ({ pattern: matcher(sentence), say }));
const wrappers = WRAPPERS.map(([sentence, say]) => ({ pattern: matcher(sentence), say }));

/** No sentence of ours is longer, and one that is holds something a person did not write to be read. */
const LONGEST = 4000;
/** `node "X": item 3: <sentence>` is the deepest the server nests. */
const DEEPEST = 3;

/** One of the server's sentences in the current language, or as it was written when it is not one of ours. */
export function localizeServerMessage(text: string, depth = 0): string {
	if (text.length > LONGEST || depth > DEEPEST) return text;
	for (const { pattern, say } of known) {
		const match = pattern.exec(text);
		if (match) return say(...match.slice(1).map(unquote));
	}
	for (const { pattern, say } of wrappers) {
		const match = pattern.exec(text);
		if (!match) continue;
		// Said only around a sentence that is said too: half a line in each
		// language reads worse than all of it in one. The first that fits is the
		// only one tried: names are their author's text, and a name written to
		// fit two of these doubled the work at every level of it.
		const inner = localizeServerMessage(match[2], depth + 1);
		return inner === match[2] ? text : say(unquote(match[1]), inner);
	}
	return text;
}

/** Issues with their sentences in the current language. */
export function localizeIssues(issues: CanvasValidationIssue[]): CanvasValidationIssue[] {
	return issues.map((issue) => {
		const message = localizeServerMessage(issue.message);
		return message === issue.message ? issue : { ...issue, message };
	});
}

/** Go writes a name with %q, so a quote or a backslash inside it is escaped. */
function unquote(text: string): string {
	return text.replace(/\\(["\\])/g, '$1');
}
