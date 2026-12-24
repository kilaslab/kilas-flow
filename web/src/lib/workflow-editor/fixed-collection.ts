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
 * Only the single-group form is recognised. One with several kinds of entry is
 * read by `kindsOfEntry`, as a list of these.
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

export function editableGroup(property: PropertyDefinition, value: unknown): PropertyGroup | null {
	const group = singleGroup(property);
	if (!group) return null;
	const read = groupValue(value);
	if (!read) return null;
	const stored = read.value?.[group.key];
	if (stored === undefined || stored === null || stored === '') return group;
	return typeof stored === 'object' && !Array.isArray(stored) && !isExpression(stored) ? group : null;
}

/**
 * A collection's value as its form reads it. JSON kept as text is read as what
 * it says only where the node reads it so too (`jsonValue`): a Switch refuses
 * rules that are text, and rows over them would promise a run that fails.
 */
export function formValue(property: PropertyDefinition, value: unknown): unknown {
	if (!property.typeOptions?.jsonValue) return value;
	const read = parsedText(value);
	const group = singleGroup(property);
	const object = group && groupValue(read)?.value;
	return object && typeof object[group.key] === 'string' ? { ...object, [group.key]: parsedText(object[group.key]) } : read;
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

/** A collection's value as the object of its groups, or nothing yet. Null for anything else. */
function groupValue(value: unknown): { value: Record<string, unknown> | undefined } | null {
	if (value === undefined || value === null || (typeof value === 'string' && value.trim() === '')) return { value: undefined };
	return typeof value === 'object' && !Array.isArray(value) && !isExpression(value) ? { value: value as Record<string, unknown> } : null;
}

/** The kinds whose control holds text, a number or a choice, and no object. */
const PLAIN_KINDS = new Set(['string', 'number', 'boolean', 'options', 'dateTime']);

/**
 * Whether an entry holds an object or a list that no field of the row shows: an
 * embed as Discord documents it, whose author is an object where the row has a
 * name, or whose footer has no field at all.
 */
function holdsMore(group: PropertyGroup, entry: Record<string, unknown>): boolean {
	return Object.entries(entry).some(([key, stored]) => {
		if (typeof stored !== 'object' || stored === null || isExpression(stored)) return false;
		const field = group.fields?.find((candidate) => candidate.key === key);
		return !field || PLAIN_KINDS.has(field.kind);
	});
}

/**
 * Whether rows show the whole of what is stored. A value they would leave
 * something out of (text, a list whose entries are not objects, an expression
 * where the list belongs, an object without the group) is shown as JSON
 * instead: a row added to it would replace what nobody saw. Where the node
 * sends an entry as it is written (`jsonValue`), one that says more than its
 * row is shown as JSON too.
 */
export function rowsShow(property: PropertyDefinition, value: unknown): boolean {
	const group = repeatedGroup(property);
	if (!group) return false;
	let list: unknown = value;
	if (!Array.isArray(value)) {
		const object = groupValue(value);
		if (!object) return false;
		if (object.value === undefined || Object.keys(object.value).length === 0) return true;
		if (!Object.hasOwn(object.value, group.key)) return false;
		list = object.value[group.key];
	}
	if (list === undefined || list === null) return true;
	const whole = property.typeOptions?.jsonValue ?? false;
	return Array.isArray(list) && list.every((entry) => typeof entry === 'object' && entry !== null && !Array.isArray(entry) && !isExpression(entry) && !(whole && holdsMore(group, entry)));
}

/** One kind of entry of a collection that has several, with its own share of what is stored. */
export interface KindOfEntry {
	property: PropertyDefinition;
	value: Record<string, unknown> | undefined;
}

/**
 * A repeatable collection with several groups as one repeatable collection for
 * each: Google Analytics' conditions, which are string, list or number filters,
 * each with fields of its own. Every group is stored as a list under its own key,
 * so the parts share nothing. Null for any other property, and for a value that
 * rows would leave something out of, which is shown as JSON. A part is no
 * `jsonValue`: the whole is what an expression can take the place of.
 */
export function kindsOfEntry(property: PropertyDefinition, value: unknown): KindOfEntry[] | null {
	const groups = property.groups ?? [];
	if (property.kind !== 'fixedCollection' || !(property.typeOptions?.multipleValues ?? false) || groups.length < 2) return null;
	const stored = storedKinds(property, value);
	if (!stored || Object.keys(stored).some((key) => !groups.some((group) => group.key === key))) return null;
	const kinds = groups.map((group) => ({
		property: {
			...property,
			label: group.label,
			description: undefined,
			required: false,
			groups: [group],
			typeOptions: { ...property.typeOptions, multipleValueButtonText: undefined, jsonValue: undefined }
		},
		value: Object.hasOwn(stored, group.key) ? { [group.key]: stored[group.key] } : undefined
	}));
	return kinds.every((kind) => rowsShow({ ...property, groups: kind.property.groups }, kind.value)) ? kinds : null;
}

/** The whole collection with the rows of one kind replaced. A kind without rows leaves nothing behind. */
export function writeKindOfEntry(property: PropertyDefinition, value: unknown, kind: KindOfEntry, next: unknown): Record<string, unknown> {
	const whole = { ...storedKinds(property, value), ...(next as Record<string, unknown>) };
	for (const group of kind.property.groups ?? []) {
		const rows = whole[group.key];
		if (Array.isArray(rows) && rows.length === 0) delete whole[group.key];
	}
	return whole;
}

/** The lists of a collection with several groups by their key, as its form reads them. Null for anything else. */
function storedKinds(property: PropertyDefinition, value: unknown): Record<string, unknown> | null {
	const read = formValue(property, value);
	if (Array.isArray(read) && read.length === 0) return {};
	const object = groupValue(read);
	if (!object) return null;
	const reads = property.typeOptions?.jsonValue ? parsedText : (list: unknown) => list;
	return Object.fromEntries(Object.entries(object.value ?? {}).map(([key, list]) => [key, reads(list)]));
}

/** A row and the id the editor knows it by, which is never written into the document. */
export interface FollowedRow {
	id: number;
	text: string;
}

/**
 * The rows with the ids they had: an entry that is still there keeps its id
 * wherever it now stands, and one that was edited keeps the id of its place. A
 * control stays with its row then. With ids by position, the row below a
 * removed one took over its controls, which saw their settings change and
 * chose again: "insert table" became "insert text".
 */
export function followRows(before: readonly FollowedRow[], entries: readonly unknown[], make: () => number): FollowedRow[] {
	const texts = entries.map((entry) => JSON.stringify(entry) ?? '');
	const left = new Set(before);
	const take = (row: FollowedRow | undefined, text: string): FollowedRow | undefined => {
		if (!row || !left.delete(row)) return undefined;
		return { id: row.id, text };
	};
	const rows = texts.map((text, index) => (before[index]?.text === text ? take(before[index], text) : undefined));
	texts.forEach((text, index) => (rows[index] ??= take([...left].find((row) => row.text === text), text)));
	if (before.length === entries.length) texts.forEach((text, index) => (rows[index] ??= take(before[index], text)));
	return rows.map((row, index) => row ?? { id: make(), text: texts[index] });
}

/** The stored fields of a single group, always an object to render. */
export function groupFields(group: PropertyGroup, value: unknown): Record<string, unknown> {
	const stored = groupValue(value)?.value?.[group.key];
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
 * still writes them so.
 */
export function groupEntries(group: PropertyGroup, value: unknown): Record<string, unknown>[] {
	const stored = Array.isArray(value) ? value : groupValue(value)?.value?.[group.key];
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
