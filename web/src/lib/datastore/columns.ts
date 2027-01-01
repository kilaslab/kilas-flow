import { currentLocale } from '#lib/i18n/locale.svelte.js';
import * as m from '#lib/paraglide/messages.js';
import type { DatastoreColumnResource } from '#lib/api/generated/models/index.js';
import { formatDay, formatTimestamp } from '#lib/workflow-editor/run-words.js';

/**
 * The datastore grid's column model.
 *
 * A fresh datastore already carries the three system columns `id`,
 * `createdAt` and `updatedAt` (design-refs/n8n-v2 shot 20); user columns
 * render between `id` and the timestamps after reload (shot 23). The grid
 * here is the shared table primitive, not AG Grid: KilasFlow has no grid
 * library, and one page does not justify vendoring one (shot 24). Header
 * rename is therefore an inline input swap rather than AG Grid's
 * `inline-editable-area`.
 */

/** Every datastore carries these before any user column exists. */
export const SYSTEM_COLUMNS = ['id', 'createdAt', 'updatedAt'] as const;

/**
 * The add-column types. The first four are verbatim from the n8n dropdown
 * (shot 22): `string`, `number`, `boolean`, `datetime`; the rest are the
 * typed columns KilasFlow adds (FEAT-z90r5a), after them so an n8n user finds
 * the dropdown they know at the top. `datetime` is the dialog label; the wire
 * carries `date` and the server normalises the alias, so this module maps
 * between the two at exactly one boundary.
 */
export const COLUMN_TYPES = [
	'string',
	'number',
	'boolean',
	'datetime',
	'integer',
	'decimal',
	'dateOnly',
	'options',
	'json',
	'reference',
	'file'
] as const;

export type ColumnTypeLabel = (typeof COLUMN_TYPES)[number];

const TYPE_NAMES: Record<ColumnTypeLabel, () => string> = {
	string: m.datastores_type_string,
	number: m.datastores_type_number,
	boolean: m.datastores_type_boolean,
	datetime: m.datastores_type_datetime,
	integer: m.datastores_type_integer,
	decimal: m.datastores_type_decimal,
	dateOnly: m.datastores_type_date_only,
	options: m.datastores_type_options,
	json: m.datastores_type_json,
	reference: m.datastores_type_reference,
	file: m.datastores_type_file
};

/** The most allowed values an options column takes (internal/datastore MaxColumnOptions). */
export const MAX_COLUMN_OPTIONS = 100;

/** The most accepted types a file column takes (internal/datastore MaxFileAcceptTypes). */
export const MAX_FILE_ACCEPT_TYPES = 50;

/**
 * What a file cell holds on the wire: the file's metadata, never its bytes
 * (internal/datastore FileMeta). The bytes are read through the cell's own
 * download endpoint.
 */
export interface FileCell {
	id: string;
	name: string;
	size: number;
	mimeType: string;
	sha256: string;
}

/**
 * The metadata a file cell holds, or null when the value is not one: an
 * empty cell, or a cell whose stored text the server could not read as a
 * file (it answers such a cell as its raw text, and that opens nothing).
 */
export function fileCell(value: unknown): FileCell | null {
	if (value === null || typeof value !== 'object' || Array.isArray(value)) return null;
	const candidate = value as Record<string, unknown>;
	if (typeof candidate.id !== 'string' || typeof candidate.name !== 'string') return null;
	return {
		id: candidate.id,
		name: candidate.name,
		size: typeof candidate.size === 'number' ? candidate.size : 0,
		mimeType: typeof candidate.mimeType === 'string' ? candidate.mimeType : '',
		sha256: typeof candidate.sha256 === 'string' ? candidate.sha256 : ''
	};
}

/** A byte count as a reader says it: 512 B, 1.5 KB, 10 MB (powers of 1024). */
export function formatFileSize(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes < 1024) return `${Math.max(0, Math.trunc(bytes || 0))} B`;
	const units = ['KB', 'MB', 'GB', 'TB'];
	let value = bytes / 1024;
	let unit = 0;
	while (value >= 1024 && unit < units.length - 1) {
		value /= 1024;
		unit++;
	}
	return `${value >= 10 ? Math.round(value) : Math.round(value * 10) / 10} ${units[unit]}`;
}

