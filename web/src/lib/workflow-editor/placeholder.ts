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
 */
export type PlaceholderNotes = {
	/** Why the node cannot run, as a sentence. */
	reason: string | null;
	/** What to use instead, as the importer wrote it. */
	hint: string | null;
	/** The KilasFlow node type the importer suggests. */
	suggestedType: string | null;
};

export function placeholderNotes(node: Node): PlaceholderNotes {
	if (node.type !== UNSUPPORTED_TYPE) return { reason: null, hint: null, suggestedType: null };
	const parameters = (node.parameters ?? {}) as Record<string, unknown>;
	const reason = text(parameters.reason);
	return {
		reason: reason === null ? null : asSentence(reason),
		hint: text(parameters.replacement),
		suggestedType: text(parameters.replacementType)
	};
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
	return /[.!?…]$/u.test(capitalised) ? capitalised : `${capitalised}.`;
}
