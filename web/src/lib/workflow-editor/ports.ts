import type { Connection, Definition, Document, Node, Port } from '#lib/api/generated/models/index.js';
import { portWords } from '#lib/i18n/node-copy.js';
import * as m from '#lib/paraglide/messages.js';
import { resolveDefinition } from './document';
import { isExpression } from './parameter';
import { rowOutputCount } from './row-outputs';

// A few node types derive their ports from their own parameters on the server
// (nodes/flow.go, nodes/datastore.go, nodes/rag.go). The canvas has to derive
// them the same way, or a Switch's branches collapse into one dead handle and a
// wire the compiler would accept is refused before it is drawn.
//
// Every type listed here mirrors a Go `PortsFor`, and a hand-written mirror
// drifts. The vector stores, the embeddings node, the chat trigger and the
// OpenAI node are therefore held to a table the Go suite generates from the
// real registry (nodes/testdata/ports_for.golden.json, read by
// ports.golden.test.ts), and a Go test fails when a registered node resolves its ports in Go without
// appearing in that table or being named as mirrored by hand.
const SWITCH_NODE_TYPE = 'kilasflow.switch';
const MERGE_NODE_TYPE = 'kilasflow.merge';
const DATASTORE_NODE_TYPE = 'kilasflow.datastore';
const SENTIMENT_ANALYSIS_NODE_TYPE = 'kilasflow.sentimentAnalysis';
const VECTOR_STORE_NODE_TYPE = 'kilasflow.vectorStore';
const VECTOR_STORE_PGVECTOR_NODE_TYPE = 'kilasflow.vectorStorePGVector';
const VECTOR_STORE_PINECONE_NODE_TYPE = 'kilasflow.vectorStorePinecone';
const VECTOR_STORE_QDRANT_NODE_TYPE = 'kilasflow.vectorStoreQdrant';
const VECTOR_STORE_SUPABASE_NODE_TYPE = 'kilasflow.vectorStoreSupabase';
const EMBEDDINGS_NODE_TYPE = 'kilasflow.embeddings';
const CHAIN_SUMMARIZATION_NODE_TYPE = 'kilasflow.chainSummarization';
const CHAT_TRIGGER_NODE_TYPE = 'kilasflow.chatTrigger';
const RESPOND_TO_CHAT_NODE_TYPE = 'kilasflow.respondToChat';
const TEXT_CLASSIFIER_NODE_TYPE = 'kilasflow.textClassifier';
const OPEN_AI_NODE_TYPE = 'kilasflow.openAi';
const AGENT_NODE_TYPE = 'kilasflow.agent';
const AGENT_TOOL_NODE_TYPE = 'kilasflow.agentTool';
const CHAIN_LLM_NODE_TYPE = 'kilasflow.chainLlm';
const MODEL_SELECTOR_NODE_TYPE = 'kilasflow.modelSelector';

// Both numbers come from a document rather than from the user, so both are
// bounded before anything builds a port for them.
const MAX_SWITCH_OUTPUTS = 64;
const MAX_MERGE_INPUTS = 32;
/** nodes/ai_chains.go MaxClassifierCategories. */
const MAX_CLASSIFIER_CATEGORIES = 16;

/** The branch the server declares for a Switch whose rules it cannot read. */
const RULE_ONE_PORT: Port = { name: '0', displayName: 'Rule 1', kind: 'main' };

type CanvasConnection = {
	source?: string | null;
	sourceHandle?: string | null;
	target?: string | null;
	targetHandle?: string | null;
};

/**
 * Whether a port with `attached` edges takes one more. No `maxConnections`
 * (or zero) means no limit, as the compiler reads it: Tools takes many.
 */
export function acceptsAnother(port: Pick<Port, 'maxConnections'>, attached: number): boolean {
	return !port.maxConnections || port.maxConnections <= 0 || attached < port.maxConnections;
}

export function canConnect(
	connection: CanvasConnection,
	nodes: Node[],
	definitions: Definition[],
	existing: Connection[]
): boolean {
	if (!connection.source || !connection.sourceHandle || !connection.target || !connection.targetHandle) return false;
	if (connection.source === connection.target) return false;

	const source = lookupPort(connection.source, connection.sourceHandle, 'outputs', nodes, definitions);
	const target = lookupPort(connection.target, connection.targetHandle, 'inputs', nodes, definitions);
	if (!source || !target || source.kind !== target.kind) return false;

	const duplicate = existing.some(
		(edge) =>
			edge.kind === source.kind &&
			edge.source.nodeId === connection.source &&
			edge.source.port === connection.sourceHandle &&
			edge.target.nodeId === connection.target &&
			edge.target.port === connection.targetHandle
	);
	if (duplicate) return false;

	// A port may bound how many edges it accepts — one language model, one
	// memory, many tools. The compiler enforces this too; refusing here is what
	// stops the editor offering a connection the server will reject on save.
	const attached = existing.filter(
		(edge) => edge.target.nodeId === connection.target && edge.target.port === connection.targetHandle
	).length;
	if (!acceptsAnother(target, attached)) return false;

	// And it may name which node types it accepts.
	if (target.allowedNodeTypes && target.allowedNodeTypes.length > 0) {
		const sourceNode = nodes.find((node) => node.id === connection.source);
		if (!sourceNode || !target.allowedNodeTypes.includes(sourceNode.type)) return false;
	}

	return true;
}