export interface GridColumn {
	name: string;
	/** The wire type (`date`, not `datetime`) for user columns; '' for system ones the catalogue never names. */
	type: string;
	system: boolean;
	/** Set only on a user column that refuses repeated values. */
	unique?: boolean;
	/** Set only on a user column every row must fill. */
	required?: boolean;
	/** An options column's allowed values. */
	options?: string[];
}

export function isSystemColumn(name: string): boolean {
	return (SYSTEM_COLUMNS as readonly string[]).includes(name);
}

/** The dialog label for a wire type: the catalogue stores `date`. */
export function displayType(wire: string): string {
	return wire === 'date' ? 'datetime' : wire;
}

/** A column type in everyday words; the name the API and workflows use for it stays beside it where it is chosen. */
export function typeName(wire: string): string {
	return TYPE_NAMES[displayType(wire) as ColumnTypeLabel]?.() ?? displayType(wire);
}

/** The wire value for a dialog label: the UI offers `datetime`. */
export function wireType(label: string): string {
	return label === 'datetime' ? 'date' : label;
}

/**
 * The grid's header row: `id`, then the catalogue's user columns in order,
 * then the timestamps. Unknown system columns keep their catalogue position;
 * only the three known ones are pinned, so a future system column cannot
 * silently land in the user section.
 */
export function gridColumns(userColumns: DatastoreColumnResource[]): GridColumn[] {
	const users = userColumns.filter((column) => !isSystemColumn(column.name));
	return [
		{ name: 'id', type: '', system: true },
		...users.map((column) => ({
			name: column.name,
			type: column.type,
			system: false,
			...(column.unique ? { unique: true } : {}),
			...(column.required ? { required: true } : {}),
			...(column.options && column.options.length > 0 ? { options: column.options } : {})
		})),
		{ name: 'createdAt', type: '', system: true },
		{ name: 'updatedAt', type: '', system: true }
	];
}

/** True for the two system timestamps and for every user datetime column. */
function isDateColumn(column: GridColumn): boolean {
	if (column.system) return column.name === 'createdAt' || column.name === 'updatedAt';
	return column.type === 'date' || column.type === 'datetime';
}

/** The ISO instant a date cell holds, or null when the value is not one. */
function dateInstant(value: unknown, column: GridColumn): string | null {
	if (!isDateColumn(column) || typeof value !== 'string') return null;
	return Number.isNaN(Date.parse(value)) ? null : value;
}

/**
 * The text a grid cell shows. A user datetime column renders through the same
 * helper as createdAt and updatedAt, so one row never mixes a localized
 * timestamp with a raw UTC ISO string; a date value that does not parse shows
 * as written rather than as "unknown".
 */
export function cellText(value: unknown, column: GridColumn, locale?: string): string {
	if (value === null || value === undefined) return '';
	// A file cell shows the file's name, not the metadata document behind it.
	if (column.type === 'file') return fileCell(value)?.name ?? (typeof value === 'string' ? value : JSON.stringify(value));
	// A json cell holds a document; its text is the JSON, never "[object Object]".
	if (column.type === 'json' || (typeof value === 'object' && !(value instanceof Date))) return JSON.stringify(value);
	const instant = dateInstant(value, column);
	return instant === null ? String(value) : formatTimestamp(instant, locale);
}

/**
 * A column's name as a title, for a table its reader did not build:
 * `tanggal_lahir` reads "Tanggal lahir", and the two timestamps every table
 * carries are named in the reader's language.
 */
export function columnTitle(column: { name: string }): string {
	if (isSystemColumn(column.name)) {
		if (column.name === 'id') return 'ID';
		return column.name === 'createdAt' ? m.datastores_column_created() : m.datastores_column_updated();
	}
	const words = column.name.replace(/_+/g, ' ').trim();
	return words === '' ? column.name : words[0].toUpperCase() + words.slice(1);
}

