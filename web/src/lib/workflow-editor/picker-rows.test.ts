import { describe, expect, it } from 'vitest';

import type { Definition } from '#lib/api/generated/models/index.js';

import { catalogEntries, searchCatalog } from './catalog';
import { buildPickerRows, firstPickerRows, PICKER_ROW_PX, rowsToFill } from './picker-rows';

const base: Definition = {
	type: 'kilasflow.set',
	version: 1,
	displayName: 'Set',
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

// Two AI nodes, one Core node and one Data node that the same short queries
// find, so the ranked order interleaves the categories — the shape that used
// to freeze the picker list on stale rows. The search matches at word starts,
// so AI Agent answers "e" through a word of its description, ranked below the
// two nodes whose names start with it.
const catalog: Definition[] = [
	{ ...base, type: 'kilasflow.agent', displayName: 'AI Agent', category: 'AI', description: 'Answers each item with a model.' },
	{ ...base, type: 'kilasflow.embeddings', displayName: 'Embeddings', category: 'AI' },
	{ ...base, type: 'kilasflow.editImage', displayName: 'Edit Image', category: 'Core' },
	{ ...base, type: 'kilasflow.dataTable', displayName: 'Data table', category: 'Data' },
	{ ...base, type: 'kilasflow.dataTableTool', displayName: 'Data table Tool', category: 'AI' },
	{ ...base, type: 'kilasflow.merge', displayName: 'Merge', category: 'Core' }
];

describe('buildPickerRows', () => {
	it('emits one group per category even when ranked results interleave categories', () => {
		// The regression this exists for: grouping by *adjacent* category runs
		// produced two "AI" groups for query "e", and the keyed each aborted the
		// render with each_key_duplicate, freezing the list on stale rows while
		// the footer showed the new count.
		for (const query of ['e', 'a', 'ai', 'da', 'me']) {
			const ranked = searchCatalog(catalog, query);
			const { groups } = buildPickerRows(ranked);
			const categories = groups.map((group) => group.category);

			expect(new Set(categories).size, `query "${query}"`).toBe(categories.length);
			expect(groups.map((group) => group.rows.length).reduce((sum, n) => sum + n, 0), `query "${query}"`).toBe(ranked.length);
		}
	});

	it('keeps the flat rows in ranked order, with the heading row first per group', () => {
		// "da" ranks Data table (starts with) before Data table Tool (contains),
		// with every row inside its category group.
		const { flat, groups } = buildPickerRows(searchCatalog(catalog, 'da'));

		expect(flat.map((row) => row.definition.displayName)).toEqual(['Data table', 'Data table Tool']);
		expect(groups.map((group) => group.category)).toEqual(['Data', 'AI']);
		expect(groups[0].rows.map((row) => row.definition.displayName)).toEqual(['Data table']);
		expect(groups[1].rows.map((row) => row.definition.displayName)).toEqual(['Data table Tool']);
	});

	it('indexes the flat rows so Enter inserts the row the list highlights', () => {
		// Enter walks rows.flat at the active index; the ids must be unique and
		// the indices must match the flat position for the highlight and the
		// insert to agree.
		const { flat } = buildPickerRows(searchCatalog(catalog, 'e'));

		expect(flat.map((row) => row.index)).toEqual(flat.map((_, index) => index));
		expect(new Set(flat.map((row) => row.id)).size).toBe(flat.length);
		// Both names start with "e"; the stable sort keeps catalog order, so
		// Enter inserts Embeddings — the row the list showed highlighted.
		expect(flat[0].definition.displayName).toBe('Embeddings');
	});

	it('walks the rows in the order the list draws them, for every audited query', () => {
		// The keyboard walks rows.flat and the list draws rows.groups. When the
		// ranking interleaves categories they used to disagree: ArrowDown from
		// the first AI row jumped to a Core row drawn further down, skipping the
		// AI row right under it. Enter on a fresh query inserts flat[0], which
		// must be both the best-ranked match and the row drawn first.
		// "e" ranks Embeddings, Edit Image, AI Agent — AI, Core, AI — so the
		// second drawn row is AI Agent, not the Core row ranked second.
		const expected: Record<string, { drawn: string[]; enter: string }> = {
			e: { drawn: ['Embeddings', 'AI Agent', 'Edit Image'], enter: 'Embeddings' },
			a: { drawn: ['AI Agent', 'Embeddings', 'Data table Tool'], enter: 'AI Agent' },
			ai: { drawn: ['AI Agent', 'Embeddings', 'Data table Tool'], enter: 'AI Agent' },
			da: { drawn: ['Data table', 'Data table Tool'], enter: 'Data table' },
			me: { drawn: ['Merge'], enter: 'Merge' }
		};
		for (const [query, want] of Object.entries(expected)) {
			const ranked = searchCatalog(catalog, query);
			const { flat, groups } = buildPickerRows(ranked);
			const drawn = groups.flatMap((group) => group.rows);

			expect(flat, `query "${query}"`).toEqual(drawn);
			expect(flat.map((row) => row.index), `query "${query}"`).toEqual(flat.map((_, index) => index));
			expect(flat.map((row) => row.definition.displayName), `query "${query}"`).toEqual(want.drawn);
			expect(flat[0].definition, `query "${query}"`).toBe(ranked[0]);
			expect(flat[0].definition.displayName, `query "${query}"`).toBe(want.enter);
		}
	});

	it('lifts a suggested node above every category, once, as the row Enter adds', () => {
		// How Replace offers the importer's suggestion: first in its own group,
		// moved out of its category rather than repeated, because the row id is
		// what aria-activedescendant names.
		const entries = catalogEntries(catalog);
		const { flat, groups } = buildPickerRows(entries, 'kilasflow.merge');

		expect(groups[0]).toMatchObject({ suggested: true, category: 'Core' });
		expect(groups[0].rows.map((row) => row.definition.displayName)).toEqual(['Merge']);
		expect(flat[0].definition.type).toBe('kilasflow.merge');
		expect(flat.filter((row) => row.definition.type === 'kilasflow.merge')).toHaveLength(1);
		expect(new Set(flat.map((row) => row.id)).size).toBe(flat.length);
		expect(flat).toHaveLength(entries.length);
		expect(flat.map((row) => row.index)).toEqual(flat.map((_, index) => index));
		// The rest of Core is still under its own heading, and only one group
		// is marked suggested.
		expect(groups.filter((group) => group.suggested)).toHaveLength(1);
		const core = groups.find((group) => !group.suggested && group.category === 'Core');
		expect(core?.rows.map((row) => row.definition.displayName)).toEqual(['Edit Image']);
	});

	it('changes nothing for a suggestion the list does not hold', () => {
		const entries = catalogEntries(catalog);
		expect(buildPickerRows(entries, 'kilasflow.notOffered')).toEqual(buildPickerRows(entries));
		expect(buildPickerRows(entries, null)).toEqual(buildPickerRows(entries));
		// A filtered list without the type, as when Replace's picker is narrowed.
		const ai = entries.filter((entry) => entry.category === 'AI');
		expect(buildPickerRows(ai, 'kilasflow.merge').groups.some((group) => group.suggested)).toBe(false);
	});

	it('never lifts a mode variant in place of the plain node', () => {
		const variant = { ...catalog[0], variant: { mode: 'tool', parameters: { mode: 'tool' }, label: 'AI Agent (as tool)' } };
		const { groups } = buildPickerRows([variant], 'kilasflow.agent');
		expect(groups.some((group) => group.suggested)).toBe(false);
	});
});

describe('drawing the list in steps (FEAT-ys734v AC2)', () => {
	const { flat, groups } = buildPickerRows(catalogEntries(catalog));
	const ids = (limit: number) => firstPickerRows(groups, limit).flatMap((group) => group.rows.map((row) => row.id));

	it('draws the first rows in list order at every step, never one the list lacks', () => {
		for (let limit = 0; limit <= flat.length + 3; limit += 1) {
			expect(ids(limit), `limit ${limit}`).toEqual(flat.slice(0, limit).map((row) => row.id));
		}
	});

	it('draws no heading without a row under it', () => {
		for (let limit = 0; limit <= flat.length; limit += 1) {
			for (const group of firstPickerRows(groups, limit)) expect(group.rows.length, `limit ${limit}`).toBeGreaterThan(0);
		}
	});

	it('hands back whole groups untouched, so a later step redraws none of them', () => {
		const first = groups[0];
		expect(firstPickerRows(groups, first.rows.length)).toEqual([first]);
		expect(firstPickerRows(groups, first.rows.length)[0]).toBe(first);
		expect(first.rows.length).toBeGreaterThan(1);
		firstPickerRows(groups, 1);
		expect(groups[0].rows).toHaveLength(first.rows.length);
	});

	it('fills a panel of any height, and draws at least one row', () => {
		for (const height of [1, 39, 40, 41, 720, 2160]) expect(rowsToFill(height) * PICKER_ROW_PX).toBeGreaterThanOrEqual(height);
		expect(rowsToFill(0)).toBe(1);
		// Not the whole catalogue: that is what held the first frame.
		expect(rowsToFill(1080)).toBeLessThan(40);
	});
});
