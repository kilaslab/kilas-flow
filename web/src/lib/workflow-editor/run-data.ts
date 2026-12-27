/**
 * What a node run's recorded input or output looks like to a person reading
 * it: a list of items, split by the port they sat on, that can be read as a
 * table, as JSON, or as a schema of field names and types.
 *
 * The engine records input as `{ [port]: Item[] }` and output as
 * `Item[][]` (one stream per output port), and every item carries engine
 * plumbing beside its data: `pairedItem` lineage and binary references. The
 * functions here turn either shape into branches of plain items, so a view
 * never has to know which side of the node it is drawing.
 *
 * A value that is neither shape (a hand-written pin, an older record) yields
 * no branches, and the caller falls back to showing it as JSON.
 */

/** One item as a reader sees it: its JSON, and the binary properties it holds. */
export type RunItem = {
	json: unknown;
	/** Binary property names on this item; the payloads stay on the server. */
	binary: string[];
	/**
	 * The item's origins, nearest first, as keys (see lineageOf). Absent when
	 * the item carries no readable lineage.
	 */
	lineage?: string[];
};

/** The items one port carried. */
export type RunBranch = {
	/** Stable key: the input port name, or the output index as a string. */
	key: string;
	/** Output index or input port name, for the caller to label. */
	port: number | string;
	items: RunItem[];
};

export type DisplayMode = 'table' | 'json' | 'schema';

function isRecord(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === 'object' && !Array.isArray(value);
}

/** How far up an item's lineage is read; the engine keeps at most 16 levels. */
const MAX_LINEAGE = 16;

/** Joins the parts of a lineage key; no node id or port holds it. */
const KEY_SEP = '\u001f';
/** The port part of a lost level's key: the engine leaves a lost stamp's port out. */
const LOST_PORT = '\u0000';

/**
 * An item's lineage as keys, nearest origin first: the origin it carries,
 * then the origins of the fan-outs it came through (`parent`). A lost level is
 * kept, since it still names the item that node made, but it ends the chain:
 * the engine could not say what that item came from. Undefined when there is
 * nothing to pair by.
 *
 * The engine stamps every item with where it came from, and a node that maps
 * items one to one passes that stamp on unchanged; a node that makes several
 * items of one gives each a stamp of its own whose parent is the one it came
 * from. So an output item and an input item belong together when either's
 * nearest origin appears in the other's lineage (see pairedWith).
 */
export function lineageOf(pairedItem: unknown): string[] | undefined {
	const keys: string[] = [];
	let level: unknown = pairedItem;
	while (isRecord(level) && keys.length < MAX_LINEAGE) {
		const { sourceNodeId, sourcePort, runIndex, itemIndex } = level;
		if (typeof sourceNodeId !== 'string' || typeof runIndex !== 'number' || typeof itemIndex !== 'number') break;
		const lost = level.lost === true;
		const port = lost ? LOST_PORT : typeof sourcePort === 'string' ? sourcePort : '';
		keys.push([sourceNodeId, port, runIndex, itemIndex].join(KEY_SEP));
		if (lost) break;
		level = level.parent;
	}
	return keys.length > 0 ? keys : undefined;
}

/** A key with its port left out, for comparing against a lost level. */
function withoutPort(key: string): string {
	const [node, , ...rest] = key.split(KEY_SEP);
	return [node, ...rest].join(KEY_SEP);
}

/**
 * Whether two keys name the same item. A lost stamp carries no port, and the
 * engine turns one into a pointer with the delivering port when the next node
 * maps items one to one, so a lost level matches the same item on any port.
 */
function sameItem(a: string, b: string): boolean {
	if (a === b) return true;
	const lost = a.split(KEY_SEP)[1] === LOST_PORT || b.split(KEY_SEP)[1] === LOST_PORT;
	return lost && withoutPort(a) === withoutPort(b);
}

/**
 * Whether two items, one from each side of a node, are the same item before
 * and after it: either's nearest origin is in the other's lineage. Comparing
 * nearest origins only, not shared ancestors, keeps two siblings of one
 * fan-out from pairing with each other's output.
 */
export function pairedWith(a: string[] | undefined | null, b: string[] | undefined | null): boolean {
	if (!a?.length || !b?.length) return false;
	return b.some((key) => sameItem(a[0], key)) || a.some((key) => sameItem(b[0], key));
}

/** An engine item (`{json, binary?, pairedItem?}`), or anything else as plain JSON. */
function toRunItem(value: unknown): RunItem {
	if (isRecord(value) && 'json' in value) {
		const binary = isRecord(value.binary) ? Object.keys(value.binary) : [];
		const lineage = lineageOf(value.pairedItem);
		return lineage ? { json: value.json, binary, lineage } : { json: value.json, binary };
	}
	return { json: value, binary: [] };
}

