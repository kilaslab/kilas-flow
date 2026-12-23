import { afterEach, describe, expect, it } from 'vitest';

import {
	COLUMN_TYPES,
	cellButtonLabel,
	cellDraft,
	cellHover,
	cellText,
	coerceValue,
	columnBadges,
	columnFormFields,
	columnNameProblem,
	suggestedColumnName,
	columnSpec,
	columnTitle,
	displayType,
	figures,
	fileCell,
	formatFileSize,
	gridColumns,
	isSystemColumn,
	parseAccept,
	parseOptions,
	rowInputKind,
	shortCellText,
	sortable,
	typedCell,
	uniqueAllowed,
	wireType,
	type ColumnForm
} from './columns';
import { setLocale } from '#lib/i18n/locale.svelte.js';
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
	it('offers the four n8n types verbatim, first, then the typed columns', () => {
		expect([...COLUMN_TYPES].slice(0, 4)).toEqual(['string', 'number', 'boolean', 'datetime']);
		expect([...COLUMN_TYPES].slice(4)).toEqual(['integer', 'decimal', 'dateOnly', 'options', 'json', 'reference', 'file']);
	});

	it('maps only datetime between the label and the wire', () => {
		expect(wireType('dateOnly')).toBe('dateOnly');
		expect(displayType('dateOnly')).toBe('dateOnly');
	});

	it('maps the wire date to the datetime dialog label and back', () => {
		expect(displayType('date')).toBe('datetime');
		expect(wireType('datetime')).toBe('date');
		expect(displayType('string')).toBe('string');
	});
});

