/**
 * Fixed and expression parameter values.
 *
 * A parameter is fixed unless it carries the explicit marker
 * `{"mode":"expression","value":"…"}`. Requiring the marker is what lets a
 * fixed string containing `{{ }}` stay data — the server applies exactly the
 * same rule, so what the editor shows and what the engine evaluates cannot
 * drift apart.
 */

export type ParameterMode = 'fixed' | 'expression';

export type ExpressionValue = { mode: 'expression'; value: string };

export function isExpression(value: unknown): value is ExpressionValue {
	if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
	const object = value as Record<string, unknown>;
	return object.mode === 'expression' && typeof object.value === 'string';
}

/**
 * A value inside a row as the editor's own kind of expression. An n8n import
 * keeps one there as n8n writes it, text that starts with `=`, and the nodes
 * read both.
 */
export function readMarked(value: unknown): unknown {
	return typeof value === 'string' && value.startsWith('=') && value.includes('{{') ? { mode: 'expression', value: value.slice(1) } : value;
}

export function parameterMode(value: unknown): ParameterMode {
	return isExpression(value) ? 'expression' : 'fixed';
}

export function expressionTemplate(value: unknown): string {
	return isExpression(value) ? value.value : '';
}

/** Converts a fixed value into an expression, keeping what the user typed. */
export function asExpression(value: unknown): ExpressionValue {
	if (isExpression(value)) return value;
	return { mode: 'expression', value: fixedText(value) };
}

/** A fixed value as text. A list or an object is its JSON, never "[object Object]". */
function fixedText(value: unknown): string {
	if (value === undefined || value === null) return '';
	if (typeof value === 'object') return JSON.stringify(value, null, 2);
	return String(value);
}

/** The kinds whose fixed value is a list or an object, not text. */
const STRUCTURED_KINDS = new Set(['json', 'keyValue', 'assignmentCollection', 'conditions', 'multiOptions', 'fixedCollection', 'collection', 'resourceMapper']);

/**
 * A field's value once its Fixed | Expression switch is flipped.
 *
 * Text goes over as it is. A list or an object goes over as its JSON and is
 * read back from it, so that flipping the switch twice changes nothing. Text
 * that is no longer JSON is kept where the field can show it, as JSON to put
 * right; any other structured field has nothing to go back to and is left
 * empty. A number comes back as a number.
 */
export function flipMode(kind: string, value: unknown): unknown {
	if (!isExpression(value)) return asExpression(value);
	const text = value.value;
	if (kind === 'number') return text.trim() !== '' && Number.isFinite(Number(text)) ? Number(text) : text;
	if (!STRUCTURED_KINDS.has(kind)) return text;
	try {
		return JSON.parse(text);
	} catch {
		return kind === 'json' || kind === 'fixedCollection' ? text : undefined;
	}
}

/** Converts an expression back to a fixed value, keeping the template text. */
export function asFixed(value: unknown): string {
	return isExpression(value) ? value.value : fixedText(value);
}

/**
 * Whether a fixed value needs a multi-line control.
 *
 * Browsers strip line breaks from an `<input>`'s value, so a value that
 * arrived multi-line must never be bound to one: the first keystroke would
 * write the flattened text back and silently destroy expressions, JSON
 * bodies and sticky-note markdown. `rows` is the definition's own request;
 * a value carrying `\n` upgrades itself even when the definition asks for
 * none, which is also what keeps old nodes and Go-side defaults safe
 * without touching node definitions owned by other slices.
 */
export function needsMultiline(value: unknown, rows?: number): boolean {
	if ((rows ?? 0) > 1) return true;
	return typeof value === 'string' && value.includes('\n');
}

/** What a fixed text field becomes when a keystroke turns it into an expression. */
export type ExpressionSwitch = { value: ExpressionValue; caret: number };

/**
 * Whether typing `next` into a fixed text field that held `previous` starts
 * an expression, and if so, the expression and where the caret goes.
 *
 * Two keystrokes start one, as they do in n8n:
 * - `{{` typed (or pasted) into a field that had none. When the braces were
 *   just typed and nothing after the caret closes them, ` }}` is added and
 *   the caret lands inside, ready for the expression.
 * - A lone `=` typed into an empty field, the prefix n8n stores expressions
 *   with: the field opens as `{{  }}` with the caret inside. Pasting a value
 *   that starts with `={{`, into an empty field or over its text, keeps the
 *   rest as the expression.
 *
 * A field that already held `{{` while fixed stays fixed: that is how a
 * literal `{{` is kept, by switching back to Fixed after the first switch.
 */
