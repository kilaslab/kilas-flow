// Types only: pages that never draw a canvas read documents too, and one value
// from this package brings all of it along.
import type { Edge as FlowEdge, MarkerType, Node as FlowNode } from '@xyflow/svelte';

import type { Connection, Definition, Document, Item, Node as WorkflowNode } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';
import { decodeEscapes, hasPlaceholder } from './expression-escapes';
import { UNSUPPORTED_TYPE } from './catalog';
import { isAnnotation, mainPorts, nodeShape, placeholderDefinition, portsInRows, tallTile } from './node-visual';
import { resolvedPorts } from './ports';
import type { CanvasValidationIssue } from './validation';

export type PropertyScope = 'parameters' | 'settings';

export type EditorNodeData = {
	definition: Definition;
	/**
	 * The document's node, for all but where it is: a node that only moved
	 * keeps the object it was drawn from (reconcileCanvas), so `position` here
	 * may be an older one. The Flow node's own `position` is the current one.
	 */
	workflowNode: WorkflowNode;
	validationMessage?: string;
	// Whether the document pins this node's output, by its name: a manual run
	// feeds the pinned items instead of executing the node. The P key writes it.
	pinned?: boolean;
};

export type EditorFlowNode = FlowNode<EditorNodeData, 'workflow'>;
export type EditorFlowEdge = FlowEdge<{ connection: Connection; validationMessage?: string }, 'smoothstep' | 'default'> & {
	data: { connection: Connection; validationMessage?: string };
};

export type CanvasDocument = {
	nodes: EditorFlowNode[];
	edges: EditorFlowEdge[];
	toDocument: (base: Document) => Document;
};

export function createWorkflowNode(
	definition: Definition,
	position: { x: number; y: number },
	newNodeID: () => string = createID,
	takenNames: Iterable<string> = []
): WorkflowNode {
	const parameters = valuesFromDefinitions(definition.parameters ?? []);
	const settings = valuesFromDefinitions(definition.sharedSettings ?? []);
	const pathKey = mintedPathKey(definition);
	if (pathKey) parameters[pathKey] = createWebhookPath();

	return {
		id: newNodeID(),
		name: uniqueNodeName(definition.displayName, takenNames),
		type: definition.type,
		typeVersion: definition.version,
		position: { ...position },
		...(Object.keys(parameters).length > 0 ? { parameters } : {}),
		...(Object.keys(settings).length > 0 ? { settings } : {})
	};
}

/**
 * The parameter of a trigger whose path a new node gets minted for it: the
 * path parameter its webhook declaration names, when that is a text field
 * with no default of its own. A Webhook, Form or chat trigger then answers at
 * a path as soon as it is placed, the way n8n gives each new webhook node a
 * random path, instead of starting flagged for an empty required field. The
 * path is only a label here (the public route is minted per node on save), so
 * a duplicate keeps it as it is, as an import does. A trigger whose path has
 * a default (an API endpoint's "/") keeps it, since that path is meant to be
 * read and edited.
 */
export function mintedPathKey(definition: Definition): string | null {
	const key = definition.webhook?.pathParameter;
	if (!key) return null;
	const property = (definition.parameters ?? []).find((entry) => entry.key === key);
	if (!property || property.kind !== 'string' || (property.default != null && property.default !== '')) return null;
	return key;
}

/** A path no other node has: a random UUID, as text. */
export function createWebhookPath(): string {
	return crypto.randomUUID();
}

// Spacing is a function of the tile, not a round number: a node is 68px wide
// under a 128px name. Pitch tracks layout.ts tidy defaults (rankSep 80 /
// nodeSep 44) so hand-placed steps and Tidy land on the same denser rhythm.
export const COLUMN = 152;
const ROW = 136;
/** The pitch a step after a labelled output uses: one label width wider, so
 *  the new tile clears the true/false or branch names its source prints. */
export const BRANCH_COLUMN = COLUMN + 24;
/**
 * How far under its consumer a node that fills a slot goes. The slots' names
 * and their "+" buttons end 122px below the consumer's top, and the toolbar
 * of the new node, which is selected, takes 38px above it: any closer and the
 * toolbar lies over the "+" of the next slot to fill.
 */
export const SLOT_ROW = 184;
/** The tile the pitch is made for (`w-17`); what is over it is the gap between two. */
const TILE_WIDTH = 68;

/**
 * The pitch to the step after a tile `width` wide. A hub is two to three tiles
 * wide, so the ordinary column put the next step against its edge or under it.
 */
export function columnAfter(width: number, outputs: number): number {
	const labels = outputs > 1 ? BRANCH_COLUMN - COLUMN : 0;
	return Math.max(COLUMN, Math.round(width) + COLUMN - TILE_WIDTH) + (portsInRows(outputs) ? 3 * labels : labels);
}

export function nextNodePosition(index: number): { x: number; y: number } {
	return { x: 60 + (index % 4) * COLUMN, y: 60 + Math.floor(index / 4) * ROW };
}

/**
 * Where a step added from an output port belongs: one column to the right of the
 * node it continues, pushed down a row at a time until it lands somewhere empty.
 *
 * Counting the port's existing connections would not work — the button that
 * adds the step only exists while the port has none — so the second branch of
 * an IF would land exactly on the first. Testing the destination against every
 * node also covers a node the user dragged there earlier.
 *
 * `column` widens the pitch: a node with named outputs (an IF's true/false, a
 * Switch's branches) carries its labels to the right of the tile, and a step
 * dropped at the ordinary column used to sit inside them.
 */
