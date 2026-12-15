import type { Connection, Definition, Document, Node, Port } from '#lib/api/generated/models/index.js';

import { createWorkflowNode, resolveDefinition } from './document';
import { replacementParametersFor } from './placeholder';
import { connectionFromCanvas, resolvedPorts } from './ports';

/** What a replacement did to the wires that reached the old node. */
export type ReplacedNode = {
	document: Document;
	/** The id of the node that took the old one's place. */
	nodeID: string;
	/** Wires that now reach the new node. */
	kept: number;
	/** Wires the new node has no port for, which were removed. */
	dropped: number;
};

const createID = (): string => crypto.randomUUID();

/**
 * Settings kept across a replacement: the node's note, and what it does on
 * failure, which is how the workflow was built around it (an error output
 * wired to a handler) rather than configuration of its type.
 */
const KEPT_SETTINGS = ['notes', 'notesInFlow', 'onError'] as const;

/** The output a node gets when it continues through an error output. */
const ERROR_PORT = 'error';

/**
 * Puts a node of another type where a node stands, keeping what can be kept.
 *
 * This is how an import's unsupported placeholder is replaced: the new node
 * takes its position, and its name, so expressions downstream that read
 * `$('Name')` still find it, and its note and disabled flag. Each wire is
 * moved to the new node's port of the same kind in the same position among
 * ports of that kind (the second main input stays the second); an attachment
 * port (a model, a tool) falls back to the new node's first port of its kind.
 * The error output is not counted among the main outputs: its wire goes only
 * to the new node's own error output, never to an ordinary branch.
 * A wire with no such port, or one the new node's ports refuse, is removed and
 * counted, so the caller can say so.
 *
 * The parameters start at the new type's defaults: the old node's
 * configuration belongs to another type and is not translated. The one
 * exception is what the importer stored for the replacement to start with
 * (`replacementParameters`, a vector store's mode): laid over the defaults
 * before the ports are read, so a store that was an agent's tool comes back as
 * a tool and its agent and embeddings wires have ports to land on.
 */
export function replaceNode(
	document: Document,
	nodeID: string,
	definition: Definition,
	definitions: Definition[],
	newNodeID: () => string = createID,
	newConnectionID: () => string = createID
): ReplacedNode | null {
	const nodes = document.nodes ?? [];
	const index = nodes.findIndex((node) => node.id === nodeID);
	if (index < 0) return null;
	const old = nodes[index];

	const fresh = createWorkflowNode(
		definition,
		old.position,
		newNodeID,
		nodes.filter((node) => node.id !== nodeID).map((node) => node.name)
	);
	const carried = replacementParametersFor(old, definition);
	if (Object.keys(carried).length > 0) fresh.parameters = { ...(fresh.parameters ?? {}), ...carried };
	fresh.name = old.name;
	if (old.disabled) fresh.disabled = true;
	const kept = Object.fromEntries(KEPT_SETTINGS.filter((key) => old.settings?.[key] !== undefined).map((key) => [key, old.settings?.[key]]));
	if (Object.keys(kept).length > 0) fresh.settings = { ...(fresh.settings ?? {}), ...kept };

	const nextNodes = nodes.map((node, position) => (position === index ? fresh : node));
	const known = definitions.some((candidate) => candidate.type === definition.type && candidate.version === definition.version)
		? definitions
		: [...definitions, definition];

	const oldDefinition = resolveDefinition(old.type, old.typeVersion, definitions);
	const oldPorts = oldDefinition ? resolvedPorts(old, oldDefinition) : { inputs: [], outputs: [] };
	const freshPorts = resolvedPorts(fresh, definition);

	const untouched = (document.connections ?? []).filter((connection) => connection.source.nodeId !== nodeID && connection.target.nodeId !== nodeID);
	const touching = (document.connections ?? []).filter((connection) => connection.source.nodeId === nodeID || connection.target.nodeId === nodeID);

	let connections: Connection[] = untouched;
	let moved = 0;
	for (const connection of touching) {
		const sourcePort = connection.source.nodeId === nodeID ? matchingPort(oldPorts.outputs, freshPorts.outputs, connection.source.port, connection.kind) : connection.source.port;
		const targetPort = connection.target.nodeId === nodeID ? matchingPort(oldPorts.inputs, freshPorts.inputs, connection.target.port, connection.kind) : connection.target.port;
		const rebuilt =
			sourcePort && targetPort
				? connectionFromCanvas(
						{
							source: connection.source.nodeId === nodeID ? fresh.id : connection.source.nodeId,
							sourceHandle: sourcePort,
							target: connection.target.nodeId === nodeID ? fresh.id : connection.target.nodeId,
							targetHandle: targetPort
						},
						nextNodes,
						known,
						connections,
						newConnectionID
					)
				: null;
		if (rebuilt) {
			connections = [...connections, rebuilt];
			moved++;
		}
	}

	return {
		document: { ...document, nodes: nextNodes, connections },
		nodeID: fresh.id,
		kept: moved,
		dropped: touching.length - moved
	};
}

/**
 * The new node's port for a wire that reached the old one at `port`: the same
 * position among ports of the wire's kind, or for an attachment kind the first
 * port of that kind. The error output matches only the error output, and is
 * left out of the positions of the others. Null when the new node has none.
 */
function matchingPort(oldPorts: Port[], freshPorts: Port[], port: string, kind: string): string | null {
	if (port === ERROR_PORT) return freshPorts.some((candidate) => candidate.name === ERROR_PORT && candidate.kind === kind) ? ERROR_PORT : null;
	const ofKind = (ports: Port[]) => ports.filter((candidate) => candidate.kind === kind && candidate.name !== ERROR_PORT);
	const candidates = ofKind(freshPorts);
	if (candidates.length === 0) return null;
	const position = ofKind(oldPorts).findIndex((candidate) => candidate.name === port);
	// A main wire from a port the old node no longer declares has no position
	// to keep, and putting it on the first branch would change what it means.
	if (position < 0) return kind === 'main' ? null : candidates[0].name;
	return (candidates[position] ?? (kind === 'main' ? null : candidates[0]))?.name ?? null;
}
