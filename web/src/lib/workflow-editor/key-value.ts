import { isExpression } from './parameter.js';

export function renameKeyValue(values: Record<string, unknown>, previousKey: string, nextKey: string): Record<string, unknown> {
	const next = { ...values };
	const value = next[previousKey];
	delete next[previousKey];
	if (nextKey.trim()) next[nextKey] = value;
	return next;
}

/** One row of a key/value field. */
export type KeyValueRow = { name: string; value: unknown };

/**
 * The rows of a key/value field that may hold one name several times
 * (`typeOptions.repeatedNames`): a list under a name is one row per value.
 *
 * A list of numbers or objects stays one row: it is one value, sent as JSON. So
 * is n8n's own `{entries: [{name, value}]}`, which an imported trigger keeps as it
 * came.
 */
export function keyValueRows(values: Record<string, unknown>, repeatedNames: boolean): KeyValueRow[] {
	return Object.entries(values).flatMap(([name, value]) => {
		const list = repeatedNames && Array.isArray(value) && value.length > 0 && value.every((item) => typeof item === 'string' || isExpression(item));
		return list ? value.map((item: unknown) => ({ name, value: item })) : [{ name, value }];
	});
}

/** Puts rows back into the stored object: a name on several rows holds a list. */
export function keyValueObject(rows: KeyValueRow[]): Record<string, unknown> {
	const grouped = new Map<string, unknown[]>();
	for (const { name, value } of rows) grouped.set(name, [...(grouped.get(name) ?? []), value]);
	return Object.fromEntries([...grouped].map(([name, values]) => [name, values.length === 1 ? values[0] : values]));
}

/**
 * What a typed text stands for in a field whose names may repeat. A list there
 * means several rows, so text that reads as one stays text: parsed, it would come
 * apart into rows under the caret. A list of objects, n8n's `entries`, stays one
 * row and is still read, or an edit would leave a text no header is found in.
 */
export function repeatedNameValue(text: string, parsed: unknown): unknown {
	const objects = Array.isArray(parsed) && parsed.length > 0 && parsed.every((item) => item !== null && typeof item === 'object' && !isExpression(item));
	return objects ? parsed : text;
}