export function positionAfter(source: { x: number; y: number }, occupied: Occupied[], column: number = COLUMN): { x: number; y: number } {
	const candidate = { x: source.x + column, y: source.y };
	while (occupied.some((node) => inTheWay(node, candidate))) {
		candidate.y += ROW;
	}
	return candidate;
}

/** A node already on the canvas: where its corner is, its width when it is wider than a tile, and how far a tall one reaches above that corner, which is as far as it reaches below. */
export type Occupied = { x: number; y: number; width?: number; above?: number };

/**
 * Whether a tile put at `candidate` would sit on `node`, or on its name.
 *
 * A tile is 68px under a 128px label, so anything closer than this overlaps
 * something the reader needs. Both bounds stay under the grid pitch, so a node
 * in the neighbouring column or row never counts as a collision. A hub is two
 * to three tiles wide, and it is in the way for all of its width.
 */
function inTheWay(node: Occupied, candidate: { x: number; y: number }, clear: { x: number; y: number } = { x: 128, y: 120 }): boolean {
	const right = candidate.x - node.x;
	return right > -clear.x && right < Math.max(clear.x, (node.width ?? 0) + clear.x - TILE_WIDTH) && Math.abs(node.y - candidate.y) < clear.y + (node.above ?? 0);
}

/**
 * Where a node added with nothing to continue from belongs: at `preferred`
 * (the middle of what the user can see), pushed down a row at a time until it
 * lands somewhere empty.
 *
 * Every such node used to land on the exact centre of the view, so three in a
 * row were one visible tile with two hidden under it. Down rather than across:
 * a chain runs left to right through the middle of the view, and the row under
 * it is the nearest place that is both empty and still on screen.
 *
 * `clear` is how far, on each axis, another node's corner has to be for the
 * spot to count as empty. The default is a tile under its name; a sticky note
 * passes its own size, so it does not land over the steps it would cover.
 */
export function positionFree(
	preferred: { x: number; y: number },
	occupied: Occupied[],
	clear: { x: number; y: number } = { x: 128, y: 120 }
): { x: number; y: number } {
	const candidate = { ...preferred };
	while (occupied.some((node) => inTheWay(node, candidate, clear))) {
		candidate.y += ROW;
	}
	return candidate;
}

/**
 * The offset a pasted fragment lands at: `offset`, moved down a row at a time
 * until none of its nodes sits on a node already on the canvas. The fragment
 * moves as one piece, so its own layout is kept.
 */
export function freeOffset(
	fragment: { x: number; y: number }[],
	offset: { x: number; y: number },
	occupied: { x: number; y: number }[]
): { x: number; y: number } {
	const next = { ...offset };
	const blocked = () =>
		fragment.some((node) => occupied.some((other) => Math.abs(other.x - (node.x + next.x)) < 128 && Math.abs(other.y - (node.y + next.y)) < 120));
	while (blocked()) next.y += ROW;
	return next;
}

/**
 * Where a node added for an attachment slot belongs: directly under the node
 * that owns the slot, where the slot's handle and its dashed "+" are, and pushed
 * one column to the right at a time until nothing is in the way.
 *
 * The mirror of `positionAfter`, which continues a main wire to the right. A
 * model, a memory or a tool is not a next step, and putting it there left the
 * wire to its slot doubling back under the tile it came from.
 */
export function positionBelow(owner: { x: number; y: number }, occupied: Occupied[]): { x: number; y: number } {
	const candidate = { x: owner.x, y: owner.y + SLOT_ROW };
	while (occupied.some((node) => inTheWay(node, candidate))) {
		candidate.x += COLUMN;
	}
	return candidate;
}

export function resolveDefinition(
	nodeType: string,
	typeVersion: number | undefined | null,
	definitions: Definition[]
): Definition | null {
	let best: Definition | null = null;
	for (const candidate of definitions) {
		if (candidate.type !== nodeType) continue;
		if (typeVersion === undefined || typeVersion === null) {
			if (best === null || candidate.version > best.version) best = candidate;
			continue;
		}
		if (candidate.version > typeVersion) continue;
		if (best === null || best.version > typeVersion || candidate.version > best.version) best = candidate;
	}
	if (best !== null) return best;
	// Nothing registered at or below the stored version: fall back to the
	// latest registered, so an imported node always opens its inspector.
	for (const candidate of definitions) {
		if (candidate.type !== nodeType) continue;
		if (best === null || candidate.version > best.version) best = candidate;
	}
	return best;
}

export function documentFromCanvas(document: Document, definitions: Definition[], validationIssues: CanvasValidationIssue[] = []): CanvasDocument {
	const { nodeIssues, edgeIssues } = issuesByTarget(validationIssues);
	const labels = nodeLabels(document);
	const pinned = pinnedNames(document);
	const nodes = (document.nodes ?? []).map((workflowNode) => projectNode(workflowNode, document, definitions, nodeIssues.get(workflowNode.id), pinned.has(workflowNode.name)));
	const edges = (document.connections ?? []).map((connection) => projectEdge(connection, labels, edgeIssues.get(connection.id)));

	return {
		nodes,
		edges,
		toDocument: (base) => documentFromFlow(base, nodes, edges)
	};
}

/** The node names the document pins data for. An empty pin (`[]`) is a pin. */
export function pinnedNames(document: Document): Set<string> {
	return new Set(Object.keys(document.pinData ?? {}));
}

