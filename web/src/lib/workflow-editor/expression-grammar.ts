import type { ExpressionGrammar } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { decodeEscapes, hasPlaceholder } from './expression-escapes';
import { Slashes } from './expression-slashes';
import { bodySyntaxError } from './expression-syntax';

/**
 * The expression surface the server accepts, fetched rather than duplicated.
 *
 * The editor used to hardcode its own root list and its own error message, so a
 * root added in Go was rejected in the editor until somebody remembered to edit
 * one particular component. Anything cached here comes from
 * `GET /api/v1/expression-grammar`, which is generated from the same Go
 * allowlist the evaluator uses.
 */
let grammar: ExpressionGrammar | null = null;

/** Records the grammar the server reported. */
export function setExpressionGrammar(next: ExpressionGrammar | undefined): void {
	grammar = next ?? null;
}

/**
 * Validates the roots used in a template.
 *
 * Returns null while the grammar has not loaded. Guessing with a stale local
 * list is what this replaces, so saying nothing is better than saying something
 * wrong — and the server is the authority either way.
 */
export function unknownExpressionRoot(text: string): string | null {
	const roots = expressionRoots();
	if (roots.length === 0) return null;
	const used = [...text.matchAll(/\{\{\s*(\$[A-Za-z0-9_]*\(?)/g)].map((match) => match[1]);
	for (const root of used) {
		// `$('Node')` is spelled `$(` in the allowlist, because it takes a
		// quoted argument rather than being a plain name.
		if (roots.includes(root)) continue;
		// `$if(…)` is a function rather than something to read.
		if (root.endsWith('(') && [...roots, ...expressionFunctions()].includes(root.slice(0, -1))) continue;
		return root;
	}
	return null;
}

/** The roots to name in a hint, in the order the server listed them. */
export function expressionRoots(): string[] {
	return grammar?.roots ?? [];
}

/** The function names to name in a hint, in the order the server listed them. */
export function expressionFunctions(): string[] {
	return grammar?.functions ?? [];
}

/**
 * Best-effort expression check beyond the root allowlist: brace balance plus
 * unknown roots (delegated) plus names the served function list does not carry.
 *
 * The served list is whatever the engine's own allowlist reports, and it now
 * carries method names (`toUpperCase`), namespace members (`JSON.stringify`,
 * `Object.keys`, `Math.round`, `DateTime.now`) and the Luxon-style methods on a
 * DateTime (`toFormat`, `plus`) — the engine evaluates all of them, so the
 * check must never name them as missing. It flags only what the list does not
 * carry, which is how `require('fs')` and a misspelled method are caught. The
 * server remains the authority: this never claims a value, only flags shapes
 * the server will reject.
 */
export function validateExpressionShape(text: string): string | null {
	if (!text.includes('{{')) return m.canvas_expression_literal();
	if (unterminatedExpression(text) || strayClosingBraces(text)) return m.canvas_expression_unbalanced();
	const syntax = expressionSyntaxError(text);
	if (syntax) return syntax;
	const unknown = unknownExpressionRoot(text);
	if (unknown) {
		const roots = expressionRoots();
		return roots.length > 0
			? m.canvas_expression_unknown_root({ name: unknown, roots: roots.join(', ') })
			: m.canvas_expression_unknown_root_bare({ name: unknown });
	}
	const functions = expressionFunctions();
	if (functions.length > 0) {
		for (const body of expressionBodies(text)) {
			const code = codeOf(body);
			for (const [, name] of code.matchAll(/(?<!\.\.)\.([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
				if (!functions.includes(name)) return m.canvas_expression_unknown_function({ name });
			}
			for (const [, , name] of code.matchAll(/(^|\.\.\.|[^\w$.)])([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
				if (KEYWORDS.has(name) || functions.includes(name)) continue;
				// A name of the expression's own, a parameter or a constant, is read
				// somewhere without being called.
				if (new RegExp(`(^|[^\\w$.])${name}(?![\\w$]|\\s*\\()`).test(code)) continue;
				return m.canvas_expression_unknown_function({ name });
			}
		}
	}
	return null;
}

/** Words that a parenthesis can follow without a call. */
const KEYWORDS = new Set('if else for while function return typeof new const let var'.split(' '));

/**
 * A body without the text in it: strings, regular expressions and comments are
 * blanked, and only the `${ }` placeholders of a template are kept.
 */
function codeOf(body: string): string {
	let code = '';
	const slashes = new Slashes(body);
	for (let index = 0; index < body.length; index++) {
		const char = body[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(body, index);
			if (end < 0) return code;
			code += "''";
			if (char === '`') for (const [start, close] of placeholders(body, index, end)) code += ` ${codeOf(body.slice(start, close))} `;
			index = end;
			continue;
		}
		const skipped = char === '/' ? slashes.skip(index) : -1;
		if (skipped >= 0) {
			code += ' ';
			index = skipped;
			continue;
		}
		code += char;
	}
	return code;
}

/**
 * The node names a template reads through `$('Name')`, `$items('Name')` and
 * `$node['Name']`, in any quote style, inside its `{{ }}` parts only.
 *
 * The scan follows the evaluator's own reading rather than a pattern over the
 * raw text: a `{{ }}` part ends where the server's `closingBraces` says it
 * does (a `}}` inside a string or an object does not end it), a `$('X')`
 * written inside a string literal is text, not a reference, and a quoted name
 * is decoded with the server's escapes, so `'Café'` reads as `Café`. A
 * name built at run time, such as `$('Row ' + n)` or a template with `${…}`,
 * is not a literal and is left alone.
 */
export function referencedNodeNames(text: string): string[] {
	const names: string[] = [];
	for (const body of expressionBodies(text)) collectReferences(body, names);
	return names;
}

/**
 * The first syntax error in a template's `{{ }}` parts, as a message, or null.
 * See expression-syntax.ts for what is flagged and what is left to the server.
 */
export function expressionSyntaxError(text: string): string | null {
	for (const body of expressionBodies(text)) {
		const problem = bodySyntaxError(body);
		if (problem) return problem;
	}
	return null;
}

/**
 * Whether a template opens a `{{` that never closes, read as the server reads
 * it: a `}}` inside a string or an object does not close it, so
 * `{{ JSON.parse('{"a":{"b":1}}') }}` is closed while `{{ $json.x` is not.
 * Counting braces called the first one unbalanced.
 */
export function unterminatedExpression(text: string): boolean {
	let from = 0;
	for (;;) {
		const open = text.indexOf('{{', from);
		if (open < 0) return false;
		const close = closingBraces(text, open + 2);
		if (close < 0) return true;
		from = close + 2;
	}
}

/**
 * Whether an extra `}}` stands outside every expression of a template that has
 * one: `{{ $json.tier }} }}` runs, and compares with "gold }}". Braces that
 * close a JSON text around the expressions are its own.
 */
export function strayClosingBraces(text: string): boolean {
	let outside = '';
	let from = 0;
	for (;;) {
		const open = text.indexOf('{{', from);
		if (open < 0) break;
		const close = closingBraces(text, open + 2);
		if (close < 0) return false;
		outside += `${text.slice(from, open)} `;
		from = close + 2;
	}
	outside += text.slice(from);
	return from > 0 && outside.includes('}}') && outside.split('}').length > outside.split('{').length + 1;
}

/** The text of each `{{ }}` part, ended where the evaluator ends it. */
export function expressionBodies(text: string): string[] {
	const bodies: string[] = [];
	let from = 0;
	for (;;) {
		const open = text.indexOf('{{', from);
		if (open < 0) return bodies;
		const close = closingBraces(text, open + 2);
		if (close < 0) return bodies;
		bodies.push(text.slice(open + 2, close));
		from = close + 2;
	}
}

/** Port of the server's `closingBraces`: the index of the `}}` that ends a body. */
export function closingBraces(text: string, start: number): number {
	let depth = 0;
	const slashes = new Slashes(text, start);
	for (let index = start; index < text.length; index++) {
		const char = text[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(text, index);
			if (end < 0) return -1;
			index = end;
		} else if (char === '/') {
			index = Math.max(index, slashes.skip(index));
		} else if (char === '{') {
			depth++;
		} else if (char === '}') {
			if (depth === 0) {
				if (text[index + 1] === '}') return index;
				continue;
			}
			depth--;
		}
	}
	return -1;
}

/** Port of the server's `skipLiteral`: the index of a literal's closing quote. */
function skipLiteral(text: string, start: number): number {
	const quote = text[start];
	for (let index = start + 1; index < text.length; index++) {
		const char = text[index];
		if (char === '\\') {
			index++;
		} else if (char === quote) {
			return index;
		} else if (quote === '`' && char === '$' && text[index + 1] === '{') {
			const end = skipInterpolation(text, index + 1);
			if (end < 0) return -1;
			index = end;
		}
	}
	return -1;
}

function skipInterpolation(text: string, open: number): number {
	let depth = 0;
	const slashes = new Slashes(text, open + 1);
	for (let index = open; index < text.length; index++) {
		const char = text[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(text, index);
			if (end < 0) return -1;
			index = end;
		} else if (char === '/') {
			index = Math.max(index, slashes.skip(index));
		} else if (char === '{') {
			depth++;
		} else if (char === '}') {
			depth--;
			if (depth === 0) return index;
		}
	}
	return -1;
}

const REFERENCE_CALL = /\$(?:items)?\s*\(\s*/y;
const REFERENCE_INDEX = /\$node\s*(?:\?\.\s*)?\[\s*/y;
const REFERENCE_MEMBER = /\$node\s*\??\.\s*([$_\p{L}\p{Nd}]+)/uy;
const ARROW_SINGLE = /\$node\s*=>/y;
const ARROW_LIST = /\(\s*((?:[$_\p{L}\p{Nd}]+\s*,\s*)*[$_\p{L}\p{Nd}]+)\s*\)\s*=>/uy;

/**
 * Adds every literal node name one body reads, skipping text inside strings
 * but reading the `${ }` placeholders of a template, as the server walks them.
 *
 * `$node` read through `$node['Name']` or `$node.Name` is a node only where no
 * enclosing arrow names its parameter `$node`: in
 * `$input.all().map($node => $node.json.a)` it is the item the arrow was
 * given, as in the server's nameWalker. `$('Name')` and `$items('Name')` are
 * node reads whatever is bound, as there.
 */
function collectReferences(body: string, names: string[], shadowedOutside = false): void {
	// Where `$node` is an arrow's parameter: [start, end) of each such body.
	const shadows: [number, number][] = [];
	const shadowed = (at: number) => shadowedOutside || shadows.some(([start, end]) => at >= start && at < end);
	const slashes = new Slashes(body);
	for (let index = 0; index < body.length; index++) {
		const char = body[index];
		if (char === '/') {
			index = Math.max(index, slashes.skip(index));
			continue;
		}
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(body, index);
			if (end < 0) return;
			if (char === '`') {
				for (const [start, close] of placeholders(body, index, end)) collectReferences(body.slice(start, close), names, shadowed(start));
			}
			index = end;
			continue;
		}
		if (char === '(') {
			ARROW_LIST.lastIndex = index;
			const list = ARROW_LIST.exec(body);
			if (list && list[1].split(',').some((name) => name.trim() === '$node')) shadows.push([ARROW_LIST.lastIndex, arrowBodyEnd(body, ARROW_LIST.lastIndex)]);
			continue;
		}
		if (char !== '$' || !startsName(body, index)) continue;
		ARROW_SINGLE.lastIndex = index;
		if (ARROW_SINGLE.test(body)) {
			shadows.push([ARROW_SINGLE.lastIndex, arrowBodyEnd(body, ARROW_SINGLE.lastIndex)]);
			index = ARROW_SINGLE.lastIndex - 1;
			continue;
		}
		const nodeRoot = !shadowed(index);
		REFERENCE_MEMBER.lastIndex = index;
		const member = nodeRoot ? REFERENCE_MEMBER.exec(body) : null;
		if (member) {
			names.push(member[1]);
			index = REFERENCE_MEMBER.lastIndex - 1;
			continue;
		}
		for (const [form, after] of [
			[REFERENCE_CALL, /\s*[),]/y],
			[REFERENCE_INDEX, /\s*\]/y]
		] as const) {
			form.lastIndex = index;
			if (!form.test(body)) continue;
			const quoteAt = form.lastIndex;
			if (!["'", '"', '`'].includes(body[quoteAt])) break;
			const close = skipLiteral(body, quoteAt);
			if (close < 0) return;
			after.lastIndex = close + 1;
			const raw = body.slice(quoteAt + 1, close);
			const dynamic = body[quoteAt] === '`' && hasPlaceholder(raw);
			if (!dynamic && (form === REFERENCE_CALL || nodeRoot) && after.test(body)) {
				const name = decodeEscapes(raw);
				if (name !== null) names.push(name);
			}
			index = close;
			break;
		}
	}
}

/**
 * Whether the `$` at `index` starts a name of its own, rather than continuing
 * one (`a$`) or naming a member (`x.$`, `x?.$`). A spread's `...` is not a
 * member access: `...$('A')` reads node A.
 */
function startsName(body: string, index: number): boolean {
	const previous = body[index - 1] ?? '';
	if (/[\w$]/.test(previous)) return false;
	if (previous !== '.') return true;
	return body.startsWith('...', index - 3) && body[index - 4] !== '.';
}

/** The [start, end) of each `${ }` placeholder of the template literal at [open, close]. */
function placeholders(body: string, open: number, close: number): [number, number][] {
	const found: [number, number][] = [];
	for (let index = open + 1; index < close; index++) {
		if (body[index] === '\\') {
			index++;
		} else if (body[index] === '$' && body[index + 1] === '{') {
			const end = skipInterpolation(body, index + 1);
			if (end < 0) return found;
			found.push([index + 2, end]);
			index = end;
		}
	}
	return found;
}

/**
 * Where an arrow's body that starts at `start` ends: the first `,`, `)`, `]`
 * or `}` outside its own brackets, or a `:` that closes a `?` outside them,
 * as an assignment expression ends.
 */
function arrowBodyEnd(body: string, start: number): number {
	let depth = 0;
	let conditionals = 0;
	const slashes = new Slashes(body, start);
	for (let index = start; index < body.length; index++) {
		const char = body[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(body, index);
			if (end < 0) return body.length;
			index = end;
		} else if (char === '/') {
			index = Math.max(index, slashes.skip(index));
		} else if (char === '(' || char === '[' || char === '{') {
			depth++;
		} else if (char === ')' || char === ']' || char === '}') {
			if (depth === 0) return index;
			depth--;
		} else if (depth === 0 && char === ',') {
			return index;
		} else if (depth === 0 && char === '?') {
			// `?.` and `??` are the server's operators, not a conditional.
			if (body[index + 1] === '.' || body[index + 1] === '?') index++;
			else conditionals++;
		} else if (depth === 0 && char === ':') {
			if (conditionals === 0) return index;
			conditionals--;
		}
	}
	return body.length;
}

/**
 * The first node a template reads that the workflow does not have, or null.
 *
 * Only a name missing from the whole workflow is flagged. A node that exists
 * but runs on another branch, or feeds an agent this node is a tool of, can
 * still have output when this node runs, so whether it ran is the server's to
 * say. An empty list means the names are not known here, and says nothing.
 */
export function unknownNodeReference(text: string, workflowNodeNames: readonly string[]): string | null {
	if (workflowNodeNames.length === 0) return null;
	const known = new Set(workflowNodeNames);
	for (const name of referencedNodeNames(text)) {
		if (!known.has(name)) return name;
	}
	return null;
}
