import * as m from '#lib/paraglide/messages.js';
import { coerceValue, type GridColumn } from './columns';

/**
 * The data table grid's filter model (FEAT-9ep5pw).
 *
 * The grid builds the API's own filter — `{type, filters, groups}`, the shape
 * `GET /datastores/{id}/rows` and `/rows/count` take as the `filter` query
 * parameter — rather than a second vocabulary of its own. The reader adds
 * conditions on any column (system ones included), joined by all or any; the
 * search box is one more group, an OR of `ilike` across the text columns.
 * The two are joined by AND as nested groups, which the API caps at four
 * levels; the grid uses two.
 */

/** The operators the engine supports, in the order the picker lists them. */
export const FILTER_CONDITIONS = ['eq', 'neq', 'ilike', 'like', 'gt', 'gte', 'lt', 'lte', 'isEmpty', 'isNotEmpty'] as const;

export type FilterConditionName = (typeof FILTER_CONDITIONS)[number];

/** One condition in the API's shape. */
export type ApiFilterCondition = { columnName: string; condition: FilterConditionName; value?: unknown };

/** The API's filter envelope. */
export type ApiFilter = { type: 'and' | 'or'; filters: ApiFilterCondition[]; groups?: ApiFilter[] };

/** One condition row as the filter bar edits it: every input is a string. */
export type FilterRow = { id: number; column: string; condition: FilterConditionName; value: string };

/** How the reader's conditions join: all of them, or any of them. */
export type FilterMatch = 'and' | 'or';

/** The type a condition compares against: user columns carry theirs, system columns are fixed. */
export function columnKind(column: GridColumn): string {
	if (!column.system) return column.type === 'datetime' ? 'date' : column.type;
	return column.name === 'id' ? 'number' : 'date';
}

/**
 * Whether like and ilike may filter a column of this type. PostgreSQL stores
 * integer, decimal, dateOnly and reference columns as BIGINT, NUMERIC or DATE,
 * which LIKE does not take, so the engine refuses a pattern on them by name
 * (internal/datastore patternMatchable); options and json are text there and
 * take one. A file column takes none either: its text is the file's metadata,
 * and the engine answers only whether it holds a file (see conditionsFor).
 */
export function patternMatchable(type: string): boolean {
	return !['integer', 'decimal', 'dateOnly', 'reference', 'file'].includes(type);
}

/** The column kinds whose values have an order the range operators compare. */
const ORDERED_KINDS = ['number', 'integer', 'decimal', 'reference', 'date', 'dateOnly'];

/** The operators that make sense on a column of this kind. */
export function conditionsFor(column: GridColumn): FilterConditionName[] {
	const kind = columnKind(column);
	// A file cell's text is its metadata, which no comparison matches the way
	// a person means; the engine refuses every operator on it but these two
	// (internal/datastore/filter.go).
	if (kind === 'file') return ['isEmpty', 'isNotEmpty'];
	if (kind === 'boolean') return ['eq', 'neq', 'isEmpty', 'isNotEmpty'];
	if (ORDERED_KINDS.includes(kind)) return ['eq', 'neq', 'gt', 'gte', 'lt', 'lte', 'isEmpty', 'isNotEmpty'];
	// text, string, options and json: equality and patterns. Two json
	// documents have no order, so the engine refuses a range on them.
	return ['eq', 'neq', 'ilike', 'like', 'isEmpty', 'isNotEmpty'];
}

/** isEmpty and isNotEmpty compare nothing, so their row has no value input. */
export function needsValue(condition: FilterConditionName): boolean {
	return condition !== 'isEmpty' && condition !== 'isNotEmpty';
}

/** The operator's name in the picker. */
export function conditionLabel(condition: FilterConditionName): string {
	switch (condition) {
		case 'eq':
			return m.datastores_filter_condition_eq();
		case 'neq':
			return m.datastores_filter_condition_neq();
		case 'ilike':
			return m.datastores_filter_condition_ilike();
		case 'like':
			return m.datastores_filter_condition_like();
		case 'gt':
			return m.datastores_filter_condition_gt();
		case 'gte':
			return m.datastores_filter_condition_gte();
		case 'lt':
			return m.datastores_filter_condition_lt();
		case 'lte':
			return m.datastores_filter_condition_lte();
		case 'isEmpty':
			return m.datastores_filter_condition_is_empty();
		case 'isNotEmpty':
			return m.datastores_filter_condition_is_not_empty();
	}
}

/**
 * The `%` pattern a contains operator sends. The engine speaks LIKE, so a
 * value without a wildcard is wrapped as a substring match; a value that
 * already carries `%` or `_` is the reader's own pattern and goes as written.
 */
export function containsPattern(raw: string): string {
	return /[%_]/.test(raw) ? raw : `%${raw}%`;
}