/**
 * How many outputs a node sends items to.
 *
 * With more than one it draws their names: an IF's true and false, a Switch's
 * branches, a datastore's row found and row missing. Layout keeps extra
 * horizontal room after such a node, because the names sit to the right of
 * the tile where the next rank used to start.
 */
export function mainOutputCount(node: Node, definitions: Definition[]): number {
	const definition = resolveDefinition(node.type, node.typeVersion, definitions);
	return definition ? resolvedPorts(node, definition).outputs.filter((port) => port.kind === 'main').length : 0;
}

/** What the editor labels a port with: its display name, else its own name. */
export function portLabel(port: Port): string {
	return portWords(port);
}

export function connectionFromCanvas(
	connection: CanvasConnection,
	nodes: Node[],
	definitions: Definition[],
	existing: Connection[],
	newConnectionID: () => string = createID
): Connection | null {
	if (!canConnect(connection, nodes, definitions, existing)) return null;

	const source = lookupPort(connection.source!, connection.sourceHandle!, 'outputs', nodes, definitions);
	if (!source) return null;

	return {
		id: newConnectionID(),
		kind: source.kind,
		source: { nodeId: connection.source!, port: connection.sourceHandle! },
		target: { nodeId: connection.target!, port: connection.targetHandle! }
	};
}

/**
 * The connection a wire dropped on a node's body makes: to the first port of
 * the other side that can take it. A tile is a far easier thing to hit than
 * the 12px port on its edge, and dropping on it can only mean that node. Null
 * when no port fits.
 */
export function connectionToNode(
	from: { nodeID: string; port: string; type: 'source' | 'target' },
	nodeID: string,
	nodes: Node[],
	definitions: Definition[],
	existing: Connection[]
): CanvasConnection | null {
	const node = nodes.find((candidate) => candidate.id === nodeID);
	const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : undefined;
	if (!node || !definition) return null;
	const ports = resolvedPorts(node, definition);
	for (const port of from.type === 'source' ? ports.inputs : ports.outputs) {
		const connection =
			from.type === 'source'
				? { source: from.nodeID, sourceHandle: from.port, target: nodeID, targetHandle: port.name }
				: { source: nodeID, sourceHandle: port.name, target: from.nodeID, targetHandle: from.port };
		if (canConnect(connection, nodes, definitions, existing)) return connection;
	}
	return null;
}

/** One wire a step could be given: from which of its outputs, to which step. */
export type ConnectTarget = { nodeID: string; name: string; output: Port; connection: CanvasConnection };

/**
 * Every wire that can still be drawn out of a node, for the menu that draws
 * one without a drag: the outputs in their order, and for each the steps that
 * would take it, the nearest first.
 */
export function connectTargets(nodeID: string, nodes: Node[], definitions: Definition[], existing: Connection[]): ConnectTarget[] {
	const from = nodes.find((candidate) => candidate.id === nodeID);
	const definition = from ? resolveDefinition(from.type, from.typeVersion, definitions) : undefined;
	if (!from || !definition) return [];
	const distance = (node: Node) => Math.hypot(node.position.x - from.position.x, node.position.y - from.position.y);
	const others = nodes.filter((node) => node.id !== nodeID).sort((a, b) => distance(a) - distance(b));
	return resolvedPorts(from, definition).outputs.flatMap((output) =>
		others.flatMap((node) => {
			// A second wire between the same two ports is refused, so a step that
			// is connected already is only offered by a port it has left.
			const connection = connectionToNode({ nodeID, port: output.name, type: 'source' }, node.id, nodes, definitions, existing);
			return connection ? [{ nodeID: node.id, name: node.name, output, connection }] : [];
		})
	);
}

/**
 * The connection a node picked from the picker gets, when the picker was opened
 * from a port of an existing node.
 *
 * Two directions share this path. Opened from a main OUTPUT (`kind` null), the
 * new node is the next step: the port feeds its main input. Opened from an
 * empty attachment INPUT slot (`kind` is the slot's kind), the new node is the
 * provider — a model, a memory, a tool — so its own output of that kind feeds
 * the slot. Looking for an input of the slot's kind on the new node, as this
 * did, finds nothing on a sub-node and added it unwired (BUG-w1jp70).
 *
 * Built through `connectionFromCanvas`, so a connection the canvas would refuse
 * (a full single-slot port, a node type the port does not accept) is never made.
 */
