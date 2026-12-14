import { describe, expect, it } from 'vitest';

import {
	COLUMN_TYPES,
	cellButtonLabel,
	cellHover,
	cellText,
	coerceValue,
	columnNameProblem,
	displayType,
	gridColumns,
	isSystemColumn,
	wireType
} from './columns';
import { formatTimestamp } from '#lib/workflow-editor/execution.js';

describe('isSystemColumn', () => {
	it.each([['id'], ['createdAt'], ['updatedAt']])('treats %s as system', (name) => {
		expect(isSystemColumn(name)).toBe(true);
	});

	it('treats user columns as non-system', () => {
		expect(isSystemColumn('title')).toBe(false);
	});
});

describe('the add-column vocabulary', () => {
	it('offers the four n8n types verbatim', () => {
		expect([...COLUMN_TYPES]).toEqual(['string', 'number', 'boolean', 'datetime']);
	});

	it('maps the wire date to the datetime dialog label and back', () => {
		expect(displayType('date')).toBe('datetime');
		expect(wireType('datetime')).toBe('date');
		expect(displayType('string')).toBe('string');
	});
});

describe('gridColumns', () => {
	it('renders id, then user columns, then the timestamps', () => {
		const headers = gridColumns([
			{ name: 'title', type: 'string' },
			{ name: 'score', type: 'number' }
		]);

		expect(headers.map((column) => column.name)).toEqual([
			'id',
			'title',
			'score',
			'createdAt',
			'updatedAt'
		]);
	});

	it('carries the unique flag on the user columns that have it', () => {
		const headers = gridColumns([
			{ name: 'email', type: 'string', unique: true },
			{ name: 'tier', type: 'string' }
		]);

		expect(headers.filter((column) => column.unique).map((column) => column.name)).toEqual(['email']);
		expect(headers.find((column) => column.name === 'tier')).not.toHaveProperty('unique');
	});

	it('marks only the pinned columns as system', () => {
		const headers = gridColumns([{ name: 'title', type: 'string' }]);

		expect(headers.filter((column) => column.system).map((column) => column.name)).toEqual([
			'id',
			'createdAt',
			'updatedAt'
		]);
	});

	it('keeps a catalogue echo of a system name out of the user section', () => {
		const headers = gridColumns([{ name: 'id', type: 'number' }]);

		expect(headers.map((column) => column.name)).toEqual(['id', 'createdAt', 'updatedAt']);
	});
});

describe('coerceValue', () => {
	it('parses numbers and refuses text', () => {
		expect(coerceValue('number', 'score', '3')).toEqual({ ok: true, value: 3 });
		expect(coerceValue('number', 'score', 'abc')).toEqual({
			ok: false,
			error: 'score needs a number.'
		});
	});

	it('parses booleans and refuses anything else', () => {
		expect(coerceValue('boolean', 'flag', 'true')).toEqual({ ok: true, value: true });
		expect(coerceValue('boolean', 'flag', '0')).toEqual({ ok: true, value: false });
		expect(coerceValue('boolean', 'flag', 'maybe')).toEqual({
			ok: false,
			error: 'flag needs true or false.'
		});
	});

	it('normalises datetimes to ISO and refuses blanks', () => {
		const parsed = coerceValue('datetime', 'happened', '2026-09-06T10:00:00Z');
		expect(parsed).toEqual({ ok: true, value: '2026-09-06T10:00:00.000Z' });
		expect(coerceValue('date', 'happened', '')).toEqual({
			ok: false,
			error: 'happened needs a date and time.'
		});
	});

	it('passes strings through untouched', () => {
		expect(coerceValue('string', 'title', '  hello  ')).toEqual({ ok: true, value: '  hello  ' });
	});
});

