import { javascriptLanguage } from '@codemirror/lang-javascript';

import * as m from '#lib/paraglide/messages.js';

import { Slashes } from './expression-slashes';

/**
 * The problem with one `{{ … }}` body that is not a JavaScript expression, read
 * by the Lezer parser the code editor already ships, so no second grammar is
 * kept here.
 *
 * The server's parser (internal/expression/parser.go) is the authority, and it
 * reads a subset of JavaScript: no assignment, no loops, and statements only
 * inside a function. A body that subset refuses but JavaScript allows is
 * not flagged here; `workflow validate` names it. The badge is only for a
 * body that is not JavaScript at all, which the server refuses too.
 *
 * The subset also reads four shapes JavaScript does not, and Lezer would call
 * them errors: a member named by a number (`$json.items.0`), an arrow whose
 * body is an object without parentheses (`x => {a: 1, b: 2}`), `++`/`--`
 * between two values (`a ++ b` is `a + +b` there), and a reserved word used as
 * a name (`new => new.id`). A body holding one of them is never flagged, even
 * when it also has a real error, because a badge the server contradicts is
 * worse than none.
 *
 * internal/expression/testdata/syntax.json pins which templates are flagged,
 * and the Go test reads the same file against the server's parser, so a
 * template flagged here is one the server refuses.
 */
export function bodySyntaxError(body: string): string | null {
	const at = syntaxErrorOffset(body);
	if (at === null) return null;
	const rest = body.slice(at).trim().replace(/\s+/g, ' ');
	if (rest === '') return m.canvas_expression_syntax_end();
	const near = rest.length > NEAR_LENGTH ? `${rest.slice(0, NEAR_LENGTH)}…` : rest;
	return m.canvas_expression_syntax({ near });
}

/** How much of the text after an error the message quotes. */
const NEAR_LENGTH = 20;

/**
 * Where a body stops being JavaScript, or null when it parses or must not be
 * flagged. Answers are kept per body text: the canvas recomputes the edited
 * node on every keystroke, and a workflow repeats the same bodies across
 * nodes, so each distinct body is parsed once. The map is dropped whole when
 * it passes its bound; a session typing that many distinct bodies pays one
 * parse each again. A body longer than CACHED_BODY_LENGTH is not kept, so the
 * map's text stays bounded too.
 */
export function syntaxErrorOffset(body: string): number | null {
	const hit = offsets.get(body);
	if (hit !== undefined) return hit;
	const at = uncachedOffset(body);
	if (body.length > CACHED_BODY_LENGTH) return at;
	if (offsets.size >= OFFSETS_BOUND) offsets.clear();
	offsets.set(body, at);
	return at;
}

const offsets = new Map<string, number | null>();
const OFFSETS_BOUND = 2000;
/** The longest body kept, so the map holds at most a few megabytes of text. */
const CACHED_BODY_LENGTH = 4096;

/**
 * What the server's `strings.TrimSpace` drops from a body's ends before it
 * parses it: Go's `unicode.IsSpace`, which differs from JavaScript's `trim`
 * (NEL is space there, U+FEFF is not) and from what Lezer skips (form feed,
 * vertical tab and NEL are not whitespace to it).
 */
const SERVER_SPACE = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/;

function uncachedOffset(body: string): number | null {
	let start = 0;
	while (start < body.length && SERVER_SPACE.test(body[start])) start++;
	// An empty body is the state typing `=` opens a field on; the required-field
	// rule owns it, and a fresh field is not a mistake yet.
	if (start === body.length) return null;
	let end = body.length;
	while (SERVER_SPACE.test(body[end - 1])) end--;
	const trimmed = body.slice(start, end);
	// The server lets an expression end with a `;`.
	const at = firstErrorOffset(trimmed.replace(/(?:\s*;)+$/, ''));
	if (at === null || serverOnlyShape(trimmed) || onlySeparators(trimmed, at)) return null;
	// An error at the end of what the server reads is at the end of the body.
	return trimmed.slice(at).replace(/^[\s;]+$/, '') === '' ? body.length : start + at;
}

/** Whether nothing but `;` and comments is left from `at` on. */
function onlySeparators(body: string, at: number): boolean {
	if (body[at] !== ';') return false;
	const slashes = new Slashes(body);
	for (let index = at; index < body.length; index++) {
		if (/[;\s]/.test(body[index])) continue;
		if (body[index] !== '/') return false;
		index = slashes.skip(index);
		if (index < 0) return false;
	}
	return true;
}

const parser = javascriptLanguage.parser.configure({ top: 'SingleExpression' });

