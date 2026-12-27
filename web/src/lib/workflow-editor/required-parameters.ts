import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { pinnedNames, resolveDefinition } from './document';
import { localizeServerMessage } from './server-messages';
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
		(property) => asksFor(property) && propertyVisible(property, shown, typeVersion) && requiredValueMissing(property, stored[property.key])
	);
}

/**
 * Whether the rule asks for a property at all, before its visibility and its
 * value: required, not a notice, and with no default of its own (or one that
 * holds a list). One with a default runs on that default when nothing is
 * stored, as an imported or API-made node does, so the compiler does not ask
 * for it either.
 */
function asksFor(property: PropertyDefinition): boolean {
	return property.required === true && property.kind !== 'notice' && (property.default == null || property.typeOptions?.multipleValues === true);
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

/**
 * Every character blank text may consist of: the port of Go's
 * `property.BlankCharacters`. An explicit class, not `String.prototype.trim`,
 * because JavaScript's white space and Go's differ (U+0085 is Go's only,
 * U+FEFF JavaScript's only), and both sides have to count the same text as
 * blank. The list is both.
 */
const BLANK_CHARACTERS = '\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000\\ufeff';
const BLANK_TEXT = new RegExp(`^[${BLANK_CHARACTERS}]*$`);
const BLANK_PLACEHOLDER = new RegExp(`\\{\\{[${BLANK_CHARACTERS}]*\\}\\}`, 'g');

/** The part of the rule every kind shares. */
function blank(value: unknown): boolean {
	if (value === undefined || value === null) return true;
	if (typeof value === 'string') return BLANK_TEXT.test(value);
	if (Array.isArray(value)) return value.length === 0;
	if (isExpressionMarker(value)) return blankTemplate(value.value);
	return false;
}

/**
 * An expression body with nothing to evaluate: blank, or only `{{ }}`
 * placeholders with blank between the braces (what typing `=` into an empty
 * field stores), after an optional leading `=`. The port of Go's
 * blankTemplate.
 */
function blankTemplate(body: string): boolean {
	const rest = body.startsWith('=') ? body.slice(1) : body;
	return BLANK_TEXT.test(rest.replace(BLANK_PLACEHOLDER, ''));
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
 * same question by the same rule. So where the live check actually answered
 * for that field, its answer stands in for the server's: while the field is
 * still unfilled, the server's line becomes the readable one ("Call API: URL is
 * required"); once it is filled, the line goes, without waiting for the next
 * save or run.
 *
 * The live check answers only for a node it looked at: on the canvas, of a
 * type the catalogue has, a field the catalogue declares as required, and
 * neither disabled nor pinned. Activation compiles without pins
 * (CompileUnpinned), so it refuses a pinned node's empty field that the live
 * check, which follows the manual run, skips; such a refusal, and any other
 * the live check could not have answered, stays listed (readably where the
 * node and field are known) and on the node's badge. A server issue about
 * nothing the editor knows is kept as the server wrote it.
 *
 * When the server's sentence says more than "<key> is required" (the node's
 * validator gave a reason: "toolDescription is required so the model knows
 * when to call it"), the readable line keeps that reason after the label.
 *
 * `list` is what the issue list and the run toast show: the server's issues,
 * so a field only the live check found is not listed until the server says
 * so. `canvas` is what the node badges read: every live issue and every
 * server issue that is not one of them.
 */
export function mergeRequiredIssues(
	server: CanvasValidationIssue[],
	live: CanvasValidationIssue[],
	document: Pick<Document, 'nodes' | 'pinData'>,
	definitions: Definition[],
	credentialName: (typeID: string) => string = (typeID) => typeID
): { list: CanvasValidationIssue[]; canvas: CanvasValidationIssue[] } {
	const liveByField = new Map(live.filter((issue) => issue.nodeID && issue.parameter).map((issue) => [fieldKey(issue.nodeID!, issue.parameter!), issue]));
	const nodes = new Map((document.nodes ?? []).map((node) => [node.id, node]));
	const pinned = new Set(Object.keys(document.pinData ?? {}));
	const listed = new Set<string>();
	const list: CanvasValidationIssue[] = [];
	const canvas: CanvasValidationIssue[] = [...live];
	const saidOnce = new Set<string>();
	const cameAs = new Map<CanvasValidationIssue, CanvasValidationIssue>();
	const lacksCredential = new Set(server.filter((issue) => issue.code === SERVER_REQUIRED_CODE && issue.credential).map((issue) => issue.nodeID));
	const say = (issue: CanvasValidationIssue, readable: CanvasValidationIssue | undefined, name: string | undefined) => {
		const badge = readable ?? issue;
		const line = readable && name ? { ...readable, message: m.editor_issue_on_node({ node: name, message: readable.message }) } : issue;
		// A run and an activation refused for the same reason say it once.
		const key = `${issue.nodeID ?? issue.connectionID ?? ''}\u0000${line.message}`;
		if (saidOnce.has(key)) return;
		saidOnce.add(key);
		cameAs.set(line, issue);
		list.push(line);
		canvas.push(badge);
	};
	for (const issue of server) {
		const about = issue.nodeID ? nodes.get(issue.nodeID) : undefined;
		if (about && issue.code === SERVER_REQUIRED_CODE && issue.credential) {
			// Chosen since the server answered.
			if (about.credentials?.[issue.credential]) continue;
			say(issue, { ...issue, message: m.editor_required_credential({ type: credentialName(issue.credential) }) }, about.name);
			continue;
		}
		const node = issue.code === SERVER_REQUIRED_CODE && issue.nodeID && issue.parameter ? nodes.get(issue.nodeID) : undefined;
		const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : undefined;
		const property = definition?.parameters?.find((entry) => entry.key === issue.parameter);
		if (!node || !property) {
			// The node's own check of a missing credential, said above.
			if (about && lacksCredential.has(about.id) && /configuration is invalid: .*credential/.test(issue.message)) continue;
			const plain = about ? plainReason(issue, about) : undefined;
			say(issue, plain === undefined ? undefined : { ...issue, message: plain }, about?.name);
			continue;
		}
		const key = fieldKey(node.id, property.key);
		if (listed.has(key)) continue;
		const answered = asksFor(property) && !node.disabled && !pinned.has(node.name);
		const current = liveByField.get(key);
		// Filled since the server answered.
		if (answered && !current) continue;
		listed.add(key);
		const message = m.editor_required_parameter({ label: property.label }) + restatedReason(issue.message, property.key);
		const readable: CanvasValidationIssue = { code: SERVER_REQUIRED_CODE, nodeID: node.id, parameter: property.key, message };
		list.push({ ...readable, message: m.editor_issue_on_node({ node: node.name, message }) });
		if (!current) canvas.push(readable);
		else if (current.message !== message) canvas[canvas.indexOf(current)] = { ...current, message };
	}
	return { list: list.filter((issue) => !saysListedField(cameAs.get(issue) ?? issue, listed)), canvas };
}

/**
 * What a server issue about one node says without naming the node first: the
 * line and the badge put its name in front themselves. The refusals every
 * beginner meets (nothing leads to the node, nothing is in a slot it needs)
 * are said in the reader's language, and so is a sentence of ours that
 * server-messages knows; any other keeps the server's reason,
 * without `node "…" configuration is invalid:`. Undefined when the sentence
 * is of another shape, and is then shown as it came.
 */
function plainReason(issue: CanvasValidationIssue, node: WorkflowNode): string | undefined {
	if (issue.code === 'node.unknown_type' || issue.code === 'node.unknown_version') return m.editor_issue_unknown_type();
	const text = issue.message;
	if (/^workflow node "(?:[^"\\]|\\.)*" (requires an incoming "[^"]*" connection|is disconnected from the trigger)$/.test(text)) return m.editor_issue_not_connected();
	const slot = /^node "(?:[^"\\]|\\.)*" requires a connection on port "([^"]*)"$/.exec(text)?.[1];
	if (slot !== undefined) return m.editor_issue_slot_empty({ slot });
	const reason = /^node "(?:[^"\\]|\\.)*"(?::| configuration is invalid:) ([\s\S]+)$/.exec(text)?.[1];
	if (reason === undefined) return undefined;
	return node.name === '' ? undefined : localizeServerMessage(reason);
}

