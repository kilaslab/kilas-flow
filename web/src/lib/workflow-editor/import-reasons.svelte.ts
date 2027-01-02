import { currentLocale } from '#lib/i18n/locale.svelte.js';

import { matcher, unquote } from './sentences';

type Table = readonly { pattern: RegExp; indonesian: string }[];

/** Undefined until an editor in Indonesian shows its first import report. */
let table = $state.raw<Table>();
let loading: Promise<void> | undefined;

/** Fetches the table once. One that does not arrive leaves the report in English, and is asked for again. */
export function loadImportReasons(): Promise<void> {
	loading ??= import('./import-reasons.id').then(
		({ IMPORT_REASONS }) => {
			table = IMPORT_REASONS.map(([english, indonesian]) => ({ pattern: matcher(english), indonesian }));
		},
		() => {
			loading = undefined;
		}
	);
	return loading;
}

/**
 * A reason the import gave, in the editor's language. Read it in the markup:
 * it is the importer's English until the table is here, and where the table
 * has no such sentence.
 */
export function importReason(text: string): string {
	if (currentLocale() !== 'id') return text;
	if (!table) {
		void loadImportReasons();
		return text;
	}
	return translate(text, table, 0) ?? text;
}

/** No reason is longer, and none is made of more parts inside parts. */
const LONGEST = 4000;
const DEEPEST = 3;

function translate(text: string, known: Table, depth: number): string | undefined {
	if (text.length > LONGEST || depth > DEEPEST) return undefined;
	for (const { pattern, indonesian } of known) {
		const parts = pattern.exec(text)?.slice(1).map(unquote);
		if (!parts) continue;
		let whole = true;
		const said = indonesian.replace(/\{(\d)([!;|]?)\}/g, (_, index: string, how: string) => {
			const part = parts[Number(index) - 1];
			if (how === '') return part;
			const between = { '!': undefined, ';': '; ', '|': ' or ' }[how];
			const pieces = (between ? part.split(between) : [part]).map((piece) => translate(piece, known, depth + 1));
			whole &&= pieces.every((piece) => piece !== undefined);
			return pieces.join(how === '|' ? ' atau ' : '; ');
		});
		if (whole) return said;
	}
	return undefined;
}
