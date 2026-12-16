import type { ExpressionGrammar } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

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
		if (root.endsWith('(') && roots.includes(root.slice(0, -1))) continue;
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
	const opens = (text.match(/\{\{/g) ?? []).length;
	const closes = (text.match(/\}\}/g) ?? []).length;
	if (opens === 0) return m.canvas_expression_literal();
	if (opens !== closes) return m.canvas_expression_unbalanced();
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
		for (const match of text.matchAll(/\.([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
			const name = match[1];
			if (!functions.includes(name)) {
				return m.canvas_expression_unknown_function({ name });
			}
		}
		for (const match of text.matchAll(/(^|[^\w$.)])([A-Za-z_][A-Za-z0-9_]*)\s*\(/g)) {
			const name = match[2];
			if (name === 'if' || name === 'for' || name === 'while' || name === 'function') continue;
			if (!functions.includes(name)) {
				return m.canvas_expression_unknown_function({ name });
			}
		}
	}
	return null;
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
function closingBraces(text: string, start: number): number {
	let depth = 0;
	for (let index = start; index < text.length; index++) {
		const char = text[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(text, index);
			if (end < 0) return -1;
			index = end;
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
	for (let index = open; index < text.length; index++) {
		const char = text[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(text, index);
			if (end < 0) return -1;
			index = end;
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
	for (let index = 0; index < body.length; index++) {
		const char = body[index];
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
		if (char !== '$' || /[\w$.]/.test(body[index - 1] ?? '')) continue;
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
			const dynamic = body[quoteAt] === '`' && raw.includes('${');
			if (!dynamic && (form === REFERENCE_CALL || nodeRoot) && after.test(body)) {
				const name = decodeEscapes(raw);
				if (name !== null) names.push(name);
			}
			index = close;
			break;
		}
	}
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
	for (let index = start; index < body.length; index++) {
		const char = body[index];
		if (char === "'" || char === '"' || char === '`') {
			const end = skipLiteral(body, index);
			if (end < 0) return body.length;
			index = end;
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
 * Decodes a literal's escapes the way the server's `scanEscape` does, or null
 * when one is malformed (the server rejects the template, so the shape is the
 * problem to report, not the name).
 */
function decodeEscapes(raw: string): string | null {
	let decoded = '';
	for (let index = 0; index < raw.length; index++) {
		const char = raw[index];
		if (char !== '\\') {
			decoded += char;
			continue;
		}
		const escape = raw[index + 1];
		if (escape === undefined) return null;
		const simple: Record<string, string> = { n: '\n', t: '\t', r: '\r', b: '\b', f: '\f', v: '\v', '0': '\0' };
		if (escape in simple) {
			decoded += simple[escape];
			index += 1;
		} else if (escape === 'u' && raw[index + 2] === '{') {
			const end = raw.indexOf('}', index + 3);
			const code = end < 0 ? NaN : parseHex(raw.slice(index + 3, end));
			if (Number.isNaN(code) || code > 0x10ffff) return null;
			decoded += String.fromCodePoint(code);
			index = end;
		} else if (escape === 'u' || escape === 'x') {
			const width = escape === 'u' ? 4 : 2;
			const code = parseHex(raw.slice(index + 2, index + 2 + width));
			if (Number.isNaN(code) || index + 2 + width > raw.length) return null;
			decoded += String.fromCodePoint(code);
			index += 1 + width;
		} else {
			const codePoint = raw.codePointAt(index + 1)!;
			const piece = String.fromCodePoint(codePoint);
			decoded += piece;
			index += piece.length;
		}
	}
	return decoded;
}

function parseHex(digits: string): number {
	return /^[0-9a-fA-F]+$/.test(digits) ? parseInt(digits, 16) : NaN;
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