function itemList(value: unknown): RunItem[] | null {
	if (!Array.isArray(value)) return null;
	return value.map(toRunItem);
}

/**
 * The branches a recorded value holds, or null when it is neither an input
 * map nor an output stream list.
 */
export function runBranches(value: unknown, side: 'in' | 'out'): RunBranch[] | null {
	if (value === undefined || value === null) return [];
	if (side === 'out') {
		if (!Array.isArray(value)) return null;
		// A node that returned a flat item list (older records, pins) reads as
		// one stream rather than as N streams of one malformed item each.
		if (value.length > 0 && value.every((slot) => !Array.isArray(slot))) {
			return [{ key: '0', port: 0, items: value.map(toRunItem) }];
		}
		const branches: RunBranch[] = [];
		value.forEach((slot, index) => {
			const items = itemList(slot ?? []);
			if (items) branches.push({ key: String(index), port: index, items });
		});
		return branches.length === value.length ? branches : null;
	}
	if (Array.isArray(value)) return [{ key: 'main', port: 'main', items: value.map(toRunItem) }];
	if (!isRecord(value)) return null;
	const branches: RunBranch[] = [];
	for (const [port, slot] of Object.entries(value)) {
		const items = itemList(slot ?? []);
		if (!items) return null;
		branches.push({ key: port, port, items });
	}
	return branches;
}

/** Total items across branches, for the "N items" note. */
export function itemCount(branches: RunBranch[]): number {
	return branches.reduce((total, branch) => total + branch.items.length, 0);
}

/**
 * The value with every `pairedItem` removed from its items, for the JSON view.
 * Lineage is the engine's bookkeeping, not data the node produced, and it
 * doubled the length of every small payload.
 */
export function withoutLineage(value: unknown): unknown {
	const strip = (item: unknown) => {
		if (!isRecord(item) || !('pairedItem' in item)) return item;
		const { pairedItem: _lineage, ...rest } = item;
		return rest;
	};
	if (Array.isArray(value)) {
		return value.map((slot) => (Array.isArray(slot) ? slot.map(strip) : strip(slot)));
	}
	if (isRecord(value)) {
		const out: Record<string, unknown> = {};
		for (const [port, slot] of Object.entries(value)) out[port] = Array.isArray(slot) ? slot.map(strip) : slot;
		return out;
	}
	return value;
}

/** A search needle as typed: trimmed and case-folded, or empty for "no search". */
export function normaliseQuery(query: string): string {
	return query.trim().toLocaleLowerCase();
}

/** Indexes of the items whose JSON mentions the query (keys or values). */
export function matchingItems(items: RunItem[], query: string): number[] {
	const needle = normaliseQuery(query);
	const indexes: number[] = [];
	items.forEach((item, index) => {
		if (!needle) {
			indexes.push(index);
			return;
		}
		let text: string;
		try {
			text = JSON.stringify(item.json) ?? '';
		} catch {
			text = String(item.json);
		}
		if (text.toLocaleLowerCase().includes(needle) || item.binary.some((name) => name.toLocaleLowerCase().includes(needle))) {
			indexes.push(index);
		}
	});
	return indexes;
}

/** Columns past this many are folded into one "+N more" note rather than drawn. */
export const MAX_TABLE_COLUMNS = 40;

/**
 * The table's columns: every top-level key across the items, in the order
 * each was first seen. Items whose JSON is not an object show as one `value`
 * column, so a list of strings still reads as a table.
 */
export function tableColumns(items: RunItem[]): { columns: string[]; hidden: number; scalar: boolean } {
	const seen = new Set<string>();
	let scalar = false;
	for (const item of items) {
		if (isRecord(item.json)) {
			for (const key of Object.keys(item.json)) seen.add(key);
		} else {
			scalar = true;
		}
	}
	const all = [...seen];
	return { columns: all.slice(0, MAX_TABLE_COLUMNS), hidden: Math.max(all.length - MAX_TABLE_COLUMNS, 0), scalar };
}

/** A table cell is cut here; the JSON view has the whole value. */
const CELL_LIMIT = 160;

/** One cell as text: strings bare, everything else as compact JSON. */
export function cellText(value: unknown): string {
	if (value === undefined) return '';
	if (typeof value === 'string') return value.length > CELL_LIMIT ? `${value.slice(0, CELL_LIMIT)}…` : value;
	let text: string;
	try {
		text = JSON.stringify(value) ?? String(value);
	} catch {
		text = String(value);
	}
	return text.length > CELL_LIMIT ? `${text.slice(0, CELL_LIMIT)}…` : text;
}