const UUID = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

/**
 * cellText for the same reader: a yes or no and the dates in the language of
 * the headers, a calendar day written like the timestamps beside it, and an
 * identifier cut to what tells two apart. The hover still says the stored value.
 */
export function shortCellText(value: unknown, column: GridColumn): string {
	const locale = currentLocale();
	if (typeof value === 'boolean') return value ? m.datastores_yes() : m.datastores_no();
	const text = cellText(value, column, locale);
	if (UUID.test(text)) return `${text.slice(0, 8)}…`;
	return column.type === 'dateOnly' && calendarDayPattern.test(text) && calendarDay(text) ? formatDay(text, locale) : text;
}

const calendarDayPattern = /^\d{4}-\d{2}-\d{2}$/;

/** The text a grid cell shows on hover: the exact ISO instant for a date column. */
export function cellHover(value: unknown, column: GridColumn): string {
	const file = column.type === 'file' ? fileCell(value) : null;
	if (file) return `${file.name} (${file.mimeType || 'application/octet-stream'}, ${formatFileSize(file.size)})`;
	return dateInstant(value, column) ?? cellText(value, column);
}

/**
 * A stored value as its cell is edited. A json cell edits as its JSON, never
 * "[object Object]"; a datetime as the reader's own clock, the way the grid
 * shows it and a date field takes it, which coerceValue reads back as the same
 * instant; everything else as stored.
 */
export function cellDraft(value: unknown, column: GridColumn): string {
	if (value === null || value === undefined) return '';
	if (column.type === 'json') return cellText(value, column);
	const instant = dateInstant(value, column);
	if (instant === null) return String(value);
	const date = new Date(instant);
	const two = (part: number) => String(part).padStart(2, '0');
	const seconds = date.getSeconds();
	return `${String(date.getFullYear()).padStart(4, '0')}-${two(date.getMonth() + 1)}-${two(date.getDate())}T${two(date.getHours())}:${two(date.getMinutes())}${seconds === 0 ? '' : `:${two(seconds)}`}`;
}

/** Whether a column's values are figures, set to the right so their digits line up. */
export function figures(column: GridColumn): boolean {
	return column.type === 'number' || column.type === 'integer' || column.type === 'decimal';
}

export type CellLabelInput = {
	column: string;
	system: boolean;
	rowID: string;
	text: string;
	empty: boolean;
};

/**
 * The accessible name of a grid cell's button.
 *
 * It must contain the text the button shows (WCAG 2.5.3 Label in Name), so a
 * screen reader hears the value and voice control can speak it: df6c87c named
 * every editable cell `Edit <column> in row <id>` and the value disappeared
 * from the accessibility tree. The row is still named because an editable
 * cell's gesture needs the row it acts on.
 */
export function cellButtonLabel({ column, system, rowID, text, empty }: CellLabelInput): string {
	// The label carries the cell's visible value, because a name that replaces
	// it leaves a screen reader unable to hear what the cell holds (WCAG 2.5.3,
	// Label in Name). The prose comes from the catalog; the value never does.
	if (system) return empty ? m.datastores_cell_empty_aria({ column }) : `${column} ${text}`;
	const value = empty ? m.datastores_null() : text;
	return `${m.datastores_edit_cell_aria({ column, row: String(rowID) })}: ${value}`;
}

export type CoercedValue = { ok: true; value: unknown } | { ok: false; error: string };

/**
 * Coerces one row-editor string against the stored column type, because every
 * editor input produces a string while the API expects typed JSON. A numeric
 * column sent `"3"` matches nothing on SQLite and is rejected on PostgreSQL;
 * the failure surfaces as a correct-looking empty grid, so the refusal
 * happens here, in the dialog, naming the column.
 */