describe('cellDraft', () => {
	const column = (type: string) => ({ name: 'value', type, system: false });

	it('gives a datetime in the reader’s clock, and coerceValue reads the same instant back', () => {
		for (const instant of [new Date(2026, 4, 12, 8, 5), new Date(2026, 4, 12, 23, 59, 7)]) {
			const draft = cellDraft(instant.toISOString(), column('date'));
			expect(draft).toBe(instant.getSeconds() === 0 ? '2026-05-12T08:05' : '2026-05-12T23:59:07');
			expect(coerceValue('date', 'value', draft)).toEqual({ ok: true, value: instant.toISOString() });
		}
	});

	it('gives every other value as it is stored', () => {
		expect(cellDraft('2026-05-12', column('dateOnly'))).toBe('2026-05-12');
		expect(cellDraft(true, column('boolean'))).toBe('true');
		expect(cellDraft(12.5, column('number'))).toBe('12.5');
		expect(cellDraft({ a: [1] }, column('json'))).toBe('{"a":[1]}');
		expect(cellDraft(null, column('string'))).toBe('');
		// A stored date that is none stays as it is, for the reader to mend.
		expect(cellDraft('soon', column('date'))).toBe('soon');
	});

	it('sets figures to the right, but not the ids a reference holds', () => {
		expect(['number', 'integer', 'decimal', 'reference', 'string', 'date'].filter((type) => figures(column(type)))).toEqual(['number', 'integer', 'decimal']);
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

describe('coerceValue for the typed columns', () => {
	it('takes a whole number for integer and refuses a fraction or one past 2^53', () => {
		expect(coerceValue('integer', 'qty', ' 42 ')).toEqual({ ok: true, value: 42 });
		expect(coerceValue('integer', 'qty', '-3')).toEqual({ ok: true, value: -3 });
		expect(coerceValue('integer', 'qty', '1.5').ok).toBe(false);
		expect(coerceValue('integer', 'qty', '9007199254740993').ok).toBe(false);
	});

	it('takes a row id from 1 for reference', () => {
		expect(coerceValue('reference', 'owner', '7')).toEqual({ ok: true, value: 7 });
		expect(coerceValue('reference', 'owner', '0').ok).toBe(false);
	});

	it('keeps a decimal as the text typed so no digit is rounded', () => {
		expect(coerceValue('decimal', 'price', '0.1000000000000000000001')).toEqual({ ok: true, value: '0.1000000000000000000001' });
		expect(coerceValue('decimal', 'price', '1e3')).toEqual({ ok: true, value: '1e3' });
		expect(coerceValue('decimal', 'price', '1.2.3').ok).toBe(false);
		expect(coerceValue('decimal', 'price', 'abc').ok).toBe(false);
	});

	it('takes a calendar day as written and refuses a day the calendar lacks', () => {
		expect(coerceValue('dateOnly', 'due', '2026-12-15')).toEqual({ ok: true, value: '2026-12-15' });
		expect(coerceValue('dateOnly', 'due', '2026-02-30').ok).toBe(false);
		expect(coerceValue('dateOnly', 'due', '15/12/2026').ok).toBe(false);
	});

	it('takes only an allowed value for options, exactly', () => {
		expect(coerceValue('options', 'stage', 'done', ['todo', 'done'])).toEqual({ ok: true, value: 'done' });
		const refused = coerceValue('options', 'stage', 'Done', ['todo', 'done']);
		expect(refused.ok).toBe(false);
		if (!refused.ok) expect(refused.error).toContain('stage');
	});

	it('parses json and refuses text that is not', () => {
		expect(coerceValue('json', 'meta', '{"a":[1,2]}')).toEqual({ ok: true, value: { a: [1, 2] } });
		expect(coerceValue('json', 'meta', '"text"')).toEqual({ ok: true, value: 'text' });
		expect(coerceValue('json', 'meta', '{oops').ok).toBe(false);
	});
});

describe('uniqueAllowed', () => {
	it.each([['boolean', false], ['json', false], ['file', false], ['string', true], ['integer', true], ['options', true]])('%s → %s', (type, allowed) => {
		expect(uniqueAllowed(type)).toBe(allowed);
	});
});

describe('columnSpec', () => {
	const form = (overrides: Partial<ColumnForm>): ColumnForm => ({
		name: 'stage',
		type: 'string',
		unique: false,
		required: false,
		defaultText: '',
		optionsText: '',
		references: '',
		...overrides
	});

	it('reads one allowed value per line and coerces the default against them', () => {
		expect(parseOptions('todo\n\n  done \r\nlater')).toEqual(['todo', 'done', 'later']);
		const result = columnSpec(form({ type: 'options', optionsText: 'todo\ndone', defaultText: 'todo', required: true }));
		expect(result).toEqual({
			ok: true,
			value: { name: 'stage', type: 'options', required: true, options: ['todo', 'done'], default: 'todo' }
		});
	});

	it('names the field to fix', () => {
		expect(columnSpec(form({ type: 'options' }))).toMatchObject({ ok: false, field: 'options' });
		expect(columnSpec(form({ type: 'options', optionsText: 'a\na' }))).toMatchObject({ ok: false, field: 'options' });
		expect(columnSpec(form({ type: 'reference' }))).toMatchObject({ ok: false, field: 'references' });
		expect(columnSpec(form({ type: 'integer', defaultText: '1.5' }))).toMatchObject({ ok: false, field: 'default' });
	});

	it('sends the wire type, and leaves out what the type does not take', () => {
		expect(columnSpec(form({ type: 'datetime', unique: true }))).toEqual({ ok: true, value: { name: 'stage', type: 'date', unique: true } });
		expect(columnSpec(form({ type: 'json', unique: true }))).toEqual({ ok: true, value: { name: 'stage', type: 'json' } });
		expect(columnSpec(form({ type: 'reference', references: 'datastore_1', defaultText: '3' }))).toEqual({
			ok: true,
			value: { name: 'stage', type: 'reference', references: 'datastore_1' }
		});
		expect(columnSpec(form({ type: 'decimal', defaultText: '9.90' }))).toEqual({ ok: true, value: { name: 'stage', type: 'decimal', default: '9.90' } });
	});

	it('sends a file column with only its accepted types: no default, unique or required flag', () => {
		expect(columnSpec(form({ type: 'file', unique: true, required: true, defaultText: 'x' }))).toEqual({
			ok: true,
			value: { name: 'stage', type: 'file' }
		});
		expect(columnSpec(form({ type: 'file', acceptText: 'Application/PDF, image/*\n\nimage/*' }))).toEqual({
			ok: true,
			value: { name: 'stage', type: 'file', accept: ['application/pdf', 'image/*'] }
		});
	});

	it('refuses more accepted types than the engine takes', () => {
		const many = Array.from({ length: 51 }, (_, index) => `application/x-${index}`).join('\n');
		expect(columnSpec(form({ type: 'file', acceptText: many }))).toMatchObject({ ok: false, field: 'accept' });
		expect(columnSpec(form({ type: 'file', acceptText: many.split('\n').slice(0, 50).join('\n') })).ok).toBe(true);
	});

	it('leaves accepted types off every other type', () => {
		expect(columnSpec(form({ type: 'string', acceptText: 'image/*' }))).toEqual({ ok: true, value: { name: 'stage', type: 'string' } });
	});
});

describe('parseAccept', () => {
	it('splits on lines and commas, lower-cases, and drops blanks and repeats', () => {
		expect(parseAccept(' image/PNG ,\r\ntext/csv,,image/png\n')).toEqual(['image/png', 'text/csv']);
		expect(parseAccept('')).toEqual([]);
	});
});

describe('file cells', () => {
	const column = { name: 'scan', type: 'file', system: false };
	const meta = { id: 'file_00000000-0000-0000-0000-000000000000', name: 'scan.pdf', size: 2048, mimeType: 'application/pdf', sha256: 'ab' };

	it('reads the metadata a file cell holds', () => {
		expect(fileCell(meta)).toEqual(meta);
		expect(fileCell({ id: meta.id, name: 'x' })).toEqual({ id: meta.id, name: 'x', size: 0, mimeType: '', sha256: '' });
	});

	it('reads nothing from a value that is not a file', () => {
		for (const value of [null, undefined, 'scan.pdf', 3, [meta], { name: 'no id' }, { id: 1, name: 'x' }]) {
			expect(fileCell(value)).toBeNull();
		}
	});

	it('shows the name in the grid and the type and size on hover', () => {
		expect(cellText(meta, column)).toBe('scan.pdf');
		expect(cellHover(meta, column)).toBe('scan.pdf (application/pdf, 2 KB)');
		expect(cellText(null, column)).toBe('');
	});

	it('shows a cell the server could not read as a file as its text', () => {
		expect(cellText('not metadata', column)).toBe('not metadata');
		expect(cellHover('not metadata', column)).toBe('not metadata');
	});

	it('is never typed: the grid and the row dialog leave it to upload', () => {
		expect(typedCell('file')).toBe(false);
		expect(typedCell('string')).toBe(true);
		expect(typedCell('json')).toBe(true);
	});

	it.each([
		[0, '0 B'],
		[1023, '1023 B'],
		[1024, '1 KB'],
		[1536, '1.5 KB'],
		[10 * 1024 * 1024, '10 MB'],
		[5 * 1024 ** 4, '5 TB']
	])('formats %d bytes as %s', (bytes, text) => {
		expect(formatFileSize(bytes)).toBe(text);
	});
});

describe('cellText for a json column', () => {
	it('shows the document as JSON', () => {
		const column = { name: 'meta', type: 'json', system: false };
		expect(cellText({ a: [1] }, column)).toBe('{"a":[1]}');
		expect(cellText('text', column)).toBe('"text"');
	});
});

describe('columnFormFields', () => {
	it('shows the allowed values only for an options column', () => {
		for (const label of COLUMN_TYPES) expect(columnFormFields(label).options, label).toBe(label === 'options');
	});

	it('shows the table picker only for a reference column, which takes no default', () => {
		for (const label of COLUMN_TYPES) {
			const fields = columnFormFields(label);
			expect(fields.references, label).toBe(label === 'reference');
			expect(fields.default, label).toBe(label !== 'reference' && label !== 'file');
		}
	});

	it('gives a file column its accepted types and no default, Required or Unique', () => {
		expect(columnFormFields('file')).toEqual({ options: false, references: false, default: false, unique: false, required: false, accept: true });
		for (const label of COLUMN_TYPES) {
			expect(columnFormFields(label).accept, label).toBe(label === 'file');
			expect(columnFormFields(label).required, label).toBe(label !== 'file');
		}
	});

	it('hides the Unique box for boolean and json, and reads datetime as the wire date', () => {
		expect(columnFormFields('boolean').unique).toBe(false);
		expect(columnFormFields('json').unique).toBe(false);
		expect(columnFormFields('datetime')).toEqual({ options: false, references: false, default: true, unique: true, required: true, accept: false });
	});
});

describe('columnBadges', () => {
	it('puts Required before Unique on a user column', () => {
		expect(columnBadges({ name: 'sku', type: 'string', system: false, required: true, unique: true })).toEqual(['required', 'unique']);
		expect(columnBadges({ name: 'sku', type: 'string', system: false, required: true })).toEqual(['required']);
		expect(columnBadges({ name: 'sku', type: 'string', system: false })).toEqual([]);
	});

	it('gives a system column none', () => {
		expect(columnBadges({ name: 'id', type: '', system: true, required: true })).toEqual([]);
	});

	it('reads required off the catalogue through gridColumns', () => {
		const [, column] = gridColumns([{ name: 'title', type: 'string', required: true }]);
		expect(columnBadges(column)).toEqual(['required']);
	});
});

describe('rowInputKind', () => {
	it('gives each wire type its Add row input', () => {
		expect(rowInputKind('boolean')).toBe('boolean');
		expect(rowInputKind('date')).toBe('datetime');
		expect(rowInputKind('number')).toBe('number');
		expect(rowInputKind('integer')).toBe('number');
		expect(rowInputKind('reference')).toBe('number');
		expect(rowInputKind('dateOnly')).toBe('dateOnly');
		expect(rowInputKind('options')).toBe('options');
		expect(rowInputKind('json')).toBe('json');
		expect(rowInputKind('decimal')).toBe('decimal');
		expect(rowInputKind('string')).toBe('text');
		expect(rowInputKind('text')).toBe('text');
	});
});

describe('sortable', () => {
	it('refuses the types the engine will not sort on: file and json', () => {
		expect(sortable('file')).toBe(false);
		expect(sortable('json')).toBe(false);
		for (const type of ['', 'string', 'number', 'boolean', 'date', 'integer', 'decimal', 'dateOnly', 'options', 'reference']) {
			expect(sortable(type), type).toBe(true);
		}
	});
});

it('reads a yes or no as either language shows it, and refuses anything else', () => {
	expect(['true', 'Yes', 'Ya', '1'].map((text) => coerceValue('boolean', 'Aktif', text))).toEqual(Array(4).fill({ ok: true, value: true }));
	expect(['false', 'No', 'Tidak', '0'].map((text) => coerceValue('boolean', 'Aktif', text))).toEqual(Array(4).fill({ ok: true, value: false }));
	expect(coerceValue('boolean', 'Aktif', 'mungkin').ok).toBe(false);
});

describe('a table its reader did not build', () => {
	afterEach(() => setLocale('en'));
	const column = (name: string, type = 'string') => gridColumns([{ name, type } as never]).find((entry) => entry.name === name)!;

	it('reads a column name as a title', () => {
		expect(columnTitle({ name: 'tanggal_lahir' })).toBe('Tanggal lahir');
		expect(columnTitle({ name: 'Email' })).toBe('Email');
		expect(columnTitle({ name: '_' })).toBe('_');
	});

	it('names the system columns in the reader\'s language', () => {
		expect(['id', 'createdAt', 'updatedAt'].map((name) => columnTitle({ name }))).toEqual(['ID', 'Created', 'Updated']);
		setLocale('id');
		expect(['id', 'createdAt', 'updatedAt'].map((name) => columnTitle({ name }))).toEqual(['ID', 'Dibuat', 'Diubah']);
	});

	it('cuts an identifier and writes a day out, and the hover keeps both whole', () => {
		const id = '0a69f999-8fac-4e9c-a221-aab012345678';
		setLocale('id');
		expect(shortCellText(id, column('percakapan'))).toBe('0a69f999…');
		expect(cellHover(id, column('percakapan'))).toBe(id);
		expect(shortCellText('2001-05-12', column('lahir', 'dateOnly'))).toBe('12 Mei 2001');
		expect(cellHover('2001-05-12', column('lahir', 'dateOnly'))).toBe('2001-05-12');
		expect(shortCellText('2001-05-12', column('catatan'))).toBe('2001-05-12');
		expect([true, false].map((value) => shortCellText(value, column('aktif', 'boolean')))).toEqual(['Ya', 'Tidak']);
		expect(shortCellText('REG-0001', column('nomor'))).toBe('REG-0001');
	});
});

describe('suggestedColumnName', () => {
	it('turns a name as people write it into one a column can have', () => {
		expect(suggestedColumnName('Nama lengkap', [])).toBe('nama_lengkap');
		expect(suggestedColumnName('  Prénom (client) ', [])).toBe('prenom_client');
		expect(suggestedColumnName('2nd e-mail', [])).toBe('nd_e_mail');
	});

	it('offers nothing where there is nothing to fix or to offer', () => {
		expect(suggestedColumnName('email', [])).toBeNull();
		expect(suggestedColumnName('', [])).toBeNull();
		expect(suggestedColumnName('東京', [])).toBeNull();
		expect(suggestedColumnName('Full name', ['full_name'])).toBeNull();
	});
});
