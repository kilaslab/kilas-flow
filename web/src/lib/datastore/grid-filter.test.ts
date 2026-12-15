import { describe, expect, it } from 'vitest';

import type { GridColumn } from './columns';
import {
	compileRows,
	conditionsFor,
	containsPattern,
	filterParam,
	gridFilter,
	liveConditions,
	needsValue,
	newFilterRow,
	patternMatchable,
	retargetRow,
	searchConditions,
	type FilterRow
} from './grid-filter';

const columns: GridColumn[] = [
	{ name: 'id', type: '', system: true },
	{ name: 'email', type: 'string', system: false },
	{ name: 'seats', type: 'number', system: false },
	{ name: 'active', type: 'boolean', system: false },
	{ name: 'renews', type: 'date', system: false },
	{ name: 'createdAt', type: '', system: true },
	{ name: 'updatedAt', type: '', system: true }
];

function row(column: string, condition: FilterRow['condition'], value = ''): FilterRow {
	return { id: 1, column, condition, value };
}

describe('conditionsFor', () => {
	it('offers each column only the operators its type can answer', () => {
		expect(conditionsFor(columns[1]!)).toEqual(['eq', 'neq', 'ilike', 'like', 'isEmpty', 'isNotEmpty']);
		expect(conditionsFor(columns[2]!)).toEqual(['eq', 'neq', 'gt', 'gte', 'lt', 'lte', 'isEmpty', 'isNotEmpty']);
		expect(conditionsFor(columns[3]!)).toEqual(['eq', 'neq', 'isEmpty', 'isNotEmpty']);
		// System columns are filterable too: id as a number, the stamps as dates.
		expect(conditionsFor(columns[0]!)).toContain('gt');
		expect(conditionsFor(columns[5]!)).toContain('lte');
	});

	it('asks for no value on the emptiness operators', () => {
		expect(needsValue('isEmpty')).toBe(false);
		expect(needsValue('isNotEmpty')).toBe(false);
		expect(needsValue('eq')).toBe(true);
	});
});

describe('the data table column types (FEAT-z90r5a)', () => {
	const typed: GridColumn[] = [
		{ name: 'id', type: '', system: true },
		{ name: 'count', type: 'integer', system: false },
		{ name: 'price', type: 'decimal', system: false },
		{ name: 'due', type: 'dateOnly', system: false },
		{ name: 'owner', type: 'reference', system: false },
		{ name: 'stage', type: 'options', system: false, options: ['lead', 'won'] },
		{ name: 'meta', type: 'json', system: false }
	];
	const byName = (name: string) => typed.find((column) => column.name === name)!;

	it('offers range operators on the ordered types and patterns only where the engine takes one', () => {
		for (const name of ['count', 'price', 'due', 'owner']) {
			const conditions = conditionsFor(byName(name));
			expect(conditions, name).toContain('gte');
			expect(conditions, name).not.toContain('ilike');
			expect(conditions, name).not.toContain('like');
		}
		for (const name of ['stage', 'meta']) {
			const conditions = conditionsFor(byName(name));
			expect(conditions, name).toContain('ilike');
			// json has no order; options is matched as text.
			expect(conditions, name).not.toContain('gt');
		}
	});

	it('sends each type the value the engine compares', () => {
		const compiled = compileRows(
			[
				row('count', 'gt', ' 12 '),
				row('price', 'lte', '12.50'),
				row('due', 'eq', '2026-12-16'),
				row('owner', 'eq', '3'),
				row('stage', 'eq', 'won'),
				row('meta', 'eq', '{"a":1}'),
				row('stage', 'ilike', 'wo')
			],
			typed
		);
		expect(compiled).toEqual({
			ok: true,
			conditions: [
				{ columnName: 'count', condition: 'gt', value: 12 },
				// A decimal stays text, so its digits are not rounded in the browser.
				{ columnName: 'price', condition: 'lte', value: '12.50' },
				{ columnName: 'due', condition: 'eq', value: '2026-12-16' },
				{ columnName: 'owner', condition: 'eq', value: 3 },
				{ columnName: 'stage', condition: 'eq', value: 'won' },
				{ columnName: 'meta', condition: 'eq', value: { a: 1 } },
				{ columnName: 'stage', condition: 'ilike', value: '%wo%' }
			]
		});
	});

	it('refuses a value its column cannot hold, naming the column', () => {
		const cases: [string, FilterRow['condition'], string][] = [
			['count', 'eq', '1.5'],
			['count', 'eq', '9007199254740993'],
			['price', 'eq', '12,50'],
			['due', 'eq', '2026-02-30'],
			['owner', 'eq', '0'],
			['stage', 'eq', 'lost'],
			['meta', 'eq', '{a:1}']
		];
		for (const [column, condition, value] of cases) {
			const compiled = compileRows([row(column, condition, value)], typed);
			expect(compiled.ok, `${column} ${value}`).toBe(false);
			if (!compiled.ok) expect(compiled.error).toContain(column);
		}
	});

	it('refuses a pattern on a type the engine cannot pattern-match, before the request', () => {
		const compiled = compileRows([row('due', 'ilike', '2026')], typed);
		expect(compiled.ok).toBe(false);
	});

	it('searches only the columns that take a pattern when the table has no text column', () => {
		expect(searchConditions('x', typed).map((condition) => condition.columnName)).toEqual(['stage', 'meta']);
		expect(searchConditions('x', typed.filter((column) => !['stage', 'meta'].includes(column.name)))).toEqual([]);
	});
});

