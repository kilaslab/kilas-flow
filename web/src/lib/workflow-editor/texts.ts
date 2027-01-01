import type { PropertyDefinition } from '#lib/api/generated/models/index.js';

const PLAIN_NUMBER = /^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$/;

/**
 * What a text in an on/off or a number field says, as an agent or the API can write
 * one: "true" is on, "2" is two. Anything else is undefined, and the field counts as
 * not set. `internal/property/texts.go` reads it so before a run, and both are checked
 * against one fixture.
 */
export function readText(kind: string, text: string): boolean | number | undefined {
	const trimmed = text.trim();
	if (kind === 'boolean') {
		const lower = trimmed.toLowerCase();
		return lower === 'true' ? true : lower === 'false' ? false : undefined;
	}
	if (kind !== 'number' || !PLAIN_NUMBER.test(trimmed)) return undefined;
	const number = Number(trimmed);
	return Math.abs(number) <= 2 ** 53 ? number : undefined;
}

/** A field's value with such a text read. A key that two kinds of field share stays as it is. */
export function settled(property: PropertyDefinition, value: unknown, properties: PropertyDefinition[]): unknown {
	if (typeof value !== 'string' || properties.some((other) => other.key === property.key && other.kind !== property.kind)) return value;
	return readText(property.kind, value) ?? value;
}