/**
 * What built each projected node's and edge's `data`, so a later projection
 * can tell whether the object Svelte Flow holds still describes the document.
 * Keyed by `data` because Flow copies its nodes (`{...node, measured}`) but
 * never their data.
 */
const projectedFrom = new WeakMap<object, { source: WorkflowNode | Connection; definitions: Definition[] | null }>();

/**
 * documentFromCanvas for a canvas that is already on screen.
 *
 * A keystroke in the inspector replaces one node object in the draft, and
 * re-projecting the rest cost a rebuild of every node — and, because Svelte
 * Flow keys its measurements to the object it was given, a re-measure of
 * every tile (BUG-pzkpfr). Here every node and connection the document
 * carried over by reference keeps the very object Flow holds, measurements
 * included; only what changed is rebuilt, and arrays in which nothing changed
 * come back as they were.
 *
 * `selection` is what the editor holds selected; it is written onto the
 * objects whose flag disagrees, and onto nothing else.
 */
export function reconcileCanvas(
	held: { nodes: EditorFlowNode[]; edges: EditorFlowEdge[] },
	document: Document,
	definitions: Definition[],
	validationIssues: CanvasValidationIssue[],
	selection: { nodeIDs: ReadonlySet<string>; edgeIDs: ReadonlySet<string> }
): { nodes: EditorFlowNode[]; edges: EditorFlowEdge[] } {
	const { nodeIssues, edgeIssues } = issuesByTarget(validationIssues);
	const pinned = pinnedNames(document);
	const heldNodes = new Map(held.nodes.map((node) => [node.id, node]));
	const nodes = (document.nodes ?? []).map((workflowNode) => {
		const message = nodeIssues.get(workflowNode.id);
		const isPinned = pinned.has(workflowNode.name);
		const current = heldNodes.get(workflowNode.id);
		const origin = current ? projectedFrom.get(current.data) : undefined;
		const drawnAlike = current && origin && origin.definitions === definitions && sameTile(current, workflowNode, document) && current.data.validationMessage === message && (current.data.pinned ?? false) === isPinned;
		let fresh: EditorFlowNode;
		if (drawnAlike && origin.source === workflowNode) {
			fresh = current;
		} else if (drawnAlike && sameButForPosition(origin.source as WorkflowNode, workflowNode)) {
			// Undo, redo and Tidy up move nodes and change nothing else about
			// them. A moved node is the same tile elsewhere, so it keeps its
			// `data` and its measurements: Svelte Flow draws a node without
			// them wherever it is, in view or not, takes the wires off it and
			// measures it again, and for 300 nodes that was one frame of 250 ms.
			origin.source = workflowNode;
			fresh = samePoint(current.position, workflowNode.position) ? current : { ...current, position: { ...workflowNode.position } };
		} else {
			fresh = projectNode(workflowNode, document, definitions, message, isPinned);
		}
		return withSelected(fresh, selection.nodeIDs.has(workflowNode.id));
	});

	const labels = nodeLabels(document);
	const heldEdges = new Map(held.edges.map((edge) => [edge.id, edge]));
	const edges = (document.connections ?? []).map((connection) => {
		const message = edgeIssues.get(connection.id);
		const current = heldEdges.get(connection.id);
		const reusable =
			current && projectedFrom.get(current.data!)?.source === connection && current.data?.validationMessage === message && current.ariaLabel === edgeLabel(connection, labels, message);
		return withSelected(reusable ? current : projectEdge(connection, labels, message), selection.edgeIDs.has(connection.id));
	});

	return { nodes: sameItems(nodes, held.nodes) ? held.nodes : nodes, edges: sameItems(edges, held.edges) ? held.edges : edges };
}

function withSelected<T extends { selected?: boolean }>(item: T, selected: boolean): T {
	return item.selected === selected ? item : { ...item, selected };
}

function samePoint(left: { x: number; y: number }, right: { x: number; y: number }): boolean {
	return left.x === right.x && left.y === right.y;
}

/**
 * Whether two states of one node differ in nothing but where it is. The other
 * fields are compared by reference: an edit replaces what it changes and
 * carries the rest over, so equal content behind two objects counts as a
 * change, which costs a redraw and is never wrong.
 */
function sameButForPosition(left: WorkflowNode, right: WorkflowNode): boolean {
	const before = left as unknown as Record<string, unknown>;
	const after = right as unknown as Record<string, unknown>;
	const keys = Object.keys(before);
	return keys.length === Object.keys(after).length && keys.every((key) => key === 'position' || (Object.hasOwn(after, key) && before[key] === after[key]));
}

function sameItems<T>(next: T[], held: T[]): boolean {
	return next.length === held.length && next.every((item, index) => item === held[index]);
}

/**
 * Every issue's message, gathered per node and per connection.
 *
 * A node can have several at once (two required fields left empty, or one and
 * a credential), and the badge and the accessible name read them all, in the
 * order they came, each once. Keeping only one per node made the second field
 * invisible until the first was filled.
 */
function issuesByTarget(validationIssues: CanvasValidationIssue[]) {
	const nodeIssues = new Map<string, string[]>();
	const edgeIssues = new Map<string, string[]>();
	for (const issue of validationIssues) {
		const [target, id] = issue.nodeID ? [nodeIssues, issue.nodeID] : issue.connectionID ? [edgeIssues, issue.connectionID] : [null, ''];
		if (!target) continue;
		const messages = target.get(id) ?? [];
		if (!messages.includes(issue.message)) messages.push(issue.message);
		target.set(id, messages);
	}
	const joined = (messages: Map<string, string[]>) => new Map([...messages].map(([id, list]) => [id, list.join('; ')]));
	return { nodeIssues: joined(nodeIssues), edgeIssues: joined(edgeIssues) };
}