function firstErrorOffset(body: string): number | null {
	let at: number | null = null;
	parser.parse(body).iterate({
		enter(node) {
			if (at !== null) return false;
			if (node.type.isError) at = node.from;
			return undefined;
		}
	});
	return at;
}

// ---- the server's lexer, as far as the four shapes need it ----

type Token = { kind: 'number' | 'string' | 'template' | 'ident' | 'punct'; text: string; at: number };

/** Ordered longest first, as the server's multiCharacterOperators. */
const OPERATORS = ['...', '===', '!==', '?.', '??', '=>', '==', '!=', '<=', '>=', '&&', '||', '**'];
const SINGLE = '+-*/%!<>()[]{}.?:,;=';

/**
 * Words JavaScript reserves that the server reads as plain names. A body that
 * uses one where Lezer expects a value (`$json.list.map(new => new.id)`) is
 * the server's to judge. `true`, `false`, `null` and `this` parse the same on
 * both sides, and only differ as an arrow's parameter.
 */
const RESERVED = new Set(
	'break case catch class const continue debugger default delete do else enum export extends finally for function if import in instanceof let new return super switch throw try typeof var void while with'.split(' ')
);
const LITERAL_WORDS = new Set(['true', 'false', 'null', 'this']);

/** Whether a body holds a shape the server reads and JavaScript does not. */
function serverOnlyShape(body: string): boolean {
	const tokens = lex(body);
	// A body the server cannot even lex is refused there, so Lezer's error stands.
	if (tokens === null) return false;
	for (let index = 0; index < tokens.length; index++) {
		const token = tokens[index];
		const next = tokens[index + 1];
		const previous = tokens[index - 1];
		if (token.kind === 'punct') {
			if (token.text === '=>' && next?.kind === 'punct' && next.text === '{') return true;
			if ((token.text === '.' || token.text === '?.') && next?.kind === 'number') return true;
			if ((token.text === '+' || token.text === '-') && next?.kind === 'punct' && next.text === token.text && next.at === token.at + 1) return true;
			if (token.text === '(' && arrowParameters(tokens, index + 1).some((name) => RESERVED.has(name) || LITERAL_WORDS.has(name))) return true;
		} else if (token.kind === 'ident') {
			const member = previous?.kind === 'punct' && (previous.text === '.' || previous.text === '?.');
			if (member) continue;
			if (RESERVED.has(token.text)) return true;
			if (LITERAL_WORDS.has(token.text) && next?.kind === 'punct' && next.text === '=>') return true;
		}
	}
	return false;
}

/**
 * The names of an arrow's parenthesised parameter list starting at `from`
 * (just past its `(`), or none when it is not one: the server's arrowAhead.
 */
function arrowParameters(tokens: Token[], from: number): string[] {
	const names: string[] = [];
	for (let index = from; index < tokens.length; index++) {
		const token = tokens[index];
		if (token.kind === 'ident') names.push(token.text);
		else if (token.kind === 'punct' && token.text === ',') continue;
		else if (token.kind === 'punct' && token.text === ')') return tokens[index + 1]?.text === '=>' ? names : [];
		else return [];
	}
	return [];
}

/**
 * The server's `maxTemplateNesting`: a `${ … }` placeholder this many template
 * literals deep is still read, one deeper is refused (parser.go).
 */
const MAX_TEMPLATE_NESTING = 32;

/**
 * The server's `lex`, keeping only what the shapes read. A template's
 * placeholders are lexed in place, between the template's own tokens, since
 * the server parses each as a body of its own. Null where the server's lexer
 * fails, or where a placeholder nests deeper than the server reads: either
 * way the server refuses the body. `depth` is how many template literals the
 * source sits in.
 */
