import type { PropertyDefinition, PropertyGroup } from '#lib/api/generated/models/index.js';
import { isExpression } from './parameter';
import { propertyVisible, withDefaults } from './visibility';

/**
 * Reading and writing a repeatable named group — a Schedule Trigger's rules, an
 * HTTP node's query pairs.
 *
 * It lives here rather than in the field component for the same reason
 * assignments and key-value pairs do: the shape is what the server stores, the
 * rules for reading it are worth testing on their own, and a control that also
 * owns its data model tends to grow a second, slightly different copy of it the
 * first time something else needs the same shape.
 */

/**
 * The one group of a repeatable fixedCollection, or null when the property is
 * not one.
 *
 * Only the single-group form is recognised. n8n's multi-group fixedCollection
 * lets the user choose which kind of entry to add, and a control that guessed at
 * that would look finished while quietly being unable to express half the shape.
 */
export function repeatedGroup(property: PropertyDefinition): PropertyGroup | null {
	if (property.kind !== 'fixedCollection') return null;
	if (!(property.typeOptions?.multipleValues ?? false)) return null;
	const groups = property.groups ?? [];
	return groups.length === 1 ? groups[0] : null;
}

/**
 * The one group of a fixedCollection that holds a single set of fields — a
 * wait limit's type, amount and unit — or null when the property is not one.
 * Stored as an object under the group's key, where a repeatable group stores a
 * list. Several groups are left out for the reason repeatedGroup leaves them.
 */
export function singleGroup(property: PropertyDefinition): PropertyGroup | null {
	if (property.kind !== 'fixedCollection') return null;
	if (property.typeOptions?.multipleValues ?? false) return null;
	const groups = property.groups ?? [];
	return groups.length === 1 ? groups[0] : null;
}

/**
 * The single group when its stored fields can be edited one by one: none yet,
 * or an object of them. One expression in their place, as an n8n import can
 * carry, is an object too, but its mode and value are no fields.
 */
export function editableGroup(property: PropertyDefinition, value: unknown): PropertyGroup | null {
	const group = singleGroup(property);
	if (!group) return null;
	const read = groupValue(value);
	if (!read) return null;
	const stored = parsedText(read.value?.[group.key]);
	if (stored === undefined || stored === null || stored === '') return group;
	return typeof stored === 'object' && !Array.isArray(stored) && !isExpression(stored) ? group : null;
}

/** JSON that is stored as text, read as what it says; text that is no JSON stays text. */
function parsedText(value: unknown): unknown {
	if (typeof value !== 'string' || value.trim() === '') return value;
	try {
		const parsed: unknown = JSON.parse(value);
		return typeof parsed === 'object' && parsed !== null ? parsed : value;
	} catch {
		return value;
	}
}

/**
 * A collection's value as the object of its groups: nothing yet, the object
 * itself, or the JSON text of one, which is how a field that was a JSON box
 * could keep it. Null for anything else.
 */
function groupValue(value: unknown): { value: Record<string, unknown> | undefined } | null {
	const read = parsedText(value);
	if (read === undefined || read === null || (typeof read === 'string' && read.trim() === '')) return { value: undefined };
	return typeof read === 'object' && !Array.isArray(read) && !isExpression(read) ? { value: read as Record<string, unknown> } : null;
}

/**
 * Whether rows show the whole of what is stored. A value they would leave
 * something out of (text that is no JSON, a list whose entries are not objects,
 * an expression where the list belongs, an object without the group) is shown
 * as JSON instead: a row added to it would replace what nobody saw.
 */
export function rowsShow(group: PropertyGroup, value: unknown): boolean {
	const read = parsedText(value);
	let list: unknown = read;
	if (!Array.isArray(read)) {
		const object = groupValue(read);
		if (!object) return false;
		if (object.value === undefined || Object.keys(object.value).length === 0) return true;
		if (!Object.hasOwn(object.value, group.key)) return false;
		list = object.value[group.key];
	}
	if (list === undefined || list === null) return true;
	return Array.isArray(list) && list.every((entry) => typeof entry === 'object' && entry !== null && !Array.isArray(entry) && !isExpression(entry));
}

/** The stored fields of a single group, always an object to render. */
export function groupFields(group: PropertyGroup, value: unknown): Record<string, unknown> {
	const stored = parsedText(groupValue(value)?.value?.[group.key]);
	return typeof stored === 'object' && stored !== null && !Array.isArray(stored) ? (stored as Record<string, unknown>) : {};
}

/** The property's new value with one of the single group's fields set, keeping the rest. */
export function writeGroupField(group: PropertyGroup, value: unknown, key: string, next: unknown): Record<string, unknown> {
	return { ...groupValue(value)?.value, [group.key]: { ...groupFields(group, value), [key]: next } };
}

/**
 * The stored entries of a repeatable group, always an array to render.
 *
 * A bare list is read as the group's entries: a Switch's rules and a
 * Summarize's fields were a JSON list before they were rows, and an import
 * still writes them so. So is the text of a list or an object, which a field
 * that was a JSON box could keep.
 */
export function groupEntries(group: PropertyGroup, value: unknown): Record<string, unknown>[] {
	const read = parsedText(value);
	const stored = Array.isArray(read) ? read : groupValue(read)?.value?.[group.key];
	if (!Array.isArray(stored)) return [];
	return stored.filter(
		(entry): entry is Record<string, unknown> => typeof entry === 'object' && entry !== null && !Array.isArray(entry)
	);
}

/**
 * Which of a group's fields are shown for one entry.
 *
 * Scoped to the entry, never to the node. A rule's "Seconds Between Triggers"
 * depends on *that rule's* interval kind: evaluating it against the node's own
 * parameters would show every unit's field on every entry, and against the first
 * entry's would make every later one a copy of the first.
 */
export function visibleGroupFields(group: PropertyGroup, entry: Record<string, unknown>): PropertyDefinition[] {
	const fields = group.fields ?? [];
	const filled = withDefaults(fields, entry);
	return fields.filter((field) => propertyVisible(field, filled));
}

/**
 * A new entry, at its declared defaults.
 *
 * Not empty: the visibility rules need something to read, and an entry that
 * appeared with no fields showing would look broken rather than new.
 */
export function newGroupEntry(group: PropertyGroup): Record<string, unknown> {
	const fresh: Record<string, unknown> = {};
	for (const field of group.fields ?? []) {
		if (field.default !== undefined && field.default !== null) fresh[field.key] = field.default;
	}
	return fresh;
}

/** The property's new value with these entries in it, keeping any sibling keys. */
export function writeGroupEntries(
	group: PropertyGroup,
	value: unknown,
	entries: Record<string, unknown>[]
): Record<string, unknown> {
	return { ...groupValue(value)?.value, [group.key]: entries };
}