function nodeLabels(document: Document): Map<string, string> {
	return new Map((document.nodes ?? []).map((node) => [node.id, node.name]));
}

function projectNode(
	workflowNode: WorkflowNode,
	document: Document,
	definitions: Definition[],
	validationMessage: string | undefined,
	pinned = false
): EditorFlowNode {
	const resolved = resolveDefinition(workflowNode.type, workflowNode.typeVersion, definitions);
	const definition = resolved ?? unavailableDefinition(workflowNode, document.connections ?? []);
	// The workflow node is shared, not cloned: the draft is immutable at
	// every mutation boundary, so the node object can never change under a
	// component that is reading it — and deep-cloning every node here is
	// what made one keystroke cost a full-canvas copy. Only the annotation
	// geometry below is derived, and it is derived from the parameters.
	const annotation = isAnnotation(definition);
	const tall = annotation ? null : tallTileOf(workflowNode, definition, document.connections ?? []);
	const data: EditorNodeData = { definition, workflowNode, validationMessage };
	if (pinned) data.pinned = true;
	// A placeholder's ports are read off the document's connections, so it is
	// never reused: a new wire can change them without touching the node.
	projectedFrom.set(data, { source: workflowNode, definitions: resolved ? definitions : null });
	return {
		id: workflowNode.id,
		type: 'workflow',
		position: { ...workflowNode.position },
		// A sticky note is a rectangle behind the graph, not a tile: it
		// carries its own size and takes no part in the flow.
		...(annotation
			? {
					style: `width: ${positiveSize(workflowNode.parameters?.width, 240)}px; height: ${positiveSize(workflowNode.parameters?.height, 160)}px`,
					zIndex: -1
				}
			: {}),
		// A tile with many ports is centred on the place an ordinary one has. Its
		// height is known before it is drawn, so that it is never seen to jump.
		...(tall ? { origin: [0, tall.above / tall.height] as [number, number], initialHeight: tall.height } : {}),
		data,
		ariaLabel: validationMessage ? `${workflowNode.name}: ${validationMessage}` : workflowNode.name,
		// What a screen reader says after the name: what the node is and what the
		// last run did (written by the tile, which reads the run), then Svelte
		// Flow's own line on which keys work here ("1" is its default flow id).
		domAttributes: { 'aria-describedby': `${nodeDescriptionID(workflowNode.id)} svelte-flow__node-desc-1` }
	};
}

/** An import's placeholder draws the ports its wires use, so a new wire can change its tile. */
function portsFollowWires(node: WorkflowNode): boolean {
	return node.type === UNSUPPORTED_TYPE;
}

/** Whether the tile on screen is still the one this node is cut from. Anything else that shapes it changes the node itself. */
function sameTile(held: EditorFlowNode, node: WorkflowNode, document: Document): boolean {
	return !portsFollowWires(node) || (held.initialHeight ?? null) === (tallTileOf(node, held.data.definition, document.connections ?? [])?.height ?? null);
}

/** The tall tile of a node with many main ports, from the same ports the tile draws (canvas-node.svelte). */
function tallTileOf(node: WorkflowNode, definition: Definition, connections: Connection[]): ReturnType<typeof tallTile> {
	const drawn = portsFollowWires(node)
		? placeholderDefinition(
				definition,
				new Set(connections.filter((wire) => wire.target.nodeId === node.id).map((wire) => wire.target.port)),
				new Set(connections.filter((wire) => wire.source.nodeId === node.id).map((wire) => wire.source.port))
			)
		: definition;
	const ports = resolvedPorts(node, drawn);
	return tallTile(nodeShape(drawn, ports), mainPorts(ports.inputs).length, mainPorts(ports.outputs).length);
}

/** The id of the element that describes a node to a screen reader (canvas-node.svelte). */
export function nodeDescriptionID(nodeID: string): string {
	return `kf-node-description-${nodeID}`;
}

function edgeLabel(connection: Connection, labels: Map<string, string>, validationMessage: string | undefined): string {
	// Named by the nodes' names, not their ids: a screen reader announcing a
	// connection has to say what it connects, and a UUID says nothing.
	const from = `${labels.get(connection.source.nodeId) ?? connection.source.nodeId} ${connection.source.port}`;
	const to = `${labels.get(connection.target.nodeId) ?? connection.target.nodeId} ${connection.target.port}`;
	const name = m.canvas_edge_name({ from, to });
	return validationMessage ? `${name}: ${validationMessage}` : name;
}

function projectEdge(connection: Connection, labels: Map<string, string>, validationMessage: string | undefined): EditorFlowEdge {
	// An attachment carries configuration, not items. It is drawn as a dashed
	// curve from below with no arrow, while a main wire is solid and ends in an
	// arrow, so the two connection kinds cannot be mistaken for each other at a
	// glance. (A main wire is a curve too when it runs forward: edge-path.ts.)
	const attachment = connection.kind !== 'main';
	const data = { connection: clone(connection), validationMessage };
	projectedFrom.set(data, { source: connection, definitions: null });
	return {
		id: connection.id,
		type: attachment ? 'default' : 'smoothstep',
		class: attachment ? 'kf-edge-attachment' : undefined,
		...(attachment ? {} : { markerEnd: { type: 'arrowclosed' as MarkerType, width: 14, height: 14, color: 'var(--xy-edge-stroke)' } }),
		source: connection.source.nodeId,
		sourceHandle: connection.source.port,
		target: connection.target.nodeId,
		targetHandle: connection.target.port,
		data,
		...(validationMessage ? { style: 'stroke: var(--destructive); stroke-width: 2px' } : {}),
		ariaLabel: edgeLabel(connection, labels, validationMessage)
	};
}

