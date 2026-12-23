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
 * A list that holds objects stays one row. That is n8n's own
 * `{entries: [{name, value}]}`, which an imported trigger keeps as it came.
 */
export function keyValueRows(values: Record<string, unknown>, repeatedNames: boolean): KeyValueRow[] {
	return Object.entries(values).flatMap(([name, value]) => {
		const list = repeatedNames && Array.isArray(value) && value.length > 0 && value.every((item) => item === null || typeof item !== 'object' || isExpression(item));
		return list ? value.map((item: unknown) => ({ name, value: item })) : [{ name, value }];
	});
}

/** Puts rows back into the stored object: a name on several rows holds a list. */
export function keyValueObject(rows: KeyValueRow[]): Record<string, unknown> {
	const grouped = new Map<string, unknown[]>();
	for (const { name, value } of rows) grouped.set(name, [...(grouped.get(name) ?? []), value]);
	return Object.fromEntries([...grouped].map(([name, values]) => [name, values.length === 1 ? values[0] : values]));
}