describe('a file column (FEAT-27g2za)', () => {
	const withFile: GridColumn[] = [
		{ name: 'id', type: '', system: true },
		{ name: 'scan', type: 'file', system: false },
		{ name: 'seats', type: 'number', system: false },
		{ name: 'createdAt', type: '', system: true }
	];
	const scan = withFile[1]!;

	it('offers only whether the cell holds a file, as the engine answers', () => {
		expect(conditionsFor(scan)).toEqual(['isEmpty', 'isNotEmpty']);
		expect(patternMatchable('file')).toBe(false);
	});

	it('sends the emptiness operators with no value, and refuses any other before the request', () => {
		expect(compileRows([row('scan', 'isNotEmpty')], withFile)).toEqual({
			ok: true,
			conditions: [{ columnName: 'scan', condition: 'isNotEmpty' }]
		});
		for (const condition of ['eq', 'neq', 'ilike', 'like', 'gt', 'lte'] as const) {
			expect(compileRows([row('scan', condition, 'a.pdf')], withFile).ok, condition).toBe(false);
		}
	});

	it('never searches a file column, even when the table has no text column', () => {
		expect(searchConditions('pdf', withFile).map((condition) => condition.columnName)).toEqual(['seats']);
		expect(searchConditions('pdf', [withFile[0]!, scan])).toEqual([]);
	});

	it('moves a row onto a file column with an operator the column takes', () => {
		expect(retargetRow(row('seats', 'gt', '3'), scan)).toMatchObject({ column: 'scan', condition: 'isEmpty' });
		expect(newFilterRow(1, withFile)).toMatchObject({ column: 'scan', condition: 'isEmpty' });
	});
});

