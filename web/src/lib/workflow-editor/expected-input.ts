import type { Connection, Definition, Item, Node } from '#lib/api/generated/models/index.js';

import { resolveDefinition } from './document';
import { resolvedPorts } from './ports';

/**
 * What a step would receive, by input port, and the names of the steps it
 * comes from. `behind` is the one recorded output all of it came out of, where
 * there is one: the server evaluates the step's expressions there.
 */
export type ExpectedInput = { value: Record<string, unknown[]>; from: string[]; behind?: { nodeID: string; output: number } };

/**
 * What a step that has not run yet would receive: what the steps before it
 * put out in the last run, on the outputs it is connected to.
 *
 * A step is usually added after one that already ran. Its fields are known
 * then, so nobody should have to run the workflow again to see or use them.
 * A step that did not run but has pinned data gives its pin, as a run would.
 *
 * Null when no step before it has anything recorded. A step that put out
 * nothing on the connected output is an answer, an empty list: that is what
 * the "false" side of an IF received when everything was true.
 */
export function expectedInput(
	graph: { nodes?: Node[] | null; connections?: Connection[] | null; pinData?: Record<string, Item[] | null> | null },
	definitions: Definition[],
	nodeID: string,
	outputOf: (nodeID: string) => unknown
): ExpectedInput | null {
	const nodes = new Map((graph.nodes ?? []).map((node) => [node.id, node]));
	const value: Record<string, unknown[]> = {};
	const from = new Set<string>();
	const recorded: { nodeID: string; output: number }[] = [];
	let wires = 0;
	for (const connection of graph.connections ?? []) {
		if (connection.kind !== 'main' || connection.target.nodeId !== nodeID) continue;
		const source = nodes.get(connection.source.nodeId);
		if (!source) continue;
		const definition = resolveDefinition(source.type, source.typeVersion, definitions);
		if (!definition) continue;
		// The index of the output as the engine counts them, error output included.
		const index = resolvedPorts(source, definition).outputs.findIndex((port) => port.name === connection.source.port);
		if (index < 0) continue;
		const output = outputOf(source.id);
		const pinned = graph.pinData?.[source.name];
		const items = Array.isArray(output) ? (output[index] ?? []) : index === 0 ? pinned : undefined;
		if (!Array.isArray(items)) continue;
		value[connection.target.port] = [...(value[connection.target.port] ?? []), ...items];
		from.add(source.name);
		wires += 1;
		if (Array.isArray(output)) recorded.push({ nodeID: source.id, output: index });
	}
	if (from.size === 0) return null;
	return { value, from: [...from], ...(wires === 1 && recorded.length === 1 ? { behind: recorded[0] } : {}) };
}
