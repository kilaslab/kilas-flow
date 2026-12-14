import type { Definition, ExecutionNodeRunResource, Item, Node as WorkflowNode } from '#lib/api/generated/models/index.js';

import { resolveDefinition } from './document';
import { nodeRunsByNode, preferredNodeRun } from './execution';
import { isAnnotation } from './node-visual';
import { pinnableOutput, type PinBlock } from './pinned-data';

/**
 * "Debug in editor" (FEAT-ry8scj): a finished execution's node outputs loaded
 * onto the canvas as pinned data, so the next Execute replays that run's data
 * without calling anything upstream again.
 *
 * Each node is pinned with what it put out in the run, by node ID, so a node
 * renamed since keeps its data and a node deleted since is passed over. A node
 * that is already pinned keeps its pin: the run emitted that pin anyway, and
 * overwriting a person's typed data is not what they asked for. An output
 * that cannot be pinned faithfully (binary, past the size limit, or holding a
 * redacted secret) is skipped and named, never pinned in part. A data table
 * node's trace stores counts, not rows, so it is skipped the same way.
 */

/** The node type whose stored trace holds row counts, not the rows it returned. */
export const DATA_TABLE_NODE_TYPE = 'kilasflow.datastore';

export type DebugSkip = { nodeID: string; name: string; reason: Exclude<PinBlock, 'none'> | 'data-table' };

export type DebugPins = {
	/** Node ID to the items to pin. */
	pins: Map<string, Item[]>;
	/** Nodes that ran and put out something that cannot be pinned. */
	skipped: DebugSkip[];
};

export function debugPins(
	nodes: readonly WorkflowNode[],
	definitions: readonly Definition[],
	nodeRuns: ExecutionNodeRunResource[] | null | undefined,
	pinData: Record<string, unknown> | undefined
): DebugPins {
	const groups = nodeRunsByNode(nodeRuns);
	const pins = new Map<string, Item[]>();
	const skipped: DebugSkip[] = [];
	for (const node of nodes) {
		if (pinData && Object.hasOwn(pinData, node.name)) continue;
		const definition = resolveDefinition(node.type, node.typeVersion, definitions as Definition[]);
		if (definition && isAnnotation(definition)) continue;
		const run = preferredNodeRun(groups.get(node.id) ?? []);
		if (!run) continue;
		const output = pinnableOutput(run);
		if (output.items) {
			if (node.type === DATA_TABLE_NODE_TYPE) skipped.push({ nodeID: node.id, name: node.name, reason: 'data-table' });
			else pins.set(node.id, output.items);
			continue;
		}
		// A node that never ran, failed or was skipped had nothing to pin, and
		// is not worth a line: the user asked for the run's data, not its gaps.
		if (output.blocked !== 'none') skipped.push({ nodeID: node.id, name: node.name, reason: output.blocked });
	}
	return { pins, skipped };
}