function tidyNumber(value: number): number {
	const rounded = Math.round(value);
	return Math.abs(value - rounded) < 1e-6 ? rounded : value;
}

export function documentFromFlow(base: Document, nodes: EditorFlowNode[], edges: EditorFlowEdge[]): Document {
	// A node or wire that did not change is carried over by reference, as every
	// other edit does it. Copying them all made letting go of one node of 300
	// redraw every tile: a 270 ms frame at the end of each drag. The held one is
	// the document's own; what the canvas carries in `data` is a copy.
	const nodeByID = new Map((base.nodes ?? []).map((node) => [node.id, node]));
	const wireByID = new Map((base.connections ?? []).map((wire) => [wire.id, wire]));
	return {
		...base,
		nodes: nodes.map(({ id, position: drawn, data }) => {
			// A tile that grows around its middle hands back sums such as -56.00000000000001.
			const position = { x: tidyNumber(drawn.x), y: tidyNumber(drawn.y) };
			const held = nodeByID.get(id) ?? data.workflowNode;
			return samePoint(held.position, position) ? held : { ...held, position: { x: position.x, y: position.y } };
		}),
		connections: edges.map(({ id, data, source, sourceHandle, target, targetHandle }) => {
			const held = wireByID.get(id) ?? data.connection;
			const next = { source: { nodeId: source, port: sourceHandle ?? held.source.port }, target: { nodeId: target, port: targetHandle ?? held.target.port } };
			const same = held.source.nodeId === next.source.nodeId && held.source.port === next.source.port && held.target.nodeId === next.target.nodeId && held.target.port === next.target.port;
			return same ? held : { ...held, ...next };
		})
	};
}

// The save body lives in its own module, so the workflows list can build one
// without loading the flow library this file imports.
export { toWorkflowInput } from './workflow-input';

export function updateNodeProperty(
	document: Document,
	nodeID: string,
	scope: PropertyScope,
	key: string,
	value: unknown
): Document {
	let found = false;
	// Only the edited node is rebuilt; every other node object is carried over
	// by reference. Cloning all of them here is what made a keystroke in one
	// field cost a copy of the whole canvas, and the projection downstream
	// re-renders only what actually changed.
	const nodes = (document.nodes ?? []).map((node) => {
		if (node.id !== nodeID) return node;
		found = true;
		return { ...node, [scope]: { ...((node[scope] ?? {}) as Record<string, unknown>), [key]: clone(value) } };
	});
	if (!found) return document;
	return { ...document, nodes };
}

/**
 * Sets or clears one credential reference on a node.
 *
 * The document records only the credential ID; the secret itself never enters
 * workflow JSON, so an export or an n8n-style copy carries no credential
 * material.
 */
export function updateNodeCredential(document: Document, nodeID: string, typeID: string, credentialID: string): Document {
	let found = false;
	const nodes = (document.nodes ?? []).map((node) => {
		if (node.id !== nodeID) return node;
		found = true;
		const credentials = { ...((node.credentials ?? {}) as Record<string, string>) };
		if (credentialID) {
			credentials[typeID] = credentialID;
		} else {
			delete credentials[typeID];
		}
		const next = { ...node };
		if (Object.keys(credentials).length > 0) {
			next.credentials = credentials;
		} else {
			delete next.credentials;
		}
		return next;
	});
	if (!found) return document;
	return { ...document, nodes };
}

/**
 * Whether two documents save as the same JSON, whatever order their keys are
 * in. It answers what `stableJSON(left) === stableJSON(right)` does, without
 * writing either out: the editor asks after every edit, and two texts of a
 * 300-node workflow took 8 ms each time.
 */
export function workflowDocumentEquals(left: Document, right: Document): boolean {
	return sameJSON(left, right);
}

function sameJSON(left: unknown, right: unknown): boolean {
	if (left === right) return true;
	if (left === null || right === null || typeof left !== 'object' || typeof right !== 'object') {
		// What JSON writes alike is alike: NaN and null, 0 and -0.
		return (left === null || typeof left !== 'object') && (right === null || typeof right !== 'object') && JSON.stringify(left) === JSON.stringify(right);
	}
	if (Array.isArray(left) || Array.isArray(right)) {
		return Array.isArray(left) && Array.isArray(right) && left.length === right.length && left.every((item, index) => sameJSON(item, right[index]));
	}
	const before = left as Record<string, unknown>;
	const after = right as Record<string, unknown>;
	const keys = writtenKeys(before);
	return keys.length === writtenKeys(after).length && keys.every((key) => Object.hasOwn(after, key) && after[key] !== undefined && sameJSON(before[key], after[key]));
}

/** The keys JSON writes out: one holding undefined is dropped, as if absent. */
function writtenKeys(object: Record<string, unknown>): string[] {
	return Object.keys(object).filter((key) => object[key] !== undefined);
}

