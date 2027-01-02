import type { Definition, Node } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { createWorkflowNode } from './document';
import { resolvedPorts } from './ports';

/**
 * Node types the registry carries only so an import stays visible.
 *
 * `kilasflow.unsupported` is the placeholder an unmappable imported node
 * becomes and `kilasflow.foreignCode` holds a Python Code node imported where
 * Python does not run. Both
 * refuse at compile time by construction, so adding one from the picker can
 * only produce a workflow that cannot be activated — which is exactly what the
 * picker must not offer. (A JavaScript body in `kilasflow.foreignCode`, from a
 * workflow imported before JavaScript ran, does run; new JavaScript is written
 * in `kilasflow.jsCode`, which the picker offers.)
 *
 * Named here rather than in the payload because the catalogue has no flag for
 * it yet; when the registry can mark a definition import-only, this list is
 * what it replaces.
 */
export const UNSUPPORTED_TYPE = 'kilasflow.unsupported';
export const IMPORT_ONLY_TYPES: Record<string, true> = { [UNSUPPORTED_TYPE]: true, 'kilasflow.foreignCode': true };

export type CatalogFilter = {
	/** Only nodes that start a workflow. */
	triggersOnly?: boolean;
	/**
	 * Only nodes that can receive `main` items after an existing step.
	 *
	 * Ignored when `providesKind` is set: the picker says it is "connecting" for
	 * an attachment slot too, and a sub-node (a model, a memory, a tool) has no
	 * main input by design, so asking for both listed nothing (BUG-w1jp70).
	 */
	acceptsMain?: boolean;
	/** Only nodes that provide an output of this kind — an agent slot asking for a model. */
	providesKind?: string;
	/** Only nodes that can be attached to an input of this kind. */
	acceptsKind?: string;
};

/**
 * A node type offered in one of its modes: the role a type plays only when a
 * parameter says so (a vector store is a tool in Retrieve as Tool mode, and the
 * store a Vector Store Tool queries in Retrieve mode).
 */
export type CatalogVariant = {
	/** The mode's value, which also keys the picker row. */
	mode: string;
	/** The parameter values that select the mode; the new node is created with them. */
	parameters: Record<string, unknown>;
	/** What the picker prints: the node's name and the role this mode plays. */
	label: string;
};

/**
 * One row of the picker. A plain entry is the definition itself; a mode
 * variant is the same definition carrying the mode it is offered in. Its
 * `displayName` stays the type's own, because that is what the new node is
 * named after — only the row's label names the role.
 */
export type CatalogEntry = Definition & { variant?: CatalogVariant };

/**
 * The parameter whose value decides a node's ports, for the types whose ports
 * depend on their configuration at all (ports.ts `resolvedPorts`).
 */
const MODE_PARAMETER = 'mode';

/**
 * The picker's catalogue: what can be added to a canvas, once each.
 *
 * The registry is versioned — MySQL is registered at v1 and v2, and the import
 * placeholder at four arities — and a picker entry per version shows the same
 * node four times with no way to tell them apart. An existing node keeps its
 * older version; only what is *offered* is collapsed, which is what n8n does.
 *
 * For an attachment slot (`providesKind`) a type whose static ports do not
 * provide the kind is still offered once for each of its modes whose resolved
 * ports do (FEAT-q80xe3): a vector store declares main in and main out, but in
 * Retrieve as Tool mode it is a tool and in Retrieve mode it is exactly what a
 * Vector Store Tool's slot takes. The modes come from the definition's own
 * `mode` options and the ports from `resolvedPorts`, the mirror of Go's
 * `PortsFor` that ports.golden.test.ts holds to the server, so no table here
 * names a type or a mode. Everywhere else — the general picker, the next step
 * after a main output — a type is still listed once.
 */