export function connectionForPickedNode(
	picked: { id: string; ports: { inputs: Port[]; outputs: Port[] } },
	from: { nodeID: string; port: string },
	kind: string | null,
	nodes: Node[],
	definitions: Definition[],
	existing: Connection[],
	newConnectionID?: () => string
): Connection | null {
	if (kind) {
		const output = picked.ports.outputs.find((port) => port.kind === kind);
		if (!output) return null;
		return connectionFromCanvas(
			{ source: picked.id, sourceHandle: output.name, target: from.nodeID, targetHandle: from.port },
			nodes,
			definitions,
			existing,
			newConnectionID
		);
	}
	const input = picked.ports.inputs.find((port) => port.kind === 'main');
	if (!input) return null;
	return connectionFromCanvas(
		{ source: from.nodeID, sourceHandle: from.port, target: picked.id, targetHandle: input.name },
		nodes,
		definitions,
		existing,
		newConnectionID
	);
}

/**
 * The connections of one node that name a port its current configuration does
 * not have.
 *
 * The canvas draws an edge only when both of its handles exist, so a wire to a
 * port a mode change, a lost Switch rule, a lower Merge input count or a
 * switched-off error output took away is stored but never drawn: it cannot be
 * selected or deleted, and the compiler names it only when the workflow is
 * activated or run (BUG-qfp7rf). The editor removes these in the step that
 * stranded them.
 *
 * Only the edited node's own connections are judged, on both sides of it. A
 * node whose type has no definition here is not judged at all: its ports are
 * unknown, which is not the same as absent.
 */
export function staleConnections(document: Document, nodeID: string, definitions: Definition[]): Connection[] {
	const node = (document.nodes ?? []).find((candidate) => candidate.id === nodeID);
	if (!node) return [];
	const definition = resolveDefinition(node.type, node.typeVersion, definitions);
	if (!definition) return [];

	const ports = resolvedPorts(node, definition);
	// A category still without a name leaves one placeholder port, until the
	// name is typed: the rows are what says which outputs there are.
	const rows = rowOutputCount(node);
	const outputs = new Set(ports.outputs.map((port) => port.name));
	for (let index = 0; index < (rows ?? 0); index += 1) outputs.add(String(index));
	return (document.connections ?? []).filter(
		(connection) =>
			(connection.source.nodeId === nodeID && !outputs.has(connection.source.port)) ||
			(connection.target.nodeId === nodeID && !ports.inputs.some((port) => port.name === connection.target.port))
	);
}

/**
 * Removes nodes and every connection that touches them, and closes the gap a
 * node leaves in the middle of a chain: A → B → C with B removed becomes
 * A → C, instead of two loose ends the user has to wire up again.
 *
 * The gap is closed only when there is exactly one way to close it:
 *
 * - The node has exactly one incoming `main` connection and exactly one
 *   outgoing `main` connection that is not on its error output. Two inputs (a
 *   Merge), two connected outputs (both branches of an IF), or one output that
 *   fans out to two nodes leave no single predecessor or successor to join, so
 *   nothing is added and all of its wires go.
 * - A wire from the node's error output is never carried over, and does not
 *   count against the rule above: the failures it routed came from the node
 *   that is gone. A node whose only outgoing wire is its error output is not
 *   bridged, because that would send every item into the error branch.
 * - Attachment connections (a model, a memory, a tool) are never carried over.
 *   They configure the removed node and mean nothing to its neighbours. They
 *   do not stop the node's main path from being bridged either.
 * - The new connection keeps the predecessor's output port and the successor's
 *   input port, and goes through the same check a dragged wire does, so one
 *   the canvas would refuse (a duplicate of a wire already there, a full port,
 *   a node wired back to itself) is not made.
 *
 * Nodes are removed one at a time, each against the result of the last, so
 * removing two neighbours from a chain still joins what is left around them.
 * The caller writes the result as one draft, which makes it one undo step.
 */
export function removeNodesReconnecting(
	document: Document,
	nodeIDs: readonly string[],
	definitions: Definition[],
	newConnectionID?: () => string
): { document: Document; bridged: Connection[] } {
	let nodes = document.nodes ?? [];
	let connections = document.connections ?? [];
	const bridged: Connection[] = [];
	for (const nodeID of nodeIDs) {
		if (!nodes.some((node) => node.id === nodeID)) continue;
		const incoming = connections.filter((connection) => connection.kind === 'main' && connection.target.nodeId === nodeID);
		const outgoing = connections.filter(
			(connection) => connection.kind === 'main' && connection.source.nodeId === nodeID && connection.source.port !== ERROR_PORT_NAME
		);
		nodes = nodes.filter((node) => node.id !== nodeID);
		connections = connections.filter((connection) => connection.source.nodeId !== nodeID && connection.target.nodeId !== nodeID);
		if (incoming.length !== 1 || outgoing.length !== 1) continue;
		const { source } = incoming[0];
		const { target } = outgoing[0];
		const bridge = connectionFromCanvas(
			{ source: source.nodeId, sourceHandle: source.port, target: target.nodeId, targetHandle: target.port },
			nodes,
			definitions,
			connections,
			newConnectionID
		);
		if (!bridge) continue;
		connections = [...connections, bridge];
		bridged.push(bridge);
	}
	// A bridge made early can be removed again by a later deletion in the same
	// call; only the ones that survived are reported.
	const kept = new Set(connections.map((connection) => connection.id));
	return { document: { ...document, nodes, connections }, bridged: bridged.filter((connection) => kept.has(connection.id)) };
}