/**
 * A name no other node is using, n8n-style: "Set" then "Set1", "Set2".
 *
 * Expressions address nodes by name, so two nodes called "Set" make
 * `$('Set')` ambiguous and the second one unreachable. A name already ending
 * in a number counts up from it, which is what makes duplicating a duplicate
 * read as one more copy rather than "Set11".
 */
/**
 * The names of the nodes that run before one node: every node with a path of
 * item connections into it. They are what `$('Name')` can read there, and the
 * order is the order they appear in the document, so a list built from them
 * does not reshuffle while the user edits something unrelated.
 */
export function upstreamNodeNames(document: Document, nodeID: string): string[] {
	const sourcesOf = new Map<string, string[]>();
	for (const connection of document.connections ?? []) {
		if (connection.kind !== 'main') continue;
		const sources = sourcesOf.get(connection.target.nodeId) ?? [];
		sources.push(connection.source.nodeId);
		sourcesOf.set(connection.target.nodeId, sources);
	}
	const seen = new Set<string>();
	const pending = [...(sourcesOf.get(nodeID) ?? [])];
	while (pending.length > 0) {
		const next = pending.pop()!;
		if (next === nodeID || seen.has(next)) continue;
		seen.add(next);
		pending.push(...(sourcesOf.get(next) ?? []));
	}
	return (document.nodes ?? []).filter((node) => seen.has(node.id)).map((node) => node.name);
}

/**
 * Whether a run that starts at one node can get to another. An attachment counts
 * as a way there: a vector store is entered from its data loader.
 */
export function startLeadsTo(document: Document, startID: string, nodeID: string): boolean {
	const start = (document.nodes ?? []).find((node) => node.id === startID);
	if (!start || start.disabled) return false;
	const seen = new Set([startID]);
	for (const at of seen) {
		if (at === nodeID) return true;
		for (const { source, target } of document.connections ?? []) if (source.nodeId === at) seen.add(target.nodeId);
	}
	return false;
}

export function uniqueNodeName(desired: string, taken: Iterable<string>): string {
	const used = taken instanceof Set ? taken : new Set(taken);
	const base = desired.trim() === '' ? 'Node' : desired.trim();
	if (!used.has(base)) return base;

	const numbered = /^(\D*)(\d+)$/.exec(base);
	const stem = numbered && numbered[1] !== '' ? numbered[1] : base;
	let counter = numbered && numbered[1] !== '' ? Number(numbered[2]) + 1 : 1;
	while (used.has(`${stem}${counter}`)) counter += 1;
	return `${stem}${counter}`;
}

/**
 * Renames a node and rewrites every reference to it.
 *
 * A rename that left `$('Old name')` behind would break the workflow silently:
 * the expression still parses, the node it named is simply gone. The rewrite
 * covers every reference form the expression reader reads — `$('Name')`,
 * `$items('Name')`, `$node['Name']`, `$node.Name` and their optional and
 * spaced spellings — keeping each quoted name's quote style.
 *
 * The `original` capsule on an imported placeholder is skipped: it is a
 * verbatim copy of the source node, kept so an export returns it whole, and
 * rewriting inside it would corrupt that.
 */
export function renameNode(document: Document, nodeID: string, rawName: string): Document {
	const name = rawName.trim();
	const target = (document.nodes ?? []).find((node) => node.id === nodeID);
	if (!target || name === '' || name === target.name) return document;

	// The node's pin is keyed by its name, so the rename carries it — a pin
	// left under the old name would pin nothing.
	let { pinData } = document;
	if (pinData && pinData[target.name] !== undefined) {
		pinData = { ...pinData, [name]: pinData[target.name] };
		delete pinData[target.name];
	}

	return {
		...document,
		...(pinData === document.pinData ? {} : { pinData }),
		nodes: (document.nodes ?? []).map((node) => {
			// In a loop a node may read its own last run.
			const rewritten = rewriteNodeReferences(node, new Map([[target.name, name]]));
			return node.id === nodeID ? { ...rewritten, name } : rewritten;
		})
	};
}

/**
 * Inserts a detached set of nodes and connections — a paste, or a duplicate.
 *
 * Ids are regenerated and names made unique, because both operations produce a
 * second copy of something that already exists and the document's identity is
 * its ids and its names. Connections are remapped through the same table, and
 * so are the names its expressions read other nodes by, so a fragment never
 * lands pointing at the node it was copied from.
 */
export function insertNodes(
	document: Document,
	nodes: WorkflowNode[],
	connections: Connection[],
	offset: { x: number; y: number },
	newID: () => string = createID
): { document: Document; nodeIDs: string[] } {
	if (nodes.length === 0) return { document, nodeIDs: [] };

	const taken = new Set((document.nodes ?? []).map((node) => node.name));
	const idMap = new Map<string, string>();
	const renamed = new Map<string, string>();
	const placed = nodes.map((node) => {
		const id = newID();
		idMap.set(node.id, id);
		const name = uniqueNodeName(node.name, taken);
		taken.add(name);
		if (name !== node.name) renamed.set(node.name, name);
		return {
			...clone(node),
			id,
			name,
			position: { x: node.position.x + offset.x, y: node.position.y + offset.y }
		};
	});
	// All names in one pass: a new name can be the old name of another copy
	// ("Set" and "Set1" both copied), and must not be renamed once more.
	const inserted = renamed.size === 0 ? placed : placed.map((node) => rewriteNodeReferences(node, renamed));
	const rewired = connections.flatMap<Connection>((connection) => {
		const source = idMap.get(connection.source.nodeId);
		const target = idMap.get(connection.target.nodeId);
		// A connection to a node outside the fragment is dropped rather than
		// kept pointing at the original, which is the node the user is
		// duplicating.
		if (!source || !target) return [];
		return [{ ...clone(connection), id: newID(), source: { ...connection.source, nodeId: source }, target: { ...connection.target, nodeId: target } }];
	});

	return {
		document: {
			...document,
			nodes: [...(document.nodes ?? []), ...inserted],
			connections: [...(document.connections ?? []), ...rewired]
		},
		nodeIDs: inserted.map((node) => node.id)
	};
}