export function coerceValue(wire: string, column: string, raw: string, options: readonly string[] = []): CoercedValue {
	const text = raw.trim();
	switch (wire) {
		case 'number': {
			if (text === '') return { ok: false, error: m.datastores_column_needs_number({ column }) };
			const parsed = Number(text);
			if (!Number.isFinite(parsed))
				return { ok: false, error: m.datastores_column_needs_number({ column }) };
			return { ok: true, value: parsed };
		}
		case 'integer':
		case 'reference': {
			// A JSON number past 2^53 is not the integer it was typed as, so the
			// engine refuses it; so does this, before the request.
			const parsed = /^[+-]?\d+$/.test(text) ? Number(text) : Number.NaN;
			const ok = Number.isSafeInteger(parsed) && (wire === 'integer' || parsed >= 1);
			if (!ok)
				return {
					ok: false,
					error: wire === 'integer' ? m.datastores_column_needs_integer({ column }) : m.datastores_column_needs_reference({ column })
				};
			return { ok: true, value: parsed };
		}
		case 'decimal': {
			// Sent as text: a decimal's digits are exact on the server, and a
			// JavaScript number would round them before they left the browser.
			// The server's spelling (internal/datastore decimalPattern), exponent included.
			if (!/^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d{1,4})?$/.test(text))
				return { ok: false, error: m.datastores_column_needs_decimal({ column }) };
			return { ok: true, value: text };
		}
		case 'boolean': {
			if (/^(true|1|yes|ya)$/i.test(text)) return { ok: true, value: true };
			if (/^(false|0|no|tidak)$/i.test(text)) return { ok: true, value: false };
			return { ok: false, error: m.datastores_column_needs_boolean({ column }) };
		}
		case 'date':
		case 'datetime': {
			if (text === '') return { ok: false, error: m.datastores_column_needs_datetime({ column }) };
			const parsed = Date.parse(text);
			if (Number.isNaN(parsed))
				return { ok: false, error: m.datastores_column_needs_datetime({ column }) };
			return { ok: true, value: new Date(parsed).toISOString() };
		}
		case 'dateOnly': {
			// A calendar day stays the text typed: converting it through Date
			// would move it by the reader's time zone.
			if (!calendarDayPattern.test(text) || !calendarDay(text))
				return { ok: false, error: m.datastores_column_needs_date_only({ column }) };
			return { ok: true, value: text };
		}
		case 'options': {
			// Matched exactly, as the server matches: an option is a value, not a label.
			if (!options.includes(raw)) return { ok: false, error: m.datastores_column_needs_option({ column, options: options.join(', ') }) };
			return { ok: true, value: raw };
		}
		case 'json': {
			try {
				return { ok: true, value: JSON.parse(text) };
			} catch {
				return { ok: false, error: m.datastores_column_needs_json({ column }) };
			}
		}
		default:
			return { ok: true, value: raw };
	}
}

/** Whether YYYY-MM-DD names a day the calendar has (not 2026-02-30). */
function calendarDay(text: string): boolean {
	const [year, month, day] = text.split('-').map(Number);
	const date = new Date(Date.UTC(year, month - 1, day));
	return date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day;
}

/** Whether the engine takes a unique flag on a column of this type: not boolean, json or file. */
export function uniqueAllowed(type: string): boolean {
	return type !== 'boolean' && type !== 'json' && type !== 'file';
}

/**
 * Whether a column's cells are typed in the grid and the row dialog. A file
 * cell is not: its value is set by uploading a file to it, and the row
 * endpoints refuse one.
 */
export function typedCell(type: string): boolean {
	return type !== 'file';
}

/** Which of the Add column dialog's type-dependent fields show for a dialog label. */
export interface ColumnFormFields {
	/** The allowed values, one per line: an options column only. */
	options: boolean;
	/** The table it points into: a reference column only. */
	references: boolean;
	/** A default: every type but reference, which takes none. */
	default: boolean;
	/** The Unique box: every type the engine makes unique (uniqueAllowed). */
	unique: boolean;
	/** The Required box: every type but file, whose cells start empty and are filled by upload. */
	required: boolean;
	/** The accepted media types: a file column only. */
	accept: boolean;
}