export function catalogEntries(definitions: Definition[], filter: CatalogFilter = {}): CatalogEntry[] {
	const latest = new Map<string, Definition>();
	// Types left out only because their static outputs lack the slot's kind:
	// the ones that may still fit it in some mode.
	const byMode = new Map<string, Definition>();
	for (const definition of definitions) {
		if (IMPORT_ONLY_TYPES[definition.type]) continue;
		if (definition.unavailable) continue;
		if (filter.triggersOnly && !(definition.group ?? []).includes('trigger')) continue;
		// Behaviour comes from the group and the ports, never from the display
		// category: a node filed somewhere unexpected is still a trigger if it
		// starts workflows.
		if (filter.acceptsMain && !filter.providesKind && !(definition.inputs ?? []).some((port) => port.kind === 'main')) continue;
		if (filter.acceptsKind && !(definition.inputs ?? []).some((port) => port.kind === filter.acceptsKind)) continue;
		const fits = !filter.providesKind || (definition.outputs ?? []).some((port) => port.kind === filter.providesKind);
		keepLatest(fits ? latest : byMode, definition);
	}
	const entries: CatalogEntry[] = [...latest.values()];
	if (filter.providesKind) {
		for (const definition of byMode.values()) {
			// A version that fits as it is already offers the type, plainly.
			if (latest.has(definition.type)) continue;
			entries.push(...modeVariants(definition, filter.providesKind));
		}
	}
	const ranks = categoryRanks(definitions);
	const rank = (entry: CatalogEntry) => ranks.get(entry.category) ?? LEADING_CATEGORY_OF.length;
	return entries.sort(
		(left, right) =>
			Number(isPart(left)) - Number(isPart(right)) ||
			rank(left) - rank(right) ||
			left.category.localeCompare(right.category) ||
			leads(right) - leads(left) ||
			entryLabel(left).localeCompare(entryLabel(right))
	);
}

function keepLatest(into: Map<string, Definition>, definition: Definition) {
	const current = into.get(definition.type);
	if (!current || definition.version > current.version) into.set(definition.type, definition);
}

/**
 * The entries a type is offered as for a slot of `kind`: one per option of its
 * `mode` parameter whose resolved ports provide that kind, judged on exactly
 * the node the picker would create. Two modes that resolve the same port shape
 * are one role, so only the first is offered.
 */
export function modeVariants(definition: Definition, kind: string): CatalogEntry[] {
	const property = (definition.parameters ?? []).find((entry) => entry.key === MODE_PARAMETER && entry.kind === 'options');
	if (!property) return [];
	const variants: CatalogEntry[] = [];
	const shapes = new Set<string>();
	for (const option of property.options ?? []) {
		if (typeof option.value !== 'string' || option.value === '') continue;
		const entry: CatalogEntry = {
			...definition,
			variant: {
				mode: option.value,
				parameters: { [MODE_PARAMETER]: option.value },
				label: roleLabel(definition.displayName, kind, option.label || option.value)
			}
		};
		// Judged on exactly the node choosing the entry creates: defaults and all.
		const probe = withVariant(createWorkflowNode(entry, { x: 0, y: 0 }, () => 'probe'), entry);
		const ports = resolvedPorts(probe, definition);
		if (!ports.outputs.some((port) => port.kind === kind)) continue;
		const shape = JSON.stringify(ports);
		if (shapes.has(shape)) continue;
		shapes.add(shape);
		variants.push(entry);
	}
	return variants;
}

/**
 * A variant's label: the type's name and the role it plays in the slot.
 *
 * Named by the slot's kind rather than by the mode's spelling, because the kind
 * is what the variant was offered for and Go reads several spellings of one
 * mode (`retrieve-as-tool`, `retrieveAsTool`, padded or capitalised). A slot
 * kind with no role message of its own is named by the mode option's label.
 * One type is offered at most once per port shape for a slot, and today every
 * mode that provides a kind resolves one shape, so the label stays unique.
 */
export function roleLabel(name: string, kind: string, optionLabel: string): string {
	switch (kind) {
		case 'ai_vectorStore':
			return m.canvas_picker_role_retrieve({ name });
		case 'ai_tool':
			return m.canvas_picker_role_tool({ name });
		default:
			return m.canvas_picker_role_mode({ name, mode: optionLabel });
	}
}

/**
 * The node a search asks for that this server could run as an experiment and does
 * not, so that the picker says so rather than that there is none.
 */
export function switchedOffTrial(definitions: Definition[], query: string): Definition | null {
	if (query.trim().length < 2) return null;
	const off = definitions.filter((definition) => definition.trial && definition.unavailable);
	return searchCatalog(off, query)[0] ?? null;
}

/** The search box's hint for a slot, in the words the canvas has for it and never the port's own name. */
export function kindSearchHint(kind: string): string {
	switch (kind) {
		case 'ai_languageModel':
			return m.canvas_picker_search_models();
		case 'ai_memory':
			return m.canvas_picker_search_memory();
		case 'ai_tool':
			return m.canvas_picker_search_tools();
		default:
			return m.canvas_picker_search_placeholder();
	}
}

