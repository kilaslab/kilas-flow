import * as m from '#lib/paraglide/messages.js';
import type { DatastoreColumnResource } from '#lib/api/generated/models/index.js';
import { formatTimestamp } from '#lib/workflow-editor/execution.js';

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
 * The add-column types, verbatim from the n8n dropdown (shot 22): `string`,
 * `number`, `boolean`, `datetime`. `datetime` is the dialog label; the wire
 * carries `date` and the server normalises the alias, so this module maps
 * between the two at exactly one boundary.
 */
export const COLUMN_TYPES = ['string', 'number', 'boolean', 'datetime'] as const;

export type ColumnTypeLabel = (typeof COLUMN_TYPES)[number];

export interface GridColumn {
	name: string;
	/** The wire type (`date`, not `datetime`) for user columns; '' for system ones the catalogue never names. */
	type: string;
	system: boolean;
	/** Set only on a user column that refuses repeated values. */
	unique?: boolean;
}

export function isSystemColumn(name: string): boolean {
	return (SYSTEM_COLUMNS as readonly string[]).includes(name);
}

/** The dialog label for a wire type: the catalogue stores `date`. */
export function displayType(wire: string): string {
	return wire === 'date' ? 'datetime' : wire;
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
			...(column.unique ? { unique: true } : {})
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
export function cellText(value: unknown, column: GridColumn): string {
	if (value === null || value === undefined) return '';
	const instant = dateInstant(value, column);
	return instant === null ? String(value) : formatTimestamp(instant);
}

/** The text a grid cell shows on hover: the exact ISO instant for a date column. */
export function cellHover(value: unknown, column: GridColumn): string {
	return dateInstant(value, column) ?? cellText(value, column);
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
export function coerceValue(wire: string, column: string, raw: string): CoercedValue {
	const text = raw.trim();
	switch (wire) {
		case 'number': {
			if (text === '') return { ok: false, error: m.datastores_column_needs_number({ column }) };
			const parsed = Number(text);
			if (!Number.isFinite(parsed))
				return { ok: false, error: m.datastores_column_needs_number({ column }) };
			return { ok: true, value: parsed };
		}
		case 'boolean': {
			if (/^(true|1|yes)$/i.test(text)) return { ok: true, value: true };
			if (/^(false|0|no)$/i.test(text)) return { ok: true, value: false };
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
		default:
			return { ok: true, value: raw };
	}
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