/** The type-dependent fields the Add column dialog shows for a dialog label (`datetime`, not `date`). */
export function columnFormFields(label: string): ColumnFormFields {
	const wire = wireType(label);
	return {
		options: wire === 'options',
		references: wire === 'reference',
		// A file column takes no default: a file is uploaded to a row, never declared.
		default: wire !== 'reference' && wire !== 'file',
		unique: uniqueAllowed(wire),
		required: wire !== 'file',
		accept: wire === 'file'
	};
}

/**
 * Whether the grid may sort on a column of this type. The engine refuses a
 * sort on a file column (its text is metadata) and on a json column (two
 * documents have no order a person would expect), and a refused sort would
 * fail the whole row query, so the header offers none.
 */
export function sortable(type: string): boolean {
	return type !== 'file' && type !== 'json';
}

/** The badges a user column's header carries, in the order they show: Required before Unique. */
export function columnBadges(column: GridColumn): ('required' | 'unique')[] {
	if (column.system) return [];
	const badges: ('required' | 'unique')[] = [];
	if (column.required) badges.push('required');
	if (column.unique) badges.push('unique');
	return badges;
}

/** The Add row dialog's input for a column's wire type. */
export type RowInputKind = 'boolean' | 'datetime' | 'number' | 'dateOnly' | 'options' | 'json' | 'decimal' | 'text';

/**
 * Which input the Add row dialog gives a column. integer and reference share
 * the number input (stepped by 1), a calendar day gets a date picker rather
 * than a datetime one, an options column a select of its values, and a json
 * column a textarea; anything else, string included, is a plain text input.
 */
export function rowInputKind(wire: string): RowInputKind {
	switch (wire) {
		case 'boolean':
			return 'boolean';
		case 'date':
		case 'datetime':
			return 'datetime';
		case 'number':
		case 'integer':
		case 'reference':
			return 'number';
		case 'dateOnly':
		case 'options':
		case 'json':
		case 'decimal':
			return wire;
		default:
			return 'text';
	}
}

/** The fields of the Add column dialog, as typed. */
export interface ColumnForm {
	name: string;
	/** The dialog label (`datetime`, not `date`). */
	type: string;
	unique: boolean;
	required: boolean;
	/** The default as typed; empty for none. */
	defaultText: string;
	/** An options column's allowed values, one per line. */
	optionsText: string;
	/** The id of the data table a reference column points into. */
	references: string;
	/** A file column's accepted media types, one per line or comma-separated; empty for any. */
	acceptText?: string;
}

/** The add-column request body, wire-shaped. */
export interface ColumnSpec {
	name: string;
	type: string;
	unique?: boolean;
	required?: boolean;
	default?: unknown;
	options?: string[];
	references?: string;
	accept?: string[];
}

export type ColumnSpecResult =
	| { ok: true; value: ColumnSpec }
	| { ok: false; field: 'options' | 'references' | 'default' | 'accept'; error: string };

/**
 * A file column's accepted types as typed: one per line or comma-separated,
 * trimmed, lower-cased (media types are case-insensitive), blanks and
 * repeats dropped. The server checks each is a media type or a `type/*`
 * wildcard and says which one it refuses.
 */
export function parseAccept(text: string): string[] {
	const seen = new Set<string>();
	for (const part of text.split(/[\r\n,]+/)) {
		const value = part.trim().toLowerCase();
		if (value !== '') seen.add(value);
	}
	return [...seen];
}

/** The allowed values typed one per line: blank lines dropped, spaces kept inside a value. */
export function parseOptions(text: string): string[] {
	return text
		.split(/\r?\n/)
		.map((line) => line.trim())
		.filter((line) => line !== '');
}

/**
 * The add-column request for what the dialog holds, or the field to fix.
 *
 * It says the engine's rules before the request: an options column needs
 * values and takes at most 100, none twice; a reference column needs the
 * table it points into and takes no default; a default must fit the type.
 * Constraints a type does not take are left out rather than sent, so a
 * leftover default typed under another type cannot reach the server.
 */