describe('cellButtonLabel', () => {
	it("an editable cell's name carries the value it shows", () => {
		expect(
			cellButtonLabel({ column: 'email', system: false, rowID: '1', text: 'a@b.co', empty: false })
		).toBe('Edit email in row 1: a@b.co');
	});

	it('an editable empty cell names its column and row and says Null', () => {
		expect(
			cellButtonLabel({ column: 'email', system: false, rowID: '1', text: '', empty: true })
		).toBe('Edit email in row 1: Null');
	});

	it('a system cell names the column and its value, and says so when empty', () => {
		expect(
			cellButtonLabel({
				column: 'createdAt',
				system: true,
				rowID: '1',
				text: 'Sep 20, 03:16:51 PM',
				empty: false
			})
		).toBe('createdAt Sep 20, 03:16:51 PM');
		expect(
			cellButtonLabel({ column: 'id', system: true, rowID: '1', text: '', empty: true })
		).toBe('id is empty');
	});

	it('the name of a cell a user can act on always contains the text it shows', () => {
		// Anything the grid renders is a value a user may need to read or
		// speak, so it survives into the name - including text that happens to
		// look like the name itself.
		for (const text of ['  padded  ', 'ada lovelace', 'x'.repeat(80), 'Edit email in row 1']) {
			expect(
				cellButtonLabel({ column: 'email', system: false, rowID: '7', text, empty: false })
			).toContain(text);
		}
	});
});

describe('cellText and cellHover', () => {
	const signedUp = { name: 'signed_up', type: 'date', system: false };
	const createdAt = { name: 'createdAt', type: '', system: true };
	const email = { name: 'email', type: 'string', system: false };
	const iso = '2026-09-01T03:00:00Z';

	it('formats a user datetime column exactly like the system timestamps', () => {
		expect(cellText(iso, signedUp)).toBe(formatTimestamp(iso));
		expect(cellText(iso, signedUp)).toBe(cellText(iso, createdAt));
		expect(cellText(iso, signedUp)).not.toBe(iso);
	});

	it('keeps the ISO instant for the hover on every date column', () => {
		expect(cellHover(iso, signedUp)).toBe(iso);
		expect(cellHover(iso, createdAt)).toBe(iso);
	});

	it('leaves other columns as their text', () => {
		expect(cellText('a@example.com', email)).toBe('a@example.com');
		expect(cellHover('a@example.com', email)).toBe('a@example.com');
		expect(cellText(42, { name: 'score', type: 'number', system: false })).toBe('42');
	});

	it('shows a date cell it cannot parse as written rather than as unknown', () => {
		expect(cellText('not a date', signedUp)).toBe('not a date');
	});

	it('renders an empty cell as empty text', () => {
		expect(cellText(null, signedUp)).toBe('');
		expect(cellText(undefined, email)).toBe('');
	});
});

// The engine's rule (internal/datastore/idents.go), said before the request:
// its own table of refused names is TestInvalidColumnNamesAreRefusedBeforeAnySQL.
describe('columnNameProblem', () => {
	const existing = ['email', 'Title'];

	it.each([['score'], ['a'], ['full_name'], ['Q3_total'], ['z'.repeat(63)]])('takes %s', (name) => {
		expect(columnNameProblem(name, existing)).toBeNull();
	});

	it('asks for a name when there is none', () => {
		expect(columnNameProblem('', existing)).toBe('Give this column a name.');
	});

	// The part of the rule that was broken, in words: the hint under the field
	// states the whole rule, and a pattern is not something a person can act on.
	it.each([
		['full name', 'Use only letters, digits and underscores, with no spaces.'],
		['a-b', 'Use only letters, digits and underscores, with no spaces.'],
		['a"b', 'Use only letters, digits and underscores, with no spaces.'],
		['naïve', 'Use only letters, digits and underscores, with no spaces.'],
		['1abc', 'Start the name with a letter.'],
		['_abc', 'Start the name with a letter.'],
		['z'.repeat(64), 'Use 63 characters or fewer.']
	])('says what is wrong with %s', (name, problem) => {
		expect(columnNameProblem(name, existing)).toBe(problem);
	});

	it.each([['id'], ['ID'], ['createdAt'], ['UPDATEDAT'], ['dryRunState']])('refuses the reserved name %s', (name) => {
		expect(columnNameProblem(name, existing)).toContain('reserved');
	});

	// An exact repeat and a clash of case are both a name the table has; the
	// message names the column that is in the way, as it is written.
	it.each([['email', 'email'], ['EMAIL', 'email'], ['title', 'Title']])('refuses %s, which the table has as %s', (name, holder) => {
		expect(columnNameProblem(name, existing)).toBe(`This table already has a column named “${holder}”. Choose another name.`);
	});

	it('lets a rename change only the case of its own column', () => {
		expect(columnNameProblem('Email', ['Title'])).toBeNull();
	});
});