/** A copy of the named nodes, offset so the copy is visibly a second one. */
export function duplicateNodes(
	document: Document,
	nodeIDs: Iterable<string>,
	offset = { x: 40, y: 40 },
	newID: () => string = createID
): { document: Document; nodeIDs: string[] } {
	const wanted = new Set(nodeIDs);
	const nodes = (document.nodes ?? []).filter((node) => wanted.has(node.id));
	if (nodes.length === 0) return { document, nodeIDs: [] };
	const connections = (document.connections ?? []).filter(
		(connection) => wanted.has(connection.source.nodeId) && wanted.has(connection.target.nodeId)
	);
	return insertNodes(document, nodes, connections, offset, newID);
}

/**
 * Writes back the size a sticky note was dragged to.
 *
 * Size is a parameter rather than a canvas-only measurement, because it is part
 * of what the note *is*: an export of an n8n workflow carries the note's
 * dimensions, and discarding them would lose the layout on the way back.
 */
export function updateNodeSize(document: Document, nodeID: string, width: number, height: number): Document {
	let found = false;
	const nodes = (document.nodes ?? []).map((node) => {
		if (node.id !== nodeID) return node;
		found = true;
		return { ...node, parameters: { ...(node.parameters ?? {}), width: Math.round(width), height: Math.round(height) } };
	});
	if (!found) return document;
	return { ...document, nodes };
}

/**
 * n8n's D: disables the named nodes, or enables them again when every one of
 * them is already disabled. Enabling drops the flag rather than writing
 * `false`, so a node toggled twice saves exactly as it was. Nodes not named
 * keep their identity, which the canvas projection relies on.
 */
export function toggleNodesDisabled(document: Document, nodeIDs: readonly string[]): Document {
	const named = new Set(nodeIDs);
	const targets = (document.nodes ?? []).filter((node) => named.has(node.id));
	if (targets.length === 0) return document;
	const disable = targets.some((node) => !node.disabled);
	return {
		...document,
		nodes: (document.nodes ?? []).map((node) => {
			if (!named.has(node.id)) return node;
			if (disable) return { ...node, disabled: true };
			// eslint-disable-next-line @typescript-eslint/no-unused-vars
			const { disabled, ...enabled } = node;
			return enabled;
		})
	};
}

/**
 * Writes pins into the document: for each node ID, the items to pin as its
 * output, or null to unpin it.
 *
 * A pin is the node's entry in the document's pinData, keyed by name. What is
 * pinned is always given by the caller (a run's output, or what a person
 * typed), so nothing here can pin an empty output nobody asked for
 * (FEAT-70j6dn). Unpinning drops the entry, so a node pinned and unpinned
 * saves exactly as it was; a map left empty is dropped whole.
 */
export function setPinnedData(document: Document, pins: ReadonlyMap<string, Item[] | null>): Document {
	const targets = (document.nodes ?? []).filter((node) => pins.has(node.id));
	if (targets.length === 0) return document;
	// eslint-disable-next-line @typescript-eslint/no-unused-vars
	const { pinData: _previous, ...rest } = document;
	const entries = { ...(document.pinData ?? {}) };
	for (const node of targets) {
		const items = pins.get(node.id);
		if (items) entries[node.name] = items;
		else delete entries[node.name];
	}
	if (Object.keys(entries).length === 0) return rest;
	return { ...document, pinData: entries };
}

function rewriteNodeReferences(node: WorkflowNode, names: ReadonlyMap<string, string>): WorkflowNode {
	const next = clone(node);
	for (const scope of ['parameters', 'settings'] as const) {
		const values = next[scope] as Record<string, unknown> | undefined;
		if (!values) continue;
		const rewritten: Record<string, unknown> = {};
		for (const [key, value] of Object.entries(values)) {
			rewritten[key] = key === 'original' ? value : rewriteValue(value, names);
		}
		next[scope] = rewritten as never;
	}
	return next;
}

function rewriteValue(value: unknown, names: ReadonlyMap<string, string>): unknown {
	if (typeof value === 'string') return rewriteReferencesInText(value, names);
	if (Array.isArray(value)) return value.map((item) => rewriteValue(item, names));
	if (value !== null && typeof value === 'object') {
		return Object.fromEntries(Object.entries(value as Record<string, unknown>).map(([key, item]) => [key, rewriteValue(item, names)]));
	}
	return value;
}

/**
 * A `$` that starts a name of its own: not inside one (`a$`), and not a member
 * (`x.$`, `x?.$`), though a spread's `...` may come before it. The reader
 * (expression-grammar.ts, startsName) draws the same line.
 */
/**
 * Each reference form starts at a `$` that starts a name of its own: not
 * inside one (`a$`) and not a member (`x.$`, `x?.$`), though a spread's `...`
 * may come before it, as the reader's startsName has it.
 */