export function expressionFromTyping(previous: string, next: string, caret: number = next.length): ExpressionSwitch | null {
	if (previous === '' && next === '=') return { value: { mode: 'expression', value: '{{  }}' }, caret: 3 };
	if (next.startsWith('={{') && !previous.startsWith('=') && !previous.includes('{{')) {
		const value = next.slice(1);
		return { value: { mode: 'expression', value }, caret: Math.max(0, caret - 1) };
	}
	if (previous.includes('{{') || !next.includes('{{')) return null;
	const before = next.slice(0, caret);
	const after = next.slice(caret);
	if (before.endsWith('{{') && !after.includes('}}')) {
		return { value: { mode: 'expression', value: `${before}  }}${after}` }, caret: caret + 1 };
	}
	return { value: { mode: 'expression', value: next }, caret };
}

/**
 * What typing `typed` at the caret of a template becomes when the editor has
 * already written that character, or null to let it be typed.
 *
 * `{{` brings its own ` }}`, so an author who writes the whole expression
 * types braces that are there: `{{ $json.tier }}` used to end up as
 * `{{ $json.tier }} }}`, which runs and compares with "gold }}". A closing
 * brace typed before the closing braces steps over them instead, and the
 * blanks before them count for one. So does the space typed after `{{`.
 *
 * A brace that closes an object inside the expression is typed as usual.
 */
export function typeOver(text: string, caret: number, typed: string): { value: string; caret: number } | null {
	const open = text.lastIndexOf('{{', caret - 1);
	if (open < 0 || caret < open + 2) return null;
	const before = text.slice(0, caret);
	const after = text.slice(caret);
	const body = before.slice(open + 2);
	if (typed === ' ') return body === ' ' && after.startsWith(' }}') ? { value: text, caret } : null;
	if (typed !== '}') return null;
	// The second brace of the pair, right after the first was stepped over.
	if (body.endsWith('}') && openBraces(body.slice(0, -1)) === 0) {
		return after.startsWith('}') ? { value: text, caret: caret + 1 } : null;
	}
	if (openBraces(body) !== 0) return null;
	const blanks = /^\s*(?=\}\})/.exec(after)?.[0];
	if (blanks === undefined) return null;
	if (/\s$/.test(before)) return { value: before + after.slice(blanks.length), caret: caret + 1 };
	return { value: text, caret: caret + blanks.length + 1 };
}

/** How many `{` an expression's text leaves open, those in a string aside; NaN inside one. */
function openBraces(body: string): number {
	let depth = 0;
	let quote = '';
	for (let at = 0; at < body.length; at += 1) {
		const char = body[at];
		if (quote !== '') {
			if (char === '\\') at += 1;
			else if (char === quote) quote = '';
		} else if (char === '"' || char === "'" || char === '`') quote = char;
		else if (char === '{') depth += 1;
		else if (char === '}') depth -= 1;
	}
	return quote === '' ? depth : Number.NaN;
}

/**
 * What a choice becomes when the setting its list follows has moved on: the
 * first of the new list, or undefined to leave it. A Telegram step taken from
 * Message to Chat kept "sendMessage", which Chat does not have, and could not
 * run. An expression is the author's own, and an empty list proves nothing.
 */
export function choiceAfterMove(value: unknown, options: readonly { value: string }[]): string | undefined {
	if (typeof value !== 'string' || value === '' || options.length === 0) return undefined;
	return options.some((option) => option.value === value) ? undefined : options[0].value;
}

/**
 * A typed text as the number it is, or as typed when it is none. A whole number
 * too long to be kept exactly stays text, or an ID of 19 digits would be saved
 * as its neighbour.
 */
export function exactNumber(text: string): number | string {
	const parsed = Number(text);
	const exact = Number.isFinite(parsed) && (!Number.isInteger(parsed) || Number.isSafeInteger(parsed));
	return exact ? parsed : text;
}

/**
 * A stored value as the text of a plain box. An imported node may keep an ID as
 * n8n's locator, an object around it, where the field here is text: it read
 * "[object Object]", and typing beside it wrote that into the document.
 */
export function shownText(value: unknown): string {
	if (typeof value === 'string') return value;
	if (value === undefined || value === null) return '';
	if (typeof value === 'object' && (value as Record<string, unknown>).__rl === true) {
		const inner = (value as Record<string, unknown>).value;
		return isExpression(inner) ? inner.value : shownText(inner);
	}
	return String(value);
}

/**
 * A stored colour as the `#rrggbb` a colour picker takes: written so, without
 * the `#`, or as the number Discord counts colours in. Undefined for anything
 * else, which the text beside the picker still shows.
 */
export function pickerColor(value: unknown): string | undefined {
	if (typeof value === 'number') return Number.isInteger(value) && value >= 0 && value <= 0xffffff ? `#${value.toString(16).padStart(6, '0')}` : undefined;
	if (typeof value !== 'string') return undefined;
	const digits = value.trim().replace(/^#/, '');
	return /^[0-9a-f]{6}$/i.test(digits) ? `#${digits.toLowerCase()}` : undefined;
}