function lex(source: string, depth = 0): Token[] | null {
	const tokens: Token[] = [];
	const slashes = new Slashes(source);
	let position = 0;
	while (position < source.length) {
		const char = source[position];
		if (char === '/') {
			const last = slashes.skip(position);
			if (last >= 0) {
				if (!/[/*]/.test(source[position + 1])) tokens.push({ kind: 'string', text: source.slice(position, last + 1), at: position });
				position = last + 1;
				continue;
			}
		}
		if (char === ' ' || char === '\t' || char === '\n' || char === '\r') {
			position++;
		} else if (char >= '0' && char <= '9') {
			const end = numberEnd(source, position);
			tokens.push({ kind: 'number', text: source.slice(position, end), at: position });
			position = end;
		} else if (char === "'" || char === '"') {
			const end = stringEnd(source, position);
			if (end < 0) return null;
			tokens.push({ kind: 'string', text: source.slice(position, end), at: position });
			position = end;
		} else if (char === '`') {
			const end = templateEnd(source, position, tokens, depth);
			if (end < 0) return null;
			position = end;
		} else if (char === '$' || char === '_' || /[A-Za-z]/.test(char) || char.charCodeAt(0) >= 0x80) {
			IDENTIFIER.lastIndex = position;
			const match = IDENTIFIER.exec(source);
			const end = match ? position + match[0].length : position + 1;
			tokens.push({ kind: 'ident', text: source.slice(position, end), at: position });
			position = end;
		} else {
			const operator = OPERATORS.find((candidate) => source.startsWith(candidate, position)) ?? (SINGLE.includes(char) ? char : null);
			if (operator === null) return null;
			tokens.push({ kind: 'punct', text: operator, at: position });
			position += operator.length;
		}
	}
	return tokens;
}

/** The server's isIdentPart: `$`, `_`, a letter or a digit. */
const IDENTIFIER = /[$_\p{L}\p{Nd}]+/uy;

/** The server's lexNumber: digits, an optional fraction (`1.` included) and exponent. */
function numberEnd(source: string, position: number): number {
	let next = position;
	while (/[0-9]/.test(source[next] ?? '')) next++;
	if (source[next] === '.') {
		next++;
		while (/[0-9]/.test(source[next] ?? '')) next++;
	}
	if (source[next] === 'e' || source[next] === 'E') {
		let exponent = next + 1;
		if (source[exponent] === '+' || source[exponent] === '-') exponent++;
		if (/[0-9]/.test(source[exponent] ?? '')) {
			while (/[0-9]/.test(source[exponent] ?? '')) exponent++;
			next = exponent;
		}
	}
	return next;
}

/** Just past a quoted literal's closing quote, or -1 (the server's scanString). */
function stringEnd(source: string, position: number): number {
	const quote = source[position];
	for (let index = position + 1; index < source.length; index++) {
		const char = source[index];
		if (char === '\\') index++;
		else if (char === quote) return index + 1;
		else if (char === '\n') return -1;
	}
	return -1;
}

/**
 * Just past a template literal, lexing each `${ … }` into tokens on the way,
 * or -1 (the server's scanTemplate and scanInterpolation). The template sits
 * `depth` literals deep, so its placeholders are one deeper.
 *
 * Each placeholder's end is found by skipping (interpolationEnd), and its text
 * is then lexed once. Lexing it while finding its end, as well as after, would
 * lex a template nested n deep 2^n times.
 */
function templateEnd(source: string, position: number, tokens: Token[], depth: number): number {
	tokens.push({ kind: 'template', text: '`', at: position });
	for (let index = position + 1; index < source.length; index++) {
		const char = source[index];
		if (char === '\\') {
			index++;
		} else if (char === '`') {
			tokens.push({ kind: 'template', text: '`', at: index });
			return index + 1;
		} else if (char === '$' && source[index + 1] === '{') {
			if (depth + 1 > MAX_TEMPLATE_NESTING) return -1;
			const close = interpolationEnd(source, index + 2, depth + 1);
			if (close < 0) return -1;
			const inner = lex(source.slice(index + 2, close), depth + 1);
			if (inner === null) return -1;
			for (const token of inner) tokens.push({ ...token, at: token.at + index + 2 });
			index = close;
		}
	}
	return -1;
}

/**
 * Where the `${ … }` whose body starts at `position` closes, or -1, without
 * lexing it. The body sits `depth` literals deep; a template inside it that
 * nests past the server's bound ends the skip, so a deep nest costs no more
 * than the bound.
 */
function interpolationEnd(source: string, position: number, depth: number): number {
	let braces = 1;
	const slashes = new Slashes(source, position);
	for (let index = position; index < source.length; index++) {
		const char = source[index];
		if (char === '/') {
			index = Math.max(index, slashes.skip(index));
		} else if (char === '{') {
			braces++;
		} else if (char === '}') {
			braces--;
			if (braces === 0) return index;
		} else if (char === "'" || char === '"') {
			const end = stringEnd(source, index);
			if (end < 0) return -1;
			index = end - 1;
		} else if (char === '`') {
			const end = skipTemplate(source, index, depth);
			if (end < 0) return -1;
			index = end - 1;
		}
	}
	return -1;
}

/** Just past the template literal at `position`, which sits `depth` literals deep, or -1. */
function skipTemplate(source: string, position: number, depth: number): number {
	for (let index = position + 1; index < source.length; index++) {
		const char = source[index];
		if (char === '\\') {
			index++;
		} else if (char === '`') {
			return index + 1;
		} else if (char === '$' && source[index + 1] === '{') {
			if (depth + 1 > MAX_TEMPLATE_NESTING) return -1;
			const close = interpolationEnd(source, index + 2, depth + 1);
			if (close < 0) return -1;
			index = close;
		}
	}
	return -1;
}
