import type { Definition, Port } from '#lib/api/generated/models/index.js';

import { currentLocale } from './locale.svelte.js';
import indonesian from './node-copy/id.json';

/**
 * The words of the node catalogue, in the reader's language.
 *
 * The server writes every node's name, labels and help in English, one text
 * for every reader and for the API. The message catalogs translate only the
 * editor around them, so an Indonesian reader met "Only run when" and "Retry on
 * Fail" in the middle of an Indonesian panel. This holds the translations of
 * those texts, keyed by the English one as gettext does.
 *
 * A node's own name is the exception: Set, If and Merge are what tutorials and
 * other people's workflows call them, and a translated name reads as a different
 * node. The name stays, the description explains it, and the translation is a
 * word the search knows it by.
 *
 * `nodes` applies to the types named in `types` and nowhere else: "Path" is a
 * name to recognise a webhook by there and a file's place elsewhere. `shared`
 * applies to every type: categories, the settings all nodes have, and the
 * fields the server adds to a pack. A text nobody translated, a pack's own
 * included, reads as it was written.
 *
 * `words` is what the search finds a type by besides: the everyday words of
 * somebody who does not know the node's name ("tabel", "simpan").
 *
 * nodes/node_copy_test.go holds the file to the registry: every text of every
 * listed type is in it, and nothing in it is a text the registry no longer has.
 */
export type NodeCopy = { shared: Record<string, string>; types: string[]; nodes: Record<string, string>; words: Partial<Record<string, string[]>> };

const COPY: Partial<Record<string, NodeCopy>> = { id: indonesian };

/** The keys of a definition that hold words for a reader. */
const TEXT_KEYS = new Set([
	'displayName',
	'description',
	'label',
	'placeholder',
	'hint',
	'multipleValueButtonText',
	'valuesLabel',
	'patternHint'
]);

/** Subtrees that hold stored values, whose strings must not move. */
const VALUE_KEYS = new Set(['default', 'value', 'displayOptions']);

type Translate = (text: string) => string;

function translated(copy: NodeCopy, type: string): Translate {
	const own = copy.types.includes(type) ? copy.nodes : {};
	return (text) => own[text] ?? copy.shared[text] ?? text;
}

function walk<T>(node: T, translate: Translate): T {
	if (Array.isArray(node)) return node.map((entry) => walk(entry, translate)) as T;
	if (node === null || typeof node !== 'object') return node;
	return Object.fromEntries(
		Object.entries(node).map(([key, value]) => {
			if (VALUE_KEYS.has(key)) return [key, value];
			if (typeof value === 'string') return [key, TEXT_KEYS.has(key) ? translate(value) : value];
			return [key, walk(value, translate)];
		})
	) as T;
}

/**
 * The definitions with their words in `locale`. A node keeps its name, and the
 * translated one joins its aliases, so searching "Jadwal" finds Schedule.
 */
export function localizeDefinitions(definitions: Definition[], locale: string = currentLocale()): Definition[] {
	const copy = COPY[locale];
	if (!copy) return definitions;
	return definitions.map((definition) => {
		const translate = translated(copy, definition.type);
		const name = translate(definition.displayName);
		// The word for the node first, so that the row says that one.
		const words = [...new Set([...(name === definition.displayName ? [] : [name]), ...(copy.words[definition.type] ?? [])])];
		return {
			...definition,
			description: definition.description && translate(definition.description),
			category: translate(definition.category),
			inputs: walk(definition.inputs, translate),
			outputs: walk(definition.outputs, translate),
			parameters: walk(definition.parameters, translate),
			sharedSettings: walk(definition.sharedSettings, translate),
			...(words.length === 0 ? {} : { codex: { ...definition.codex, aliases: [...(definition.codex?.aliases ?? []), ...words] } })
		};
	});
}

/** Whether the catalogue has words of its own in `locale`. */
export function hasNodeCopy(locale: string = currentLocale()): boolean {
	return COPY[locale] !== undefined;
}

/** Ports the canvas names itself (ports.ts) or the engine names in code. */
const PORT_WORDS: Partial<Record<string, Record<string, string>>> = {
	id: { true: 'ya', false: 'tidak', Success: 'Berhasil', Fallback: 'Cadangan', Other: 'Lainnya' }
};
const NUMBERED_PORT_WORDS: Partial<Record<string, Record<string, string>>> = {
	id: { Rule: 'Aturan', Input: 'Input', Category: 'Kategori' }
};

/** "vectorStore" as a label: "Vector store". */
function sentence(name: string): string {
	const words = name.replace(/([a-z])([A-Z])/g, (_, end: string, start: string) => `${end} ${start.toLowerCase()}`);
	return words.charAt(0).toUpperCase() + words.slice(1);
}

/**
 * What a port is labelled with. A port named by the person who built the
 * workflow (a Switch rule's output) is not a word to translate, so only the
 * names listed above and the numbered ones ("Rule 2") move.
 */
export function portWords(port: Port, locale: string = currentLocale()): string {
	const label = port.displayName || (port.kind && port.kind !== 'main' ? sentence(port.name) : port.name);
	const numbered = /^(\w+) (\d+)$/.exec(label);
	const word = numbered && NUMBERED_PORT_WORDS[locale]?.[numbered[1]];
	if (word) return `${word} ${numbered[2]}`;
	return PORT_WORDS[locale]?.[label] ?? label;
}
