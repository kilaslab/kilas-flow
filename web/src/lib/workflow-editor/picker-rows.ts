import { isPart, type CatalogEntry } from './catalog';

export type PickerRow = { definition: CatalogEntry; id: string; index: number };
/**
 * One heading's rows. `suggested` marks the group drawn above the categories
 * for the node the picker was opened to suggest; its `category` is still the
 * row's own, which is not a key: a suggested group and a category group can
 * name the same category. `parts` marks what only attaches to another step
 * (models, memory, tools), listed apart from the steps of its category.
 */
export type PickerGroup = { category: string; rows: PickerRow[]; suggested?: true; parts?: true };

/**
 * Lay the ranked entries out for the picker list: one flat row list the
 * keyboard walks, plus one group per category for the headings.
 *
 * The grouping is by category first — a Map keyed on category, preserving
 * first-seen order — not by adjacent runs of the same category. Ranked
 * results routinely interleave categories (AI, Core, AI, …), and collapsing
 * only adjacent runs emitted two groups with the same key, so the keyed each
 * in the picker aborted the render with `each_key_duplicate` and froze the
 * list on stale rows while the footer moved on.
 *
 * The flat list is then read back out of the groups, so it follows the order
 * the list draws: with ranked AI, Core, AI the second AI row is drawn under
 * the first, and ArrowDown must land on it rather than jump to the Core row
 * further down. The first row is still the best-ranked one, because the first
 * group is that row's category.
 *
 * With `suggestedType`, the plain entry of that type is lifted out of its
 * category into a group of its own above every other, so it is the first row
 * and the one Enter adds: how the Replace action of an import placeholder
 * offers the node the importer suggested while still listing the rest. The
 * row moves rather than repeats, because its id is what
 * aria-activedescendant names and must be unique. A type the entries do not
 * hold (filtered out, or not offered here) changes nothing.
 */
export function buildPickerRows(entries: CatalogEntry[], suggestedType: string | null = null): { flat: PickerRow[]; groups: PickerGroup[] } {
	const suggested = suggestedType ? entries.find((definition) => definition.type === suggestedType && !definition.variant) : undefined;
	const lifted: PickerGroup[] = suggested ? [{ category: suggested.category, rows: [{ definition: suggested, id: pickerRowID(suggested), index: 0 }], suggested: true }] : [];
	const byCategory = new Map<string, PickerGroup>();
	// Where only parts fit, as in an agent's slot, setting them apart from
	// steps says nothing.
	const mixed = entries.some((definition) => !isPart(definition));
	for (const definition of entries) {
		if (definition === suggested) continue;
		const row: PickerRow = { definition, id: pickerRowID(definition), index: 0 };
		const part = mixed && isPart(definition);
		const key = pickerGroupKey({ category: definition.category, parts: part });
		let group = byCategory.get(key);
		if (!group) {
			group = { category: definition.category, rows: [], ...(part ? { parts: true as const } : {}) };
			byCategory.set(key, group);
		}
		group.rows.push(row);
	}
	const groups = [...lifted, ...byCategory.values()];
	const flat = groups.flatMap((group) => group.rows);
	flat.forEach((row, index) => (row.index = index));
	return { flat, groups };
}

/** What tells one group from another: a category can head its steps and its parts. */
export function pickerGroupKey(group: { category: string; suggested?: boolean; parts?: boolean }): string {
	if (group.suggested) return 'suggested';
	return `${group.parts ? 'parts' : 'category'}-${group.category}`;
}

/** A picker row's least height in CSS pixels (its `min-h-10`). */
export const PICKER_ROW_PX = 40;
/** Rows the picker adds to its list per step once it is open; a step is the two frames `afterNextPaint` waits. */
export const PICKER_ROWS_PER_STEP = 12;

/**
 * How many rows the picker draws in the frame that opens it: enough to fill a
 * panel `height` px tall, and no more. The catalogue is some 160 rows, of
 * which a panel shows about 20; building them all at once held the first
 * frame of the entrance past 33 ms (FEAT-ys734v AC2).
 */
export function rowsToFill(height: number): number {
	return Math.max(1, Math.ceil(height / PICKER_ROW_PX));
}

/**
 * The groups holding the first `limit` rows in the order the list draws them.
 * A group cut short keeps the rows it has room for, one with none is left
 * out, and a group that fits is the same object, so nothing in it redraws.
 */
export function firstPickerRows(groups: PickerGroup[], limit: number): PickerGroup[] {
	const shown: PickerGroup[] = [];
	let room = limit;
	for (const group of groups) {
		if (room <= 0) break;
		shown.push(group.rows.length <= room ? group : { ...group, rows: group.rows.slice(0, room) });
		room -= group.rows.length;
	}
	return shown;
}

/** Where the picker's keyboard is: the row it is on, and how many rows of the list are drawn. */
export type PickerCursor = { active: number; drawn: number };

/**
 * The cursor after `key` in a list of `count` rows, or null for a key that
 * does not move it. A move below what is drawn draws the list down to the row
 * it lands on, in the same update, because aria-activedescendant must name a
 * row that exists; a move back up leaves those rows drawn, so End then Home
 * while the list is still being built does not take them down again.
 */
export function movePickerCursor(cursor: PickerCursor, key: string, count: number): PickerCursor | null {
	const target = { ArrowDown: cursor.active + 1, ArrowUp: cursor.active - 1, Home: 0, End: count - 1 }[key];
	if (target === undefined) return null;
	const active = Math.max(0, Math.min(target, count - 1));
	return { active, drawn: Math.max(cursor.drawn, active + 1) };
}

/**
 * The list's scrollTop that shows a row, moving no further than it must.
 * `row` is measured from the top of the list's visible part, and `pinned` is
 * the height of the group heading stuck there, which would cover the row.
 *
 * Worked out here rather than left to scrollIntoView, which also scrolls
 * every clipped ancestor: while the panel slides in from the right its rows
 * are still past the canvas's edge, and the canvas would scroll sideways.
 */
export function scrollTopToReveal(view: { scrollTop: number; height: number }, row: { top: number; bottom: number }, pinned: number): number {
	const above = row.top - pinned;
	const below = row.bottom - view.height;
	if (above < 0) return Math.max(0, view.scrollTop + above);
	// In a list too short for heading and row together, the row's top wins.
	if (below > 0) return view.scrollTop + Math.min(below, above);
	return view.scrollTop;
}

/**
 * A row's element id, which the keyed list and aria-activedescendant both
 * rely on being unique. A plain entry keeps the id it has always had; a mode
 * variant appends its mode, so one type offered in two roles is two rows. The
 * mode is an option value from the server, so it is encoded: an id may not
 * hold a space, and aria-activedescendant names exactly one id.
 */
export function pickerRowID(entry: CatalogEntry): string {
	const id = `node-option-${entry.type}@${entry.version}`;
	return entry.variant ? `${id}~${encodeURIComponent(entry.variant.mode)}` : id;
}