const REFERENCE_CALL = /(?<![\w$])(?<!(?<!\.\.)\.)(\$(?:items)?\s*\(\s*)(['"`])((?:\\[\s\S]|(?!\2)[^\\])*)\2(?=\s*[),])/g;
const REFERENCE_INDEX = /(?<![\w$])(?<!(?<!\.\.)\.)(\$node\s*(?:\?\.\s*)?\[\s*)(['"`])((?:\\[\s\S]|(?!\2)[^\\])*)\2(?=\s*\])/g;
const REFERENCE_MEMBER = /(?<![\w$])(?<!(?<!\.\.)\.)(\$node\s*)(\??)\.\s*([$_\p{L}\p{Nd}]+)/gu;
/** A name the server reads after a `.`: its isIdentStart, then isIdentPart. */
const IDENTIFIER = /^[$_\p{L}][$_\p{L}\p{Nd}]*$/u;

/**
 * Rewrites each reference in a text to a node in `names`, old name to new, in
 * every form the reader reads (expression-grammar.ts, referencedNodeNames): `$('Name')`
 * and `$items('Name')`, with any space before the parenthesis, `$node['Name']`
 * and `$node?.['Name']`, and `$node.Name` and `$node?.Name`. A quoted name
 * keeps its quote, escaped for it; a member becomes `$node['New name']` when
 * the new name is not one the server reads after a `.`. A name is compared
 * decoded, so `'O\'Brien'` is the node O'Brien.
 */
function rewriteReferencesInText(text: string, names: ReadonlyMap<string, string>): string {
	if (!text.includes('$')) return text;
	const quoted = (all: string, prefix: string, quote: string, raw: string) => {
		if (quote === '`' && hasPlaceholder(raw)) return all;
		const name = decodeEscapes(raw);
		const to = name === null ? undefined : names.get(name);
		return to === undefined ? all : `${prefix}${quote}${escapeForQuote(to, quote)}${quote}`;
	};
	return text
		.replace(REFERENCE_CALL, quoted)
		.replace(REFERENCE_INDEX, quoted)
		.replace(REFERENCE_MEMBER, (all: string, root: string, optional: string, name: string) => {
			const to = names.get(name);
			if (to === undefined) return all;
			if (IDENTIFIER.test(to)) return `${root}${optional}.${to}`;
			const quote = to.includes("'") && !to.includes('"') ? '"' : "'";
			return `${root}${optional ? '?.' : ''}[${quote}${escapeForQuote(to, quote)}${quote}]`;
		});
}

/** A name written inside `quote`, escaped as the server's scanString and scanTemplate read it. */
function escapeForQuote(name: string, quote: string): string {
	let escaped = name.replace(/\\/g, '\\\\').replaceAll(quote, `\\${quote}`);
	if (quote === '`') return escaped.replace(/\$\{/g, '\\${');
	escaped = escaped.replace(/\n/g, '\\n').replace(/\r/g, '\\r');
	return escaped;
}

export function cloneWorkflowDocument(document: Document): Document {
	return clone(document);
}

function valuesFromDefinitions(definitions: NonNullable<Definition['parameters']>): Record<string, unknown> {
	const values: Record<string, unknown> = {};
	for (const definition of definitions) {
		// A new node starts with `initial` where the definition has one; `default`
		// is also what a stored node without the value means, and may differ.
		if (Object.hasOwn(definition, 'initial')) values[definition.key] = clone(definition.initial);
		else if (Object.hasOwn(definition, 'default')) values[definition.key] = clone(definition.default);
	}
	return values;
}

function unavailableDefinition(node: WorkflowNode, connections: Connection[]): Definition {
	return {
		type: node.type,
		version: node.typeVersion,
		displayName: node.name,
		category: 'Unavailable',
		group: ['transform'],
		source: 'builtin',
		description: m.canvas_unavailable_node_description(),
		inputs: portsFromConnections(node.id, connections, 'target'),
		outputs: portsFromConnections(node.id, connections, 'source'),
		parameters: [],
		sharedSettings: []
	};
}

function portsFromConnections(nodeID: string, connections: Connection[], endpoint: 'source' | 'target'): Definition['inputs'] {
	const ports = new Map<string, string>();
	for (const connection of connections) {
		const point = connection[endpoint];
		if (point.nodeId === nodeID) ports.set(point.port, connection.kind);
	}
	return [...ports.entries()].map(([name, kind]) => ({ name, kind }));
}

function createID(): string {
	return crypto.randomUUID();
}

/** A sticky note's stored dimension, or its default when it has none. */
function positiveSize(value: unknown, fallback: number): number {
	return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : fallback;
}

function clone<T>(value: T): T {
	if (value === undefined) return value;
	return JSON.parse(JSON.stringify(value)) as T;
}

/**
 * Serializes a value with object keys in sorted order.
 *
 * Exported so the history diff compares node parameters against the same
 * notion of equality the dirty check uses. Two copies of this would drift, and
 * a diff that disagreed with the "unsaved changes" indicator about whether
 * anything changed is worse than no diff at all.
 */
export function stableJSON(value: unknown): string {
	if (Array.isArray(value)) return `[${value.map(stableJSON).join(',')}]`;
	if (value !== null && typeof value === 'object') {
		const object = value as Record<string, unknown>;
		return `{${writtenKeys(object)
			.sort()
			.map((key) => `${JSON.stringify(key)}:${stableJSON(object[key])}`)
			.join(',')}}`;
	}
	return JSON.stringify(value);
}