/**
 * Whether a server issue only says again what the list already says readably:
 * the compiler reports an empty required field once as the missing field and
 * once as the node's validator put it ("configuration is invalid: assignments
 * must be a non-empty object"), and both named the same field of the same node.
 */
function saysListedField(issue: CanvasValidationIssue, listed: ReadonlySet<string>): boolean {
	if (!issue.nodeID || issue.code === SERVER_REQUIRED_CODE) return false;
	const field = /configuration is invalid: ([A-Za-z_]\w*)\b/.exec(issue.message)?.[1];
	return field !== undefined && listed.has(fieldKey(issue.nodeID, field));
}

/**
 * What a server `config.required` sentence says after "<key> is required",
 * when it says more: the node validator's reason, which the compiler keeps
 * when it folds that sentence into the field's issue (restatedRequirement in
 * internal/workflow/compiler.go reads the same shape). "" when the sentence is
 * the bare requirement or another sentence altogether.
 */
export function restatedReason(serverMessage: string, key: string): string {
	// The compiler writes `node "<id>": …`; withNodeNames may have put the
	// node's name in its place. Either is a Go-quoted string.
	const sentence = serverMessage.replace(/^node "(?:[^"\\]|\\.)*": /, '');
	const bare = `${key} is required`;
	if (!sentence.startsWith(bare)) return '';
	const rest = sentence.slice(bare.length);
	return rest.startsWith(' ') || rest.startsWith(':') ? rest : '';
}

function fieldKey(nodeID: string, parameter: string): string {
	return `${nodeID}\u0000${parameter}`;
}
