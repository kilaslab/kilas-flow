import { describe, expect, it } from 'vitest';

import type { Definition } from '#lib/api/generated/models/index.js';

import { catalogEntries, searchCatalog } from './catalog';
import { buildPickerRows, firstPickerRows, movePickerCursor, pickerGroupKey, PICKER_ROW_PX, rowsToFill, scrollTopToReveal } from './picker-rows';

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

describe('moving the highlight with the keyboard (FEAT-ys734v)', () => {
	const COUNT = 160;
	/** The cursor after each key in turn, from a list that has only drawn what fills the panel. */
	const press = (...keys: string[]) => keys.reduce((cursor, key) => movePickerCursor(cursor, key, COUNT)!, { active: 0, drawn: 20 });

	it('draws the list down to the row a key lands on', () => {
		expect(press('End')).toEqual({ active: 159, drawn: 160 });
		expect(press(...Array(25).fill('ArrowDown'))).toEqual({ active: 25, drawn: 26 });
		// Within what is drawn, nothing more is.
		expect(press('ArrowDown', 'ArrowDown', 'ArrowUp')).toEqual({ active: 1, drawn: 20 });
	});

	it('keeps those rows drawn when the highlight goes back up', () => {
		expect(press('End', 'Home')).toEqual({ active: 0, drawn: 160 });
		expect(press('End', 'ArrowUp')).toEqual({ active: 158, drawn: 160 });
	});

	it('stops at both ends, and at the first row of an empty list', () => {
		expect(press('ArrowUp').active).toBe(0);
		expect(press('End', 'ArrowDown').active).toBe(159);
		for (const key of ['ArrowDown', 'ArrowUp', 'Home', 'End']) expect(movePickerCursor({ active: 0, drawn: 20 }, key, 0), key).toEqual({ active: 0, drawn: 20 });
	});

	it('leaves every other key alone', () => {
		for (const key of ['Enter', 'Escape', 'Tab', 'a', 'PageDown', 'ArrowLeft']) expect(movePickerCursor({ active: 3, drawn: 20 }, key, COUNT), key).toBeNull();
	});
});

describe('scrolling the list to the highlight (FEAT-ys734v)', () => {
	const HEIGHT = 400;
	const PINNED = 28;
	const reveal = (scrollTop: number, top: number) => scrollTopToReveal({ scrollTop, height: HEIGHT }, { top, bottom: top + 40 }, PINNED);

	it('does not move for a row in full view, up to both edges', () => {
		for (const top of [PINNED, 200, HEIGHT - 40]) expect(reveal(500, top), `row at ${top}`).toBe(500);
	});

	it('brings a row past the fold just inside the bottom edge', () => {
		expect(reveal(500, HEIGHT - 39)).toBe(501);
		expect(reveal(0, 5000)).toBe(5000 + 40 - HEIGHT);
	});

	it('brings a row above out from under the pinned heading, not merely to the top edge', () => {
		expect(reveal(500, PINNED - 1)).toBe(499);
		expect(reveal(500, 0)).toBe(500 - PINNED);
		expect(reveal(5000, -4000)).toBe(5000 - 4000 - PINNED);
	});

	it('never asks for a negative scroll, and shows the top of a row the list is too short for', () => {
		expect(reveal(10, -10)).toBe(0);
		expect(scrollTopToReveal({ scrollTop: 100, height: 50 }, { top: 40, bottom: 80 }, PINNED)).toBe(112);
	});
});

describe('steps and the parts of a step', () => {
	const tool: Definition = { ...base, type: 'kilasflow.httpTool', displayName: 'HTTP Request Tool', category: 'AI', inputs: [], outputs: [{ name: 'tool', kind: 'ai_tool' }] };
	const agent: Definition = { ...base, type: 'kilasflow.agent', displayName: 'AI Agent', category: 'AI' };

	it('have a group each, with a key each, under the same category', () => {
		const { groups } = buildPickerRows([agent, tool]);
		expect(groups.map((group) => [group.category, group.parts ?? false, group.rows.length])).toEqual([['AI', false, 1], ['AI', true, 1]]);
		expect(new Set(groups.map(pickerGroupKey)).size).toBe(2);
	});

	it('are not set apart where only parts fit', () => {
		expect(buildPickerRows([tool]).groups.map((group) => group.parts)).toEqual([undefined]);
	});
});