/** The kinds whose typed value the API compares, so a row's text is coerced first. */
const TYPED_KINDS = [...ORDERED_KINDS, 'boolean', 'options', 'json'];

export type CompiledRows = { ok: true; conditions: ApiFilterCondition[] } | { ok: false; error: string };

/**
 * Turns the filter bar's rows into API conditions, refusing the first row
 * whose value does not fit its column. A row whose column has gone (renamed
 * or dropped under the reader) is skipped rather than sent, because the
 * server would refuse the whole query for it.
 */
export function compileRows(rows: readonly FilterRow[], columns: readonly GridColumn[]): CompiledRows {
	const conditions: ApiFilterCondition[] = [];
	for (const row of rows) {
		const column = columns.find((candidate) => candidate.name === row.column);
		if (!column) continue;
		if (!conditionsFor(column).includes(row.condition)) {
			return { ok: false, error: m.datastores_filter_condition_unsupported({ column: column.name }) };
		}
		if (!needsValue(row.condition)) {
			conditions.push({ columnName: column.name, condition: row.condition });
			continue;
		}
		if (row.condition === 'like' || row.condition === 'ilike') {
			conditions.push({ columnName: column.name, condition: row.condition, value: containsPattern(row.value) });
			continue;
		}
		const kind = columnKind(column);
		if (TYPED_KINDS.includes(kind)) {
			const coerced = coerceValue(kind, column.name, row.value, column.options ?? []);
			if (!coerced.ok) return { ok: false, error: coerced.error };
			// The system id binds as an integer server-side; a fractional id
			// matches nothing, and the number it was typed as says so.
			conditions.push({ columnName: column.name, condition: row.condition, value: coerced.value });
			continue;
		}
		conditions.push({ columnName: column.name, condition: row.condition, value: row.value });
	}
	return { ok: true, conditions };
}

/**
 * The search box as conditions: an `ilike` substring match on every text
 * column, joined by OR. A table with no text column searches every user
 * column that takes a pattern instead (see patternMatchable), as the
 * dashboard always has.
 */
export function searchConditions(search: string, columns: readonly GridColumn[]): ApiFilterCondition[] {
	const trimmed = search.trim();
	if (!trimmed) return [];
	const users = columns.filter((column) => !column.system);
	const text = users.filter((column) => column.type === 'text' || column.type === 'string');
	const targets = text.length > 0 ? text : users.filter((column) => patternMatchable(column.type));
	return targets.map((column) => ({ columnName: column.name, condition: 'ilike', value: `%${trimmed}%` }));
}

/**
 * The applied conditions whose column the table still has. A condition on a
 * column renamed or dropped since it was applied would make the server refuse
 * the whole query ("unknown column"), leaving the grid with no rows at all,
 * so it is dropped instead — as the sort falls back to id order and the
 * filter bar skips such a row on Apply. Column names compare as the server
 * compares them, case-insensitively.
 */
export function liveConditions(conditions: readonly ApiFilterCondition[], columns: readonly GridColumn[]): ApiFilterCondition[] {
	const names = new Set(columns.map((column) => column.name.toLowerCase()));
	return conditions.filter((condition) => names.has(condition.columnName.toLowerCase()));
}

/**
 * The one filter the grid sends: the reader's conditions joined by their
 * match, AND the search group. Null when nothing filters, so the request
 * carries no filter at all.
 */
export function gridFilter(match: FilterMatch, conditions: ApiFilterCondition[], search: ApiFilterCondition[]): ApiFilter | null {
	if (conditions.length === 0 && search.length === 0) return null;
	if (search.length === 0) return { type: match, filters: conditions };
	if (conditions.length === 0) return { type: 'or', filters: search };
	return {
		type: 'and',
		filters: [],
		groups: [
			{ type: match, filters: conditions },
			{ type: 'or', filters: search }
		]
	};
}

/** The `filter` query parameter, or nothing when the grid is unfiltered. */
export function filterParam(filter: ApiFilter | null): { filter?: string } {
	return filter ? { filter: JSON.stringify(filter) } : {};
}

/** A new condition row on the first column, with that column's first operator. */
export function newFilterRow(id: number, columns: readonly GridColumn[]): FilterRow {
	const column = columns.find((candidate) => !candidate.system) ?? columns[0];
	const condition = column ? conditionsFor(column)[0] : 'eq';
	return { id, column: column?.name ?? '', condition, value: '' };
}

/** A row moved to another column keeps its operator only when the new column takes it. */
export function retargetRow(row: FilterRow, column: GridColumn): FilterRow {
	const allowed = conditionsFor(column);
	return { ...row, column: column.name, condition: allowed.includes(row.condition) ? row.condition : allowed[0] };
}