/**
 * One line naming connections the way a reader knows them — by node name and
 * port, not by id — for the notice that says what was removed. At most `limit`
 * are spelled out; the rest are counted.
 */
export function describeConnections(connections: Connection[], nodes: Node[] | null | undefined, limit = 3): string {
	const names = new Map((nodes ?? []).map((node) => [node.id, node.name]));
	const label = (id: string, port: string) => `${names.get(id) ?? id} ${port}`;
	const shown = connections.slice(0, limit).map((connection) => `${label(connection.source.nodeId, connection.source.port)} → ${label(connection.target.nodeId, connection.target.port)}`);
	const hidden = connections.length - shown.length;
	return hidden > 0 ? `${shown.join('; ')}; +${hidden} more` : shown.join('; ');
}

function lookupPort(
	nodeID: string,
	portName: string,
	direction: 'inputs' | 'outputs',
	nodes: Node[],
	definitions: Definition[]
): Port | undefined {
	const node = nodes.find((candidate) => candidate.id === nodeID);
	if (!node) return undefined;
	const definition = resolveDefinition(node.type, node.typeVersion, definitions);
	if (!definition) return undefined;
	return resolvedPorts(node, definition)[direction].find((port) => port.name === portName);
}

// The extra output a node declares when its failed items route to their own
// branch, mirroring the server's `withErrorPort` (internal/workflow/compiler.go):
// the connection to a node downstream of a failure names this port, and a
// canvas that does not draw it leaves the error branch invisible and
// uneditable even though the engine routes items down it.
const ERROR_PORT_NAME = 'error';

const ERROR_PORT: Port = { name: ERROR_PORT_NAME, kind: 'main', displayName: 'Error' };

function withErrorPort(outputs: Port[], settings: Node['settings']): Port[] {
	if (settings?.['onError'] !== 'continueErrorOutput') return outputs;
	if (outputs.some((port) => port.name === ERROR_PORT_NAME)) return outputs;
	const labelled = outputs.map((port, index) =>
		index === 0 && port.kind === 'main' && !port.displayName ? { ...port, displayName: 'Success' } : port
	);
	return [...labelled, ERROR_PORT];
}