describe('compileRows', () => {
	it('sends typed values in the API condition shape', () => {
		const compiled = compileRows(
			[
				row('email', 'eq', 'a@example.com'),
				row('seats', 'gte', ' 10 '),
				row('active', 'eq', 'yes'),
				row('renews', 'lt', '2026-12-31T00:00:00Z'),
				row('id', 'gt', '5'),
				row('email', 'isEmpty', 'ignored')
			],
			columns
		);
		expect(compiled).toEqual({
			ok: true,
			conditions: [
				{ columnName: 'email', condition: 'eq', value: 'a@example.com' },
				{ columnName: 'seats', condition: 'gte', value: 10 },
				{ columnName: 'active', condition: 'eq', value: true },
				{ columnName: 'renews', condition: 'lt', value: '2026-12-31T00:00:00.000Z' },
				{ columnName: 'id', condition: 'gt', value: 5 },
				{ columnName: 'email', condition: 'isEmpty' }
			]
		});
	});

	it('wraps a contains value as a substring match unless it is already a pattern', () => {
		expect(containsPattern('acme')).toBe('%acme%');
		expect(containsPattern('acme%')).toBe('acme%');
		expect(containsPattern('a_me')).toBe('a_me');
		const compiled = compileRows([row('email', 'ilike', 'acme')], columns);
		expect(compiled.ok && compiled.conditions).toEqual([{ columnName: 'email', condition: 'ilike', value: '%acme%' }]);
	});

	it('refuses a value that does not fit its column, naming the column', () => {
		const compiled = compileRows([row('seats', 'gt', 'many')], columns);
		expect(compiled.ok).toBe(false);
		expect(!compiled.ok && compiled.error).toMatch(/seats/);
	});

	it('refuses an operator the column cannot answer', () => {
		expect(compileRows([row('active', 'gt', 'true')], columns).ok).toBe(false);
	});

	it('skips a row whose column is gone rather than sending a query the server refuses', () => {
		expect(compileRows([row('dropped', 'eq', 'x')], columns)).toEqual({ ok: true, conditions: [] });
	});
});

describe('gridFilter', () => {
	const mine = [{ columnName: 'seats', condition: 'gt' as const, value: 1 }];
	const search = searchConditions('acme', columns);

	it('searches the text columns by ilike, OR-ed', () => {
		expect(search).toEqual([{ columnName: 'email', condition: 'ilike', value: '%acme%' }]);
		expect(searchConditions('   ', columns)).toEqual([]);
	});

	it('searches every user column when the table has no text column', () => {
		const numeric = columns.filter((column) => column.name !== 'email');
		expect(searchConditions('7', numeric).map((condition) => condition.columnName)).toEqual(['seats', 'active', 'renews']);
	});

	it('sends no filter at all when nothing filters', () => {
		expect(gridFilter('and', [], [])).toBeNull();
		expect(filterParam(null)).toEqual({});
	});

	it('joins the conditions by their match, and the search as a nested OR group', () => {
		expect(gridFilter('or', mine, [])).toEqual({ type: 'or', filters: mine });
		expect(gridFilter('and', [], search)).toEqual({ type: 'or', filters: search });
		const both = gridFilter('or', mine, search);
		expect(both).toEqual({ type: 'and', filters: [], groups: [{ type: 'or', filters: mine }, { type: 'or', filters: search }] });
		// The query parameter is the API's JSON filter, read by the server as one value.
		expect(JSON.parse(filterParam(both).filter!)).toEqual(both);
	});
});

describe('filter rows', () => {
	it('starts on the first user column with its first operator', () => {
		expect(newFilterRow(3, columns)).toEqual({ id: 3, column: 'email', condition: 'eq', value: '' });
	});

	it('keeps the operator when the new column takes it, and resets it otherwise', () => {
		expect(retargetRow(row('email', 'eq', 'x'), columns[2]!)).toMatchObject({ column: 'seats', condition: 'eq', value: 'x' });
		expect(retargetRow(row('email', 'ilike', 'x'), columns[2]!)).toMatchObject({ column: 'seats', condition: 'eq' });
	});
});

describe('liveConditions', () => {
	it('drops an applied condition whose column was renamed or dropped, keeping the rest', () => {
		// The sort already falls back when its column goes; an applied
		// condition on a gone column would make the server refuse the whole
		// row query, so it is dropped the same way.
		const applied = [
			{ columnName: 'seats', condition: 'gt' as const, value: 1 },
			{ columnName: 'plan', condition: 'eq' as const, value: 'pro' },
			{ columnName: 'createdAt', condition: 'isNotEmpty' as const }
		];
		expect(liveConditions(applied, columns)).toEqual([applied[0], applied[2]]);
		expect(liveConditions(applied, [])).toEqual([]);
		expect(liveConditions([], columns)).toEqual([]);
	});

	it('compares names as the server does, case-insensitively', () => {
		expect(liveConditions([{ columnName: 'EMAIL', condition: 'isEmpty' }], columns)).toHaveLength(1);
	});
});