/** The kind a cell or schema field shows, which decides its tone and glyph. */
export type ValueKind = 'string' | 'number' | 'boolean' | 'null' | 'object' | 'array' | 'empty';

export function valueKind(value: unknown): ValueKind {
	if (value === undefined) return 'empty';
	if (value === null) return 'null';
	if (Array.isArray(value)) return 'array';
	if (typeof value === 'object') return 'object';
	if (typeof value === 'number' || typeof value === 'bigint') return 'number';
	if (typeof value === 'boolean') return 'boolean';
	return 'string';
}

/** One field of the schema view: its path, kind, a sample, and its children. */
export type SchemaField = {
	key: string;
	/** Expression path from the item root, e.g. `customer.address.city` or `tags[0]`. */
	path: string;
	kind: ValueKind | 'mixed';
	/** The first item's value, as display text; absent for objects and arrays. */
	sample?: string;
	children: SchemaField[];
};

/** Nesting past this depth is listed as a field without children. */
const SCHEMA_DEPTH = 6;
/** Fields past this many under one parent are not listed. */
const SCHEMA_WIDTH = 100;

export function childPath(parent: string, key: string): string {
	if (/^[A-Za-z_$][\w$]*$/.test(key)) return parent ? `${parent}.${key}` : key;
	return `${parent}[${JSON.stringify(key)}]`;
}

function fieldsOf(values: unknown[], parent: string, depth: number): SchemaField[] {
	const order: string[] = [];
	const byKey = new Map<string, unknown[]>();
	for (const value of values) {
		if (!isRecord(value)) continue;
		for (const [key, child] of Object.entries(value)) {
			if (!byKey.has(key)) {
				if (order.length >= SCHEMA_WIDTH) continue;
				order.push(key);
				byKey.set(key, []);
			}
			byKey.get(key)!.push(child);
		}
	}
	return order.map((key) => fieldOf(key, childPath(parent, key), byKey.get(key)!, depth));
}

function fieldOf(key: string, path: string, values: unknown[], depth: number): SchemaField {
	const kinds = new Set(values.map(valueKind).filter((kind) => kind !== 'null' && kind !== 'empty'));
	const kind: SchemaField['kind'] = kinds.size === 0 ? valueKind(values[0]) : kinds.size === 1 ? [...kinds][0] : 'mixed';
	const field: SchemaField = { key, path, kind, children: [] };
	if (kind === 'object' && depth < SCHEMA_DEPTH) {
		field.children = fieldsOf(values, path, depth + 1);
	} else if (kind === 'array' && depth < SCHEMA_DEPTH) {
		// One representative element: the shape of `tags[0]` stands for the list.
		const elements = values.flatMap((value) => (Array.isArray(value) && value.length > 0 ? [value[0]] : []));
		if (elements.length > 0) field.children = [fieldOf('0', `${path}[0]`, elements, depth + 1)];
	} else if (kind !== 'object' && kind !== 'array') {
		const first = values.find((value) => value !== undefined);
		field.sample = cellText(first);
	}
	return field;
}

/** The schema of a branch's items: field names and kinds, merged across items. */
export function schemaOf(items: RunItem[]): SchemaField[] {
	return fieldsOf(
		items.map((item) => item.json),
		'',
		0
	);
}

/** The expression a field drags in as, in the form the expression editor reads. */
export function fieldExpression(path: string): string {
	return path.startsWith('[') ? `{{ $json${path} }}` : `{{ $json.${path} }}`;
}

/** Splits text around case-insensitive matches of `query`, for highlighting. */
export function highlightParts(text: string, query: string): { text: string; match: boolean }[] {
	const needle = normaliseQuery(query);
	if (!needle) return [{ text, match: false }];
	const lower = text.toLocaleLowerCase();
	const parts: { text: string; match: boolean }[] = [];
	let at = 0;
	for (;;) {
		const found = lower.indexOf(needle, at);
		if (found === -1) break;
		if (found > at) parts.push({ text: text.slice(at, found), match: false });
		parts.push({ text: text.slice(found, found + needle.length), match: true });
		at = found + needle.length;
	}
	if (at < text.length) parts.push({ text: text.slice(at), match: false });
	return parts.length > 0 ? parts : [{ text, match: false }];
}

/** Rows per page in the table view. */
export const PAGE_SIZES = [10, 25, 50, 100] as const;
