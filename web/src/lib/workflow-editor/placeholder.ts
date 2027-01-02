import type { Definition, Node } from '#lib/api/generated/models/index.js';

import { catalogEntries, UNSUPPORTED_TYPE, type CatalogEntry } from './catalog';

/**
 * What the importer said about an unsupported placeholder, read from the
 * parameters it stored beside the capsule (internal/interop/n8n placeholderFor):
 * why the node cannot run, and what to use instead from the importer's
 * replacement table. The editor reads them instead of keeping a table of its
 * own, so the panel and the import report cannot disagree.
 *
 * A placeholder imported before the importer stored these has none of them,
 * and every field here is then null: the panel falls back to what the capsule
 * alone can say.
 *
 * The reason and the hint are a snapshot: the importer's English words on the
 * day the workflow was imported. A later release may say it differently,
 * suggest another node or import the node outright, and the placeholder keeps
 * what it was told until the workflow is imported again. The suggested type is
 * the stable part, and is always resolved against the catalogue the editor
 * has now (`suggestedReplacement`), so a type that has since gone is simply
 * not offered. The editor says them in its own language where it has the sentence
 * (importReason).
 */
export type PlaceholderNotes = {
	/** Why the node cannot run, as a sentence. */
	reason: string | null;
	/** What to use instead, as the importer wrote it. */
	hint: string | null;
	/** The KilasFlow node type the importer suggests. */
	suggestedType: string | null;
	/**
	 * The parameters the importer says a replacement should start with so it
	 * plays the role the n8n node played: a vector store's mode, which decides
	 * whether it is a step, an agent's tool or the store a Vector Store Tool
	 * queries. Null when it gave none.
	 */
	parameters: Record<string, unknown> | null;
};

const NO_NOTES: PlaceholderNotes = { reason: null, hint: null, suggestedType: null, parameters: null };

export function placeholderNotes(node: Node): PlaceholderNotes {
	if (node.type !== UNSUPPORTED_TYPE) return NO_NOTES;
	const parameters = (node.parameters ?? {}) as Record<string, unknown>;
	const reason = text(parameters.reason);
	const stored = parameters.replacementParameters;
	return {
		reason: reason === null ? null : asSentence(reason),
		hint: text(parameters.replacement),
		suggestedType: text(parameters.replacementType),
		parameters: stored && typeof stored === 'object' && !Array.isArray(stored) && Object.keys(stored).length > 0 ? (stored as Record<string, unknown>) : null
	};
}

/**
 * The stored replacement parameters a node of `definition` can take: each one
 * the definition declares, and for a choice only a value among its options.
 * They apply to whichever node replaces the placeholder, not only the
 * suggested one: every vector store spells its modes the same way, so picking
 * Pinecone instead of the suggested Qdrant keeps the role too. A key or value
 * the picked node does not know is left out rather than written as a setting
 * it would refuse.
 */
export function replacementParametersFor(node: Node, definition: Definition): Record<string, unknown> {
	const { parameters } = placeholderNotes(node);
	if (!parameters) return {};
	const accepted: Record<string, unknown> = {};
	for (const [key, value] of Object.entries(parameters)) {
		const property = (definition.parameters ?? []).find((candidate) => candidate.key === key);
		if (!property) continue;
		if ((property.kind === 'options' || property.kind === 'multiOptions') && !(property.options ?? []).some((option) => option.value === value)) continue;
		accepted[key] = structuredClone(value);
	}
	return accepted;
}

/**
 * The picker entry for the node the importer suggests in this placeholder's
 * place, or null when it suggests none or this editor does not offer that
 * type (an embed can be given a narrower catalogue than the server's). The
 * entry is the one the picker itself lists: the latest version, never an
 * import-only or unavailable type, and never a mode variant.
 */
export function suggestedReplacement(node: Node, definitions: Definition[]): CatalogEntry | null {
	const { suggestedType } = placeholderNotes(node);
	if (!suggestedType) return null;
	return catalogEntries(definitions).find((entry) => entry.type === suggestedType && !entry.variant) ?? null;
}

function text(value: unknown): string | null {
	if (typeof value !== 'string') return null;
	const trimmed = value.trim();
	return trimmed === '' ? null : trimmed;
}

/**
 * The importer's reasons are written for its report, where a mapped node's
 * refusal reads as a clause ("this Slack node is version 1, …"). Shown on its
 * own it is a sentence: a capital first letter and a full stop. Nothing else
 * is changed, so the text still matches the report word for word.
 */
export function asSentence(reason: string): string {
	const first = reason.charAt(0);
	const capitalised = first.toLocaleUpperCase() + reason.slice(1);
	return ENDS_A_SENTENCE.test(capitalised) ? capitalised : `${capitalised}.`;
}

/**
 * A full stop, question mark or ellipsis, then any closing quotes and
 * brackets: `said "stop."` and `(see the guide.)` are finished, while a reason
 * that ends on a quoted name (`operation "upsert"`) or a node type in brackets
 * (`(kilasflow.set)`) still needs its full stop after them.
 */
const ENDS_A_SENTENCE = /[.!?…]["'”’»)\]]*$/u;
