import type { Connection, Document, Node } from '#lib/api/generated/models/index.js';

/**
 * Nodes whose outputs are the rows of one parameter, named by position: a
 * Switch's rules and a Text Classifier's categories, each with one more output
 * after the last row for what matched none.
 *
 * The position is the port's whole identity, on the server too, so taking a
 * row out or adding one renames every output after it. The wires have to be
 * renamed with them, or the items go to somebody else's step without a word.
 */
type RowNode = { parameter: string; hasLast: (parameters: Record<string, unknown>) => boolean };

const ROW_NODES: Record<string, RowNode> = {
	'kilasflow.switch': { parameter: 'rules', hasLast: (parameters) => parameters['fallbackOutput'] === 'extra' },
	'kilasflow.textClassifier': {
		parameter: 'categories',
		hasLast: (parameters) => {
			const fallback = (parameters['options'] as { fallback?: unknown } | null | undefined)?.fallback;
			return typeof fallback === 'string' && fallback.trim() === 'other';
		}
	}
};

/** The rows, in either shape a document may hold them; null when they are neither (text being typed, an expression). */
function rowList(value: unknown): unknown[] | null {
	if (Array.isArray(value)) return value;
	const values = (value as { values?: unknown } | null | undefined)?.values;
	return Array.isArray(values) ? values : null;
}

/**
 * How many outputs the node's rows name, readable or not; null for any other
 * node, and for one without rows.
 *
 * A category that has no name yet makes the whole set one the server refuses,
 * and `resolvedPorts` then answers with one placeholder. The outputs come back
 * as soon as the name is typed, so their wires are not strays meanwhile.
 */
export function rowOutputCount(node: Node): number | null {
	const kind = ROW_NODES[node.type];
	if (!kind) return null;
	const parameters = (node.parameters ?? {}) as Record<string, unknown>;
	const rows = rowList(parameters[kind.parameter]);
	if (!rows || rows.length === 0) return null;
	return rows.length + (kind.hasLast(parameters) ? 1 : 0);
}

/**
 * Where each old row is in the new list, null for one that is gone.
 *
 * The form hands back the very row objects it was given, so those are matched
 * first: two rows that say the same are still two rows. A list that shares
 * none (it was typed as JSON) is matched by what the rows say, from both ends.
 * Rows left over in lists of one length are the ones that were edited.
 */
export function rowMoves(before: unknown[], after: unknown[]): (number | null)[] {
	const moves: (number | null)[] = before.map((row) => {
		const at = typeof row === 'object' && row !== null ? after.indexOf(row) : -1;
		return at < 0 ? null : at;
	});
	if (!moves.some((move) => typeof move === 'number')) {
		const old = before.map((row) => JSON.stringify(row));
		const now = after.map((row) => JSON.stringify(row));
		const most = Math.min(old.length, now.length);
		let head = 0;
		for (; head < most && old[head] === now[head]; head += 1) moves[head] = head;
		for (let tail = 1; tail <= most - head && old.at(-tail) === now.at(-tail); tail += 1) moves[old.length - tail] = now.length - tail;
	}
	if (before.length === after.length) {
		const taken = new Set(moves);
		const free = after.map((_, index) => index).filter((index) => !taken.has(index));
		return moves.map((move) => move ?? free.shift() ?? null);
	}
	return moves;
}

/**
 * Keeps every wire of a node on its own row after the rows changed, and the
 * one for what matched nothing on that output. `value` is the parameter as the
 * form handed it over, before the document took a copy.
 *
 * The answer goes into the draft together with the edit itself, so one Undo
 * takes both back. `dropped` are the wires whose row is gone, as they were.
 */
export function followRows(before: Document, after: Document, nodeID: string, value: unknown): { document: Document; dropped: Connection[] } {
	const same = { document: after, dropped: [] };
	const node = (before.nodes ?? []).find((candidate) => candidate.id === nodeID);
	const next = (after.nodes ?? []).find((candidate) => candidate.id === nodeID);
	const kind = node ? ROW_NODES[node.type] : undefined;
	if (!node || !next || !kind) return same;
	const parameters = (node.parameters ?? {}) as Record<string, unknown>;
	const nextParameters = (next.parameters ?? {}) as Record<string, unknown>;
	const old = rowList(parameters[kind.parameter]);
	const now = rowList(nextParameters[kind.parameter]);
	// Another parameter's edit leaves the rows the object they were.
	if (!old || !now || parameters[kind.parameter] === nextParameters[kind.parameter]) return same;

	const handed = rowList(value);
	const moves = rowMoves(old, handed?.length === now.length ? handed : now);
	const ports = new Map<string, string | null>(moves.map((move, index) => [String(index), move === null ? null : String(move)]));
	if (kind.hasLast(parameters) && kind.hasLast(nextParameters)) ports.set(String(old.length), String(now.length));
	if ([...ports].every(([from, to]) => from === to)) return same;

	const dropped: Connection[] = [];
	const connections = (after.connections ?? []).flatMap((connection) => {
		if (connection.source.nodeId !== nodeID) return [connection];
		const port = ports.get(connection.source.port);
		if (port === undefined || port === connection.source.port) return [connection];
		if (port === null) {
			dropped.push(connection);
			return [];
		}
		return [{ ...connection, source: { ...connection.source, port } }];
	});
	return { document: { ...after, connections }, dropped };
}
