/**
 * Boxes that hold the names of fields and not their values: what Sort sorts by, what
 * Remove Duplicates compares. An expression in one names no field, so a field that is
 * dragged into one goes in as its name.
 */

const STEP = /\.?([\p{L}_$][\p{L}\p{N}_$]*)|\[("(?:[^"\\]|\\.)*")\]|\[(\d+)\]/uy;

/** The keys that `{{ $json.customer["full name"] }}` goes through, or null for any other text. */
function keysOf(expression: string): (string | number)[] | null {
	const path = /^\{\{\s*\$json(.+?)\s*\}\}$/su.exec(expression.trim())?.[1];
	if (!path) return null;
	const keys: (string | number)[] = [];
	STEP.lastIndex = 0;
	while (STEP.lastIndex < path.length) {
		const found = STEP.exec(path);
		if (!found) return null;
		keys.push(found[3] !== undefined ? Number(found[3]) : found[2] !== undefined ? (JSON.parse(found[2]) as string) : found[1]);
	}
	return keys;
}

/**
 * The name of the field that a dragged expression reads, as the server finds it: `id`,
 * or `customer.name` for one inside another.
 *
 * A name reaches only so far. An entry of a list has none, and neither has an inner
 * field whose own name holds a dot, a comma or a colon, so the field around it is named.
 * A field of the item itself may have any name.
 */
export function draggedFieldName(expression: string): string | null {
	const keys = keysOf(expression);
	if (!keys || typeof keys[0] !== 'string') return null;
	const end = keys.findIndex((key, index) => index > 0 && (typeof key === 'number' || /[.,:]|^\s|\s$|^$/.test(key)));
	return (end < 0 ? keys : keys.slice(0, end)).join('.');
}

/** What the box holds once a field was dropped on it: the name alone, or after the names that are there. */
export function withFieldName(text: string, name: string, holds: 'one' | 'list'): string {
	const before = text.trim().replace(/,$/, '').trimEnd();
	if (holds === 'one' || before === '') return name;
	if (`, ${before}, `.includes(`, ${name}, `)) return text;
	return `${before}, ${name}`;
}
