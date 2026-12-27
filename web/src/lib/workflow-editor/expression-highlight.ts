import { javascriptLanguage } from '@codemirror/lang-javascript';
import { highlightTree, tagHighlighter, tags } from '@lezer/highlight';

import { closingBraces } from './expression-grammar';

/**
 * What a stretch of a template is, as far as its colour goes. `text` is
 * everything outside `{{ }}`, and the operators and punctuation inside.
 */
export type TemplatePart = 'text' | 'brace' | 'data' | 'function' | 'string' | 'literal' | 'keyword';

export interface TemplatePiece {
	part: TemplatePart;
	text: string;
}

/** The longest template that is coloured: past it, a keystroke would wait for its colours. */
export const COLOURED_LENGTH = 10_000;

const parser = javascriptLanguage.parser.configure({ top: 'SingleExpression' });

const highlighter = tagHighlighter([
	{ tag: [tags.variableName, tags.definition(tags.variableName), tags.propertyName, tags.definition(tags.propertyName)], class: 'data' },
	{ tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], class: 'function' },
	{ tag: [tags.string, tags.special(tags.string), tags.regexp], class: 'string' },
	{ tag: [tags.number, tags.bool, tags.null], class: 'literal' },
	{ tag: [tags.keyword, tags.self], class: 'keyword' }
]);

/**
 * A template cut into the pieces the expression box colours. Joined, they are
 * the template again, character for character: the box draws them over its own
 * text, so a piece lost or added would put every colour after it in the wrong
 * place.
 *
 * A `{{ }}` part ends where the server ends it, and one still being typed
 * runs to the end. Its inside is read by the parser the Code editor uses,
 * which carries on past a mistake, so half an expression keeps its colours.
 */
export function templatePieces(template: string): TemplatePiece[] {
	const pieces: TemplatePiece[] = [];
	const add = (part: TemplatePart, text: string) => {
		const last = pieces.at(-1);
		if (text === '') return;
		if (last?.part === part) last.text += text;
		else pieces.push({ part, text });
	};
	if (template.length > COLOURED_LENGTH) {
		add('text', template);
		return pieces;
	}
	let from = 0;
	for (;;) {
		const open = template.indexOf('{{', from);
		if (open < 0) break;
		const close = closingBraces(template, open + 2);
		const end = close < 0 ? template.length : close;
		add('text', template.slice(from, open));
		add('brace', '{{');
		addExpression(template.slice(open + 2, end), add);
		if (close < 0) return pieces;
		add('brace', '}}');
		from = close + 2;
	}
	add('text', template.slice(from));
	return pieces;
}

/** The pieces of what stands between the braces, or of a suggestion that would go there. */
export function expressionPieces(body: string): TemplatePiece[] {
	const pieces: TemplatePiece[] = [];
	addExpression(body, (part, text) => text !== '' && pieces.push({ part, text }));
	return pieces;
}

function addExpression(body: string, add: (part: TemplatePart, text: string) => void): void {
	let at = 0;
	highlightTree(parser.parse(body), highlighter, (from, to, part) => {
		add('text', body.slice(at, from));
		const text = body.slice(from, to);
		// `$('Orders')` is written as a call, and is an earlier step's data.
		add(part === 'function' && text.startsWith('$') ? 'data' : (part as TemplatePart), text);
		at = to;
	});
	add('text', body.slice(at));
}