/** A node's ports as the server resolves them for this configuration. */
export function resolvedPorts(node: Node, definition: Definition): { inputs: Port[]; outputs: Port[] } {
	const inputs = definition.inputs ?? [];
	const outputs = definition.outputs ?? [];

	switch (node.type) {
		case SWITCH_NODE_TYPE:
			return { inputs, outputs: withErrorPort(switchOutputs(node.parameters), node.settings) };
		case MERGE_NODE_TYPE:
			return { inputs: mergeInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case DATASTORE_NODE_TYPE:
			return { inputs, outputs: withErrorPort(datastoreOutputs(node.parameters, outputs), node.settings) };
		case VECTOR_STORE_NODE_TYPE:
		case VECTOR_STORE_PGVECTOR_NODE_TYPE:
		case VECTOR_STORE_PINECONE_NODE_TYPE:
		case VECTOR_STORE_QDRANT_NODE_TYPE:
		case VECTOR_STORE_SUPABASE_NODE_TYPE: {
			const store = vectorStorePorts(node.parameters);
			return { inputs: store.inputs, outputs: withErrorPort(store.outputs, node.settings) };
		}
		case EMBEDDINGS_NODE_TYPE: {
			const embeddings = embeddingsPorts(node.parameters);
			return { inputs: embeddings.inputs, outputs: withErrorPort(embeddings.outputs, node.settings) };
		}
		case SENTIMENT_ANALYSIS_NODE_TYPE:
			// Version 1 has its one fixed output; version 2 has one per category.
			// Read off the resolved definition, as the server does: a node that
			// names no version resolves to the latest.
			if (definition.version < 2) return { inputs, outputs: withErrorPort(outputs, node.settings) };
			return { inputs, outputs: withErrorPort(sentimentOutputs(node.parameters), node.settings) };
		case CHAT_TRIGGER_NODE_TYPE:
			return { inputs: chatTriggerInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case RESPOND_TO_CHAT_NODE_TYPE:
			return { inputs: respondToChatInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case CHAIN_SUMMARIZATION_NODE_TYPE:
			// Version 1 declares fixed ports; only version 2 resolves them.
			if ((node.typeVersion ?? 1) < 2) return { inputs, outputs: withErrorPort(outputs, node.settings) };
			return { inputs: summarizationInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case TEXT_CLASSIFIER_NODE_TYPE:
			return { inputs, outputs: withErrorPort(classifierOutputs(node.parameters), node.settings) };
		case OPEN_AI_NODE_TYPE:
			return { inputs: openAiInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case MODEL_SELECTOR_NODE_TYPE:
			return { inputs: modelSelectorInputs(node.parameters), outputs: withErrorPort(outputs, node.settings) };
		case AGENT_NODE_TYPE:
		case AGENT_TOOL_NODE_TYPE:
		case CHAIN_LLM_NODE_TYPE:
			return { inputs: modelRootInputs(node.parameters, inputs), outputs: withErrorPort(outputs, node.settings) };
		default:
			return { inputs, outputs: withErrorPort(outputs, node.settings) };
	}
}

const FALLBACK_MODEL_PORT: Port = {
	name: 'fallbackModel',
	displayName: 'Fallback Model',
	kind: 'ai_languageModel',
	required: true,
	maxConnections: 1
};

/**
 * The inputs of a node that takes one chat model and, with its fallback switch
 * on, a second: nodes/agent_options.go `withFallbackPort`. Only the stored
 * boolean true turns it on, as Go reads it.
 */
function modelRootInputs(parameters: Node['parameters'], declared: Port[]): Port[] {
	if (parameters?.['needsFallback'] !== true) return declared;
	return declared.flatMap((port) => (port.kind === 'ai_languageModel' ? [port, FALLBACK_MODEL_PORT] : [port]));
}

/** nodes/model_selector.go MaxSelectorModels. */
const MAX_SELECTOR_MODELS = 10;

/** One model input for each of a Model Selector's models: nodes/model_selector.go `modelSelectorPorts`. */
function modelSelectorInputs(parameters: Node['parameters']): Port[] {
	const declared = parameters?.['numberInputs'];
	const count = typeof declared === 'number' && declared >= 2 ? Math.min(Math.trunc(declared), MAX_SELECTOR_MODELS) : 2;
	return Array.from({ length: count }, (_, index) => ({
		name: `model${index + 1}`,
		displayName: `Model ${index + 1}`,
		kind: 'ai_languageModel',
		required: true,
		maxConnections: 1
	}));
}

/**
 * A Text Classifier's outputs are its categories, named by position and
 * labelled by category, then Other when Options > When No Clear Match adds it:
 * nodes/ai_chains.go `classifierPorts`. A category set the server rejects (no
 * rows, a blank or repeated name, too many, a misshapen collection, an Other
 * branch beside a category named other) draws the one placeholder output the
 * server declares for it.
 */
function classifierOutputs(parameters: Node['parameters']): Port[] {
	const placeholder: Port[] = [{ name: '0', displayName: 'Category 1', kind: 'main' }];
	const collection = parameters?.['categories'];
	if (collection === undefined || collection === null || isExpression(collection)) return placeholder;
	if (typeof collection !== 'object' || Array.isArray(collection)) return placeholder;
	const rows = (collection as { values?: unknown }).values;
	if (!Array.isArray(rows) || rows.length === 0 || rows.length > MAX_CLASSIFIER_CATEGORIES) return placeholder;
	const names: string[] = [];
	for (const row of rows) {
		if (row === null || typeof row !== 'object' || Array.isArray(row)) return placeholder;
		const cell = (row as { category?: unknown }).category;
		const name = (isExpression(cell) ? 'expression' : typeof cell === 'string' ? cell : '').trim();
		if (name === '' || names.includes(name)) return placeholder;
		names.push(name);
	}
	const options = parameters?.['options'];
	const optionsObject = options && typeof options === 'object' && !Array.isArray(options) ? options : undefined;
	const fallback = (optionsObject as { fallback?: unknown } | undefined)?.fallback;
	if (fallback !== undefined && fallback !== null && typeof fallback !== 'string') return placeholder;
	const other = typeof fallback === 'string' && fallback.trim() === 'other';
	if (typeof fallback === 'string' && fallback !== '' && fallback !== 'discard' && fallback !== 'other') return placeholder;
	if (other && (names.includes('other') || names.length >= MAX_CLASSIFIER_CATEGORIES)) return placeholder;
	const fallbackCategory = (optionsObject as { fallbackCategory?: unknown } | undefined)?.fallbackCategory;
	if (typeof fallbackCategory === 'string') {
		const named = fallbackCategory.trim();
		if (named !== '' && !names.includes(named) && !(named === 'other' && other)) return placeholder;
	}
	const outputs: Port[] = names.map((name, index) => ({ name: String(index), displayName: name, kind: 'main' }));
	if (other) outputs.push({ name: String(outputs.length), displayName: 'Other', kind: 'main' });
	return outputs;
}

/**
 * A Switch's outputs are its rules. The port *name* is the rule's position as a
 * string — n8n identifies an output positionally, so a renamed branch keeps
 * landing on the same wire and only its label moves.
 *
 * A rule set the server rejects — absent, wrongly shaped, empty, longer than
 * the ceiling, or holding an entry that is not an object — has no ports to
 * mirror, so the canvas draws the same single branch the server declares.
 * Drawing the branches of a configuration the compiler refuses would offer
 * wires that cannot be saved.
 */
function switchOutputs(parameters: Node['parameters']): Port[] {
	const list = switchRuleList(parameters);
	if (!list || list.length === 0 || list.length > MAX_SWITCH_OUTPUTS) return [RULE_ONE_PORT];
	if (list.some((entry) => entry === null || typeof entry !== 'object' || Array.isArray(entry))) {
		return [RULE_ONE_PORT];
	}

	const outputs: Port[] = list.map((entry, index) => {
		const rule = entry as { outputKey?: unknown; renameOutput?: unknown };
		const outputKey = typeof rule.outputKey === 'string' ? rule.outputKey : '';
		const renameOutput = typeof rule.renameOutput === 'string' ? rule.renameOutput : '';
		return {
			name: String(index),
			displayName: outputKey || renameOutput || `Rule ${index + 1}`,
			kind: 'main'
		};
	});
	if (parameters?.['fallbackOutput'] === 'extra') {
		outputs.push({ name: String(outputs.length), displayName: 'Fallback', kind: 'main' });
	}
	return outputs;
}

/** The rules parameter, in either shape a document may hold it. */
function switchRuleList(parameters: Node['parameters']): unknown[] | null {
	const rules = parameters?.['rules'] as { values?: unknown } | undefined;
	if (Array.isArray(rules)) return rules;
	// n8n nests them under `values`; both forms are accepted so an import needs
	// no rewriting.
	const values = rules?.values;
	return Array.isArray(values) ? values : null;
}

/** Merge takes as many streams as it was told to, within the cap. */
function mergeInputs(parameters: Node['parameters']): Port[] {
	const declared = parameters?.['numberInputs'];
	let count = 2;
	if (typeof declared === 'number' && declared >= 2) count = Math.trunc(declared);
	if (count > MAX_MERGE_INPUTS) count = MAX_MERGE_INPUTS;

	const inputs: Port[] = [];
	for (let index = 0; index < count; index++) {
		inputs.push({ name: `input${index + 1}`, displayName: `Input ${index + 1}`, kind: 'main' });
	}
	return inputs;
}

/**
 * The branch operations fork, so they carry a second output; every other
 * operation keeps the definition's list, and the canvas never shows a fork an
 * insert cannot take.
 *
 * The two ports are named `true` and `false` — the outcome the operation tests
 * for and the one it does not — because a port's identity has to hold while
 * its label follows the configuration. Two ports sharing one name is what made
 * the second unreachable: a connection's port is resolved by name, so every
 * wire landed on the first branch.
 */
function datastoreOutputs(parameters: Node['parameters'], declared: Port[]): Port[] {
	const operation = parameters?.['operation'];
	if (operation === 'ifExists') {
		return [
			{ name: 'true', displayName: m.canvas_port_row_found(), kind: 'main' },
			{ name: 'false', displayName: m.canvas_port_no_row(), kind: 'main' }
		];
	}
	if (operation === 'ifNotExists') {
		return [
			{ name: 'true', displayName: m.canvas_port_no_row(), kind: 'main' },
			{ name: 'false', displayName: m.canvas_port_row_found(), kind: 'main' }
		];
	}
	return declared;
}

const MAIN_PORT: Port = { name: 'main', kind: 'main' };
const EMBEDDING_PORT: Port = { name: 'embedding', kind: 'ai_embedding' };
const DOCUMENT_PORT: Port = { name: 'document', kind: 'ai_document' };
const TOOL_PORT: Port = { name: 'tool', kind: 'ai_tool' };
const VECTOR_STORE_PORT: Port = { name: 'vectorStore', kind: 'ai_vectorStore' };
/** What a retrieve-mode store needs: one embeddings model, and the compiler refuses it without. */
const RETRIEVE_EMBEDDING_PORT: Port = { ...EMBEDDING_PORT, required: true, maxConnections: 1 };
/** nodes/reranker_cohere.go `rerankerPort`: what a store with Rerank results on requires while it searches. */
const RERANKER_PORT: Port = { name: 'reranker', displayName: 'Reranker', kind: 'ai_reranker', required: true, maxConnections: 1 };

/**
 * Go's textValue (nodes/http.go) followed by TrimSpace: an absent, null or
 * empty value is the fallback, a string is itself, and any other JSON value
 * becomes its JSON text. None of those last ones names a mode, but they are
 * not empty either, so they must not fall through to the `operation`.
 */
function goText(value: unknown, fallback: string): string {
	if (value === null || value === undefined) return fallback.trim();
	if (typeof value === 'string') return (value === '' ? fallback : value).trim();
	return (JSON.stringify(value) ?? fallback).trim();
}

/** Whether the document carries a `mode` key at all, which is all Go's `_, hasMode := parameters["mode"]` asks. */
function hasModeKey(parameters: Node['parameters']): boolean {
	return parameters !== undefined && parameters !== null && Object.hasOwn(parameters, 'mode') && parameters['mode'] !== undefined;
}

/**
 * The mode a vector store runs in: nodes/rag.go `vectorStoreModeOf`, line for line.
 *
 * `retrieve` is only ever a *mode* — a native graph's `operation: retrieve`
 * kept meaning a search. The lower-cased switch never sees the mixed-case
 * "getMany"; it arrives through the default arm unchanged, and Go's
 * `vectorStorePortsFor` matches it there. The golden pins the oddity (a
 * "GETMANY" mode resolves to the plain main ports on the server), so it is
 * reproduced rather than tidied.
 */
function vectorStoreModeOf(parameters: Node['parameters']): string {
	let mode = goText(parameters?.['mode'], '');
	if (mode.toLowerCase() === 'retrieve') return 'retrieve';
	if (mode === '') mode = goText(parameters?.['operation'], 'insert');
	switch (mode.toLowerCase()) {
		case 'insert':
			return 'insert';
		case 'get_many':
		case 'load':
		case 'retrieve':
		case 'search':
			return 'getMany';
		case 'retrieve-as-tool':
		case 'retrieve_as_tool':
		case 'retrieveastool':
			return 'retrieve-as-tool';
		case 'delete':
			return 'delete';
		default:
			return mode;
	}
}

/**
 * The ports a vector store has in its mode: nodes/rag.go `vectorStorePortsFor`.
 *
 * A native graph that sets only `operation` stays on main in and out. Once a
 * `mode` key is present — an n8n import writes one, and so does choosing it in
 * the inspector — insert and Get Many take their embeddings (and documents) on
 * typed ports, and the retrieve modes hand the store itself, or its tool, to
 * the node that queries it.
 */
function vectorStorePorts(parameters: Node['parameters']): { inputs: Port[]; outputs: Port[] } {
	const ports = vectorStoreModePorts(parameters);
	// Only the stored boolean true turns it on, as Go reads it.
	const reranks =
		parameters?.['useReranker'] === true && ['getMany', 'retrieve-as-tool', 'retrieve'].includes(vectorStoreModeOf(parameters));
	return reranks ? { ...ports, inputs: [...ports.inputs, RERANKER_PORT] } : ports;
}

function vectorStoreModePorts(parameters: Node['parameters']): { inputs: Port[]; outputs: Port[] } {
	const mainToMain = { inputs: [MAIN_PORT], outputs: [MAIN_PORT] };
	switch (vectorStoreModeOf(parameters)) {
		case 'insert':
			return hasModeKey(parameters) ? { inputs: [EMBEDDING_PORT, DOCUMENT_PORT], outputs: [MAIN_PORT] } : mainToMain;
		case 'getMany':
			return hasModeKey(parameters) ? { inputs: [MAIN_PORT, EMBEDDING_PORT], outputs: [MAIN_PORT] } : mainToMain;
		case 'retrieve-as-tool':
			return { inputs: [EMBEDDING_PORT], outputs: [TOOL_PORT] };
		case 'retrieve':
			return { inputs: [RETRIEVE_EMBEDDING_PORT], outputs: [VECTOR_STORE_PORT] };
		default:
			return mainToMain;
	}
}

/**
 * The embeddings node: nodes/rag.go `embeddingsPortsFor`. In cluster mode (what
 * an n8n import writes) it is a sub-node of the store, with no input and only
 * the embedding output; otherwise it also embeds the items on main.
 */
function embeddingsPorts(parameters: Node['parameters']): { inputs: Port[]; outputs: Port[] } {
	if (goText(parameters?.['mode'], '').toLowerCase() === 'cluster') {
		return { inputs: [], outputs: [EMBEDDING_PORT] };
	}
	return { inputs: [MAIN_PORT], outputs: [MAIN_PORT, EMBEDDING_PORT] };
}

/** The memory a chat that shows earlier messages from memory reads them through. */
const CHAT_MEMORY_PORT: Port = {
	name: 'memory',
	displayName: 'Memory',
	kind: 'ai_memory',
	required: true,
	maxConnections: 1
};

/**
 * The memory input of a chat whose options are one expression: whether it shows
 * earlier messages from memory is unknown, so a connected memory is kept and
 * none is required. nodes/chat.go `chatUnknownMemoryPort`.
 */
const CHAT_UNKNOWN_MEMORY_PORT: Port = {
	name: 'memory',
	displayName: 'Memory',
	kind: 'ai_memory',
	maxConnections: 1
};

/**
 * The Chat Trigger's inputs: nodes/chat.go `chatTriggerPorts`.
 * options.loadPreviousSession holding exactly the string `memory` gives it one;
 * Go compares the stored string as it is, so no trimming or case folding here.
 * Options that are one expression give it an optional one.
 */
function chatTriggerInputs(parameters: Node['parameters']): Port[] {
	const options = parameters?.['options'];
	if (isExpression(options)) return [CHAT_UNKNOWN_MEMORY_PORT];
	if (options === null || typeof options !== 'object' || Array.isArray(options)) return [];
	return (options as Record<string, unknown>)['loadPreviousSession'] === 'memory' ? [CHAT_MEMORY_PORT] : [];
}

const RESPOND_TO_CHAT_MEMORY_PORT: Port = {
	name: 'memory',
	displayName: 'Memory',
	kind: 'ai_memory',
	maxConnections: 1
};

/**
 * The memory input of a Respond to Chat whose options, or whose
 * options.memoryConnection, are one expression: whether the message goes to
 * memory is unknown, so a connected memory is kept and none is required.
 * nodes/respond_to_chat.go `respondToChatUnknownMemoryPort`.
 */
const RESPOND_TO_CHAT_UNKNOWN_MEMORY_PORT: Port = {
	name: 'memory',
	displayName: 'Memory',
	kind: 'ai_memory',
	maxConnections: 1
};

/**
 * Respond to Chat's inputs: nodes/respond_to_chat.go `respondToChatPorts`.
 * Main always; the memory input only when options.memoryConnection is exactly
 * true, as Go reads the stored boolean, and an optional one when options or
 * options.memoryConnection are one expression.
 */
function respondToChatInputs(parameters: Node['parameters']): Port[] {
	const main: Port = { name: 'main', kind: 'main' };
	const options = parameters?.['options'];
	if (isExpression(options)) return [main, RESPOND_TO_CHAT_UNKNOWN_MEMORY_PORT];
	if (options === null || typeof options !== 'object' || Array.isArray(options)) return [main];
	const remember = (options as Record<string, unknown>)['memoryConnection'];
	if (isExpression(remember)) return [main, RESPOND_TO_CHAT_UNKNOWN_MEMORY_PORT];
	return remember === true ? [main, RESPOND_TO_CHAT_MEMORY_PORT] : [main];
}

const SUMMARY_MODEL_PORT: Port = {
	name: 'model',
	displayName: 'Chat Model',
	kind: 'ai_languageModel',
	required: true,
	maxConnections: 1
};

/**
 * The Summarization Chain's inputs from version 2: nodes/ai_summarization.go
 * `summarizationV2Inputs`. Reading documents from a loader replaces the main
 * input with a document port; advanced chunking adds a text splitter port.
 */
function summarizationInputs(parameters: Node['parameters']): Port[] {
	if (goText(parameters?.['operationMode'], 'nodeInputJson') === 'documentLoader') {
		return [
			SUMMARY_MODEL_PORT,
			{ name: 'document', displayName: 'Document', kind: 'ai_document', required: true, maxConnections: 1 }
		];
	}
	const ports: Port[] = [MAIN_PORT, SUMMARY_MODEL_PORT];
	if (goText(parameters?.['chunkingMode'], 'simple') === 'advanced') {
		ports.push({ name: 'splitter', displayName: 'Text Splitter', kind: 'ai_textSplitter', maxConnections: 1 });
	}
	return ports;
}

const OPEN_AI_TOOLS_PORT: Port = { name: 'tools', kind: 'ai_tool', displayName: 'Tools' };

/**
 * The OpenAI node's inputs: nodes/openai_app.go `appModelPortsFor`. Only
 * Message a Model (text/message, or text with no operation) takes a tools
 * port. A resource or operation that is not a plain string is read only by
 * the run, so the port stays for it.
 */
function openAiInputs(parameters: Node['parameters']): Port[] {
	const resource = storedText(parameters?.['resource'], 'text');
	const operation = storedText(parameters?.['operation'], '');
	if (resource === undefined || operation === undefined) return [MAIN_PORT, OPEN_AI_TOOLS_PORT];
	if (resource !== 'text') return [MAIN_PORT];
	return operation === '' || operation === 'message' ? [MAIN_PORT, OPEN_AI_TOOLS_PORT] : [MAIN_PORT];
}

/** A stored string as nodes/openai_app.go `appPortText` reads it: the fallback for absent or empty, undefined for anything not a string. */
function storedText(value: unknown, fallback: string): string | undefined {
	if (value === null || value === undefined || value === '') return fallback;
	return typeof value === 'string' ? value : undefined;
}

/** nodes/ai_sentiment.go DefaultSentimentCategories and MaxSentimentCategories. */
const DEFAULT_SENTIMENT_CATEGORIES = 'Positive, Neutral, Negative';
const MAX_SENTIMENT_CATEGORIES = 16;

/**
 * The Sentiment Analysis outputs from version 2: nodes/ai_sentiment.go
 * `sentimentPorts`. One output per category in Options > Sentiment Categories,
 * a comma-separated text, named by position and labelled by category; the
 * default three when the option is absent. A list the server refuses (not
 * text, an expression, empty, a blank entry, a repeat in any case, more than
 * the ceiling) draws the one placeholder output the server declares for it.
 */
function sentimentOutputs(parameters: Node['parameters']): Port[] {
	const placeholder: Port[] = [{ name: '0', displayName: 'Category 1', kind: 'main' }];
	const options = parameters?.['options'];
	const optionsObject = options && typeof options === 'object' && !Array.isArray(options) ? options : undefined;
	let text = (optionsObject as { categories?: unknown } | undefined)?.categories;
	if (text === undefined || text === null) text = DEFAULT_SENTIMENT_CATEGORIES;
	if (typeof text !== 'string' || text.trim() === '') return placeholder;
	const entries = text.split(',');
	if (entries.length > MAX_SENTIMENT_CATEGORIES) return placeholder;
	const names: string[] = [];
	const folded: string[] = [];
	for (const entry of entries) {
		const name = entry.trim();
		if (name === '' || folded.includes(name.toLowerCase())) return placeholder;
		names.push(name);
		folded.push(name.toLowerCase());
	}
	return names.map((name, index) => ({ name: String(index), displayName: name, kind: 'main' }));
}

function createID(): string {
	return crypto.randomUUID();
}
