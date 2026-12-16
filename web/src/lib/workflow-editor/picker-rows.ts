import type { CatalogEntry } from './catalog';

export type PickerRow = { definition: CatalogEntry; id: string; index: number };
/**
 * One heading's rows. `suggested` marks the group drawn above the categories
 * for the node the picker was opened to suggest; its `category` is still the
 * row's own, which is not a key: a suggested group and a category group can
 * name the same category.
 */
export type PickerGroup = { category: string; rows: PickerRow[]; suggested?: true };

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
	for (const definition of entries) {
		if (definition === suggested) continue;
		const row: PickerRow = { definition, id: pickerRowID(definition), index: 0 };
		let group = byCategory.get(definition.category);
		if (!group) {
			group = { category: definition.category, rows: [] };
			byCategory.set(definition.category, group);
		}
		group.rows.push(row);
	}
	const groups = [...lifted, ...byCategory.values()];
	const flat = groups.flatMap((group) => group.rows);
	flat.forEach((row, index) => (row.index = index));
	return { flat, groups };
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