/** What the picker prints for an entry: the role a variant plays, or the type's own name. */
export function entryLabel(entry: CatalogEntry): string {
	return entry.variant?.label ?? entry.displayName;
}

/**
 * The node an entry creates: a mode variant's parameters laid over the
 * definition's defaults, so the node arrives in the mode it was chosen for and
 * its ports (the tool output a slot is wired to, the embedding input) resolve
 * from the first draw. A plain entry's node is returned as it is.
 */
export function withVariant(node: Node, entry: CatalogEntry): Node {
	if (!entry.variant) return node;
	return { ...node, parameters: { ...(node.parameters ?? {}), ...structuredClone(entry.variant.parameters) } };
}

/**
 * The trigger a new workflow most often starts with. It leads its group, so
 * the row the picker highlights first on an empty canvas is the one that needs
 * no setup, not whichever trigger sorts first by name (it was Error Trigger).
 */
export const MANUAL_TRIGGER_TYPE = 'kilasflow.manual';

/** The node that can call any service with an API: what to offer when a search finds nothing. */
export const HTTP_REQUEST_TYPE = 'kilasflow.httpRequest';

/** The steps most workflows are made of, most used first: they lead their category. */
const LEADING_TYPES = [
	HTTP_REQUEST_TYPE,
	'kilasflow.if',
	'kilasflow.set',
	'kilasflow.jsCode',
	'kilasflow.merge',
	'kilasflow.agent',
	// What starts a workflow without an app of one's own. By name alone the
	// Webhook came last of some twenty, out of sight.
	'kilasflow.webhook',
	'kilasflow.schedule',
	'kilasflow.chatTrigger',
	'kilasflow.formTrigger',
	// The models most people have a key for; Simple Memory needs no account.
	'kilasflow.lmChatOpenAi',
	'kilasflow.lmChatAnthropic',
	'kilasflow.memoryBuffer'
];

function leads(definition: Definition): number {
	if (definition.type === MANUAL_TRIGGER_TYPE) return LEADING_TYPES.length + 1;
	const place = LEADING_TYPES.indexOf(definition.type);
	return place < 0 ? 0 : LEADING_TYPES.length - place;
}

/**
 * One step of each category a list opens with; the rest follow by name. By
 * name alone it opened on AI, and HTTP Request, IF and Set stood below some
 * sixty rows of chat models and tools. Told by a step and not by the
 * category's name, which is in the reader's language.
 */
const LEADING_CATEGORY_OF = [HTTP_REQUEST_TYPE, 'kilasflow.switch', 'kilasflow.aggregate', 'kilasflow.agent'];

function categoryRanks(entries: Definition[]): Map<string, number> {
	const ranks = new Map<string, number>();
	LEADING_CATEGORY_OF.forEach((type, place) => {
		const category = entries.find((definition) => definition.type === type)?.category;
		if (category !== undefined && !ranks.has(category)) ranks.set(category, place);
	});
	return ranks;
}

/**
 * Whether a node is a part of another step rather than a step: a chat model, a
 * memory or a tool goes into an agent's slot and no item passes through it.
 * Parts have a group of their own, after the steps.
 */
export function isPart(definition: CatalogEntry): boolean {
	// A type offered in the mode that fits a slot is a part in that mode.
	if (definition.variant) return true;
	if ((definition.group ?? []).includes('trigger')) return false;
	const ports = [...(definition.inputs ?? []), ...(definition.outputs ?? [])];
	return (definition.outputs ?? []).length > 0 && !ports.some((port) => port.kind === 'main');
}

/**
 * The entry a search with no result falls back to, or null when the list the
 * picker is showing cannot hold it (triggers only, or an attachment slot).
 */
export function fallbackEntry(entries: CatalogEntry[]): CatalogEntry | null {
	return entries.find((definition) => definition.type === HTTP_REQUEST_TYPE && !definition.variant) ?? null;
}

/**
 * Search results, best match first.
 *
 * A node whose *name* matches is what the user asked for; a node that only
 * shares a word with its category (`form` in Transform) is a footnote. Ranking
 * by where the match landed keeps the answer at the top of the list instead of
 * buried under its own category.
 *
 * A match starts at the start of a word. Matching anywhere inside one made
 * `date` find MySQL ("up-date-s rows") and `if` find Date & Time ("sh-if-ts"),
 * which buried the node that was asked for under nodes that only happen to
 * contain the letters.
 *
 * What a node *does* is searched after what it is called: one node that holds
 * a service's twenty operations is found by any of them, and a query whose
 * words are all there, but not side by side, still finds its node, last.
 */
