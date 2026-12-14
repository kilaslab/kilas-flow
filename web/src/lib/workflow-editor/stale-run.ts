import type { Document, Node } from '#lib/api/generated/models/index.js';

/** The parts of a graph a run's badges speak for. */
export type RunGraph = Pick<Document, 'nodes' | 'connections'> & Partial<Pick<Document, 'pinData'>>;

/**
 * What a node's run depended on, as one comparable string: its type, its
 * configuration, whether it was on, and the data pinned on it. Its position
 * and its name are left out, since moving or renaming a node changes nothing
 * it would put out.
 */
function nodeFingerprint(node: Node, pinData: RunGraph['pinData']): string {
	return JSON.stringify([
		node.type,
		node.typeVersion,
		node.disabled ?? false,
		node.parameters ?? null,
		node.settings ?? null,
		node.credentials ?? null,
		(pinData as Record<string, unknown> | undefined)?.[node.id] ?? null
	]);
}

/** Each node's incoming wires, as one comparable string. */
function incomingWires(graph: RunGraph): Map<string, string> {
	const wires = new Map<string, string[]>();
	for (const connection of graph.connections ?? []) {
		const key = `${connection.kind}:${connection.source.nodeId}:${connection.source.port}>${connection.target.port}`;
		const list = wires.get(connection.target.nodeId);
		if (list) list.push(key);
		else wires.set(connection.target.nodeId, [key]);
	}
	return new Map([...wires].map(([id, list]) => [id, list.sort().join('|')]));
}

/**
 * The nodes of `current` whose last-run badges no longer describe the canvas
 * (FEAT-p1k6ve).
 *
 * A node is stale when it changed since the run (its configuration, its pin,
 * or the wires that feed it) or is new, and so is everything downstream of
 * one, since what reaches it would differ now. Nodes the edit left alone keep
 * their badges as they are: dimming the whole canvas for a tweak at its far
 * end would hide the run the user is still reading.
 */
export function staleRunNodes(run: RunGraph, current: RunGraph): Set<string> {
	const before = new Map((run.nodes ?? []).map((node) => [node.id, nodeFingerprint(node, run.pinData)]));
	const wiresBefore = incomingWires(run);
	const wiresNow = incomingWires(current);
	const stale = new Set<string>();
	for (const node of current.nodes ?? []) {
		const was = before.get(node.id);
		if (was === undefined || was !== nodeFingerprint(node, current.pinData) || (wiresBefore.get(node.id) ?? '') !== (wiresNow.get(node.id) ?? '')) stale.add(node.id);
	}
	if (stale.size === 0) return stale;

	const downstream = new Map<string, string[]>();
	for (const connection of current.connections ?? []) {
		const list = downstream.get(connection.source.nodeId);
		if (list) list.push(connection.target.nodeId);
		else downstream.set(connection.source.nodeId, [connection.target.nodeId]);
	}
	const queue = [...stale];
	while (queue.length > 0) {
		for (const next of downstream.get(queue.pop()!) ?? []) {
			if (stale.has(next)) continue;
			stale.add(next);
			queue.push(next);
		}
	}
	return stale;
}