export function columnSpec(form: ColumnForm): ColumnSpecResult {
	const type = wireType(form.type);
	const spec: ColumnSpec = { name: form.name.trim(), type };
	if (type === 'file') {
		// A file column takes no default, no unique flag and no required flag:
		// its cells start empty and are filled by upload, row by row.
		const accept = parseAccept(form.acceptText ?? '');
		if (accept.length > MAX_FILE_ACCEPT_TYPES)
			return { ok: false, field: 'accept', error: m.datastores_error_accept_too_many({ max: String(MAX_FILE_ACCEPT_TYPES) }) };
		if (accept.length > 0) spec.accept = accept;
		return { ok: true, value: spec };
	}
	if (form.unique && uniqueAllowed(type)) spec.unique = true;
	if (form.required) spec.required = true;
	let options: string[] = [];
	if (type === 'options') {
		options = parseOptions(form.optionsText);
		if (options.length === 0) return { ok: false, field: 'options', error: m.datastores_error_options_required() };
		if (options.length > MAX_COLUMN_OPTIONS)
			return { ok: false, field: 'options', error: m.datastores_error_options_too_many({ max: String(MAX_COLUMN_OPTIONS) }) };
		const repeated = options.find((option, index) => options.indexOf(option) !== index);
		if (repeated !== undefined) return { ok: false, field: 'options', error: m.datastores_error_options_repeated({ option: repeated }) };
		spec.options = options;
	}
	if (type === 'reference') {
		if (!form.references) return { ok: false, field: 'references', error: m.datastores_error_references_required() };
		spec.references = form.references;
		return { ok: true, value: spec };
	}
	if (form.defaultText.trim() !== '' || (type === 'string' && form.defaultText !== '')) {
		const coerced = coerceValue(type, spec.name, form.defaultText, options);
		if (!coerced.ok) return { ok: false, field: 'default', error: coerced.error };
		spec.default = coerced.value;
	}
	return { ok: true, value: spec };
}

/** Names the engine keeps for itself, in any case (internal/datastore/idents.go reservedColumns). */
const RESERVED_COLUMNS = ['id', 'createdat', 'updatedat', 'dryrunstate'];

/**
 * Why the engine would refuse a column name, or null when it would take it.
 *
 * It is the engine's rule (internal/datastore/idents.go) said before the
 * request rather than after: a letter first, then letters, digits and
 * underscores, 63 at most, not a reserved word, and not a name the table
 * already has in any case. The dialogs print this in the reader's language
 * and under the Name field; the server stays the authority and says the same
 * thing in English if this ever falls behind it.
 *
 * `existing` is the table's other columns. A rename leaves the column's own
 * current name out, so a change of case alone is allowed, as it is server-side.
 */
export function columnNameProblem(name: string, existing: readonly string[]): string | null {
	if (!name) return m.datastores_error_column_name_required();
	// One sentence per broken part of the rule: the hint under the field already
	// states the whole of it, and repeating it would not say which part.
	if (!/^[a-zA-Z]/.test(name)) return m.datastores_error_column_name_start();
	if (!/^[a-zA-Z0-9_]*$/.test(name)) return m.datastores_error_column_name_characters();
	if (name.length > 63) return m.datastores_error_column_name_length();
	const lower = name.toLowerCase();
	if (RESERVED_COLUMNS.includes(lower)) return m.datastores_error_column_name_reserved({ name });
	const taken = existing.find((other) => other.toLowerCase() === lower);
	if (taken !== undefined) return m.datastores_error_column_name_taken({ name: taken });
	return null;
}

/**
 * The nearest name the rule above takes for what somebody typed: "Nama
 * lengkap" becomes nama_lengkap, "Prénom" prenom. Null when the text is a
 * fine name already, or holds nothing to make one from.
 */
export function suggestedColumnName(text: string, existing: readonly string[]): string | null {
	const typed = text.trim();
	if (!typed || /^[a-zA-Z][a-zA-Z0-9_]*$/.test(typed)) return null;
	const name = typed
		.normalize('NFKD')
		.replace(/\p{M}/gu, '')
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, '_')
		.replace(/^[^a-z]+/, '')
		.slice(0, 63)
		.replace(/_+$/, '');
	return name && columnNameProblem(name, existing) === null ? name : null;
}