export function searchCatalog<Entry extends CatalogEntry>(entries: Entry[], query: string): Entry[] {
	const needle = normalise(query);
	if (needle === '') return entries;
	const scored: { definition: Entry; score: number }[] = [];
	for (const definition of entries) {
		const score = matchRank(definition, needle);
		if (score === null) continue;
		// Of two that match alike, the step comes before the part: "http" is the
		// HTTP Request, not the tool an agent calls it with.
		scored.push({ definition, score: score + (isPart(definition) ? 0.5 : 0) });
	}
	scored.sort((left, right) => left.score - right.score);
	return scored.map((entry) => entry.definition);
}

/** Lower is a better match; null means the node is not in the result at all. */
function matchRank(definition: CatalogEntry, needle: string): number | null {
	// A variant's label is its name and its role, so "tool" finds the store
	// offered as one.
	const label = normalise(entryLabel(definition));
	if (label === needle) return -1;
	if (label.startsWith(needle)) return 0;
	if (startsWord(entryLabel(definition), needle)) return 1;
	if (startsWord(definition.type, needle)) return 2;
	if ((definition.codex?.aliases ?? []).some((alias) => startsWord(alias, needle))) return 2;
	if (startsWord(definition.description ?? '', needle)) return 3;
	if (startsWord(definition.category, needle)) return 4;
	// The codex sections name where a node is filed, and they are what a user
	// browsing rather than searching is reading.
	if (categories(definition).some((item) => startsWord(item, needle))) return 5;
	if (operationLabels(definition).some((label) => startsWord(label, needle))) return 6;
	const words = needle.split(' ');
	if (words.length > 1) {
		const said = [entryLabel(definition), definition.type, definition.description ?? '', definition.category, ...(definition.codex?.aliases ?? []), ...categories(definition), ...operationLabels(definition)];
		if (words.every((word) => said.some((text) => startsWord(text, word)))) return 7;
	}
	return null;
}

/** The parameter a node with several operations chooses between them with. */
const OPERATION_PARAMETER = 'operation';

/** The operations a node offers, by the label its own form shows. */
function operationLabels(definition: CatalogEntry): string[] {
	return (definition.parameters ?? []).filter((entry) => entry.key === OPERATION_PARAMETER).flatMap((entry) => (entry.options ?? []).map((option) => option.label ?? ''));
}

/**
 * The alias or the operation a query found a node by, or null when the node's own name already
 * says why it is in the list. The picker prints it on the row: someone who
 * typed "edit fields" and was shown "Set" should be told they are the same
 * node.
 */
export function matchedAlias(definition: CatalogEntry, query: string): string | null {
	const needle = normalise(query);
	if (needle === '' || startsWord(entryLabel(definition), needle)) return null;
	const alias = (definition.codex?.aliases ?? []).find((entry) => startsWord(entry, needle));
	if (alias) return alias;
	// The description is on the row, so an operation is named only when nothing
	// the row already prints says why the node is here.
	if (startsWord(definition.description ?? '', needle) || startsWord(definition.category, needle)) return null;
	return operationLabels(definition).find((label) => startsWord(label, needle)) ?? null;
}

function normalise(text: string): string {
	return text.trim().toLocaleLowerCase().replace(/\s+/g, ' ');
}

const WORD_CHARACTER = /[\p{L}\p{N}]/u;

/**
 * Whether `needle` (already normalised) appears in `text` at the start of a
 * word: at the very start, or right after a character that is not a letter or
 * a digit. A needle of several words matches as a phrase.
 */
function startsWord(text: string, needle: string): boolean {
	const haystack = normalise(text);
	for (let at = haystack.indexOf(needle); at !== -1; at = haystack.indexOf(needle, at + 1)) {
		if (at === 0 || !WORD_CHARACTER.test(haystack[at - 1])) return true;
	}
	return false;
}

function categories(definition: Definition): string[] {
	return [
		...(definition.codex?.categories ?? []),
		...Object.values(definition.codex?.subcategories ?? {}).flatMap((items) => items ?? [])
	];
}
