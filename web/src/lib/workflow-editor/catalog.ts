import type { Definition } from '#lib/api/generated/models/index.js';

/**
 * Node types the registry carries only so an import stays visible.
 *
 * `kilasflow.unsupported` is the placeholder an unmappable imported node
 * becomes and `kilasflow.foreignCode` holds an imported Python Code node. Both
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
 * The picker's catalogue: what can be added to a canvas, once each.
 *
 * The registry is versioned — MySQL is registered at v1 and v2, and the import
 * placeholder at four arities — and a picker entry per version shows the same
 * node four times with no way to tell them apart. An existing node keeps its
 * older version; only what is *offered* is collapsed, which is what n8n does.
 */
export function catalogEntries(definitions: Definition[], filter: CatalogFilter = {}): Definition[] {
	const latest = new Map<string, Definition>();
	for (const definition of definitions) {
		if (IMPORT_ONLY_TYPES[definition.type]) continue;
		if (definition.unavailable) continue;
		if (filter.triggersOnly && !(definition.group ?? []).includes('trigger')) continue;
		// Behaviour comes from the group and the ports, never from the display
		// category: a node filed somewhere unexpected is still a trigger if it
		// starts workflows.
		if (filter.acceptsMain && !filter.providesKind && !(definition.inputs ?? []).some((port) => port.kind === 'main')) continue;
		if (filter.providesKind && !(definition.outputs ?? []).some((port) => port.kind === filter.providesKind)) continue;
		if (filter.acceptsKind && !(definition.inputs ?? []).some((port) => port.kind === filter.acceptsKind)) continue;
		const current = latest.get(definition.type);
		if (!current || definition.version > current.version) latest.set(definition.type, definition);
	}
	return [...latest.values()].sort(
		(left, right) => left.category.localeCompare(right.category) || leads(right) - leads(left) || left.displayName.localeCompare(right.displayName)
	);
}

/**
 * The trigger a new workflow most often starts with. It leads its group, so
 * the row the picker highlights first on an empty canvas is the one that needs
 * no setup, not whichever trigger sorts first by name (it was Error Trigger).
 */
export const MANUAL_TRIGGER_TYPE = 'kilasflow.manual';

function leads(definition: Definition): number {
	return definition.type === MANUAL_TRIGGER_TYPE ? 1 : 0;
}

/** The node that can call any service with an API: what to offer when a search finds nothing. */
export const HTTP_REQUEST_TYPE = 'kilasflow.httpRequest';

/**
 * The entry a search with no result falls back to, or null when the list the
 * picker is showing cannot hold it (triggers only, or an attachment slot).
 */
export function fallbackEntry(entries: Definition[]): Definition | null {
	return entries.find((definition) => definition.type === HTTP_REQUEST_TYPE) ?? null;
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
 */
export function searchCatalog(entries: Definition[], query: string): Definition[] {
	const needle = normalise(query);
	if (needle === '') return entries;
	const scored: { definition: Definition; score: number }[] = [];
	for (const definition of entries) {
		const score = matchRank(definition, needle);
		if (score === null) continue;
		scored.push({ definition, score });
	}
	scored.sort((left, right) => left.score - right.score);
	return scored.map((entry) => entry.definition);
}

/** Lower is a better match; null means the node is not in the result at all. */
function matchRank(definition: Definition, needle: string): number | null {
	if (normalise(definition.displayName).startsWith(needle)) return 0;
	if (startsWord(definition.displayName, needle)) return 1;
	if (startsWord(definition.type, needle)) return 2;
	if ((definition.codex?.aliases ?? []).some((alias) => startsWord(alias, needle))) return 2;
	if (startsWord(definition.description ?? '', needle)) return 3;
	if (startsWord(definition.category, needle)) return 4;
	// The codex sections name where a node is filed, and they are what a user
	// browsing rather than searching is reading.
	if (categories(definition).some((item) => startsWord(item, needle))) return 5;
	return null;
}

/**
 * The alias a query found a node by, or null when the node's own name already
 * says why it is in the list. The picker prints it on the row: someone who
 * typed "edit fields" and was shown "Set" should be told they are the same
 * node.
 */
export function matchedAlias(definition: Definition, query: string): string | null {
	const needle = normalise(query);
	if (needle === '' || startsWord(definition.displayName, needle)) return null;
	return (definition.codex?.aliases ?? []).find((alias) => startsWord(alias, needle)) ?? null;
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
