import { describe, expect, it } from 'vitest';

import type { Definition, Document } from '#lib/api/generated/models/index.js';

import {
	documentFromCanvas,
	documentFromFlow,
	reconcileCanvas,
	renameNode,
	stableJSON,
	updateNodeProperty,
	workflowDocumentEquals,
	type CanvasDocument,
	type EditorFlowEdge,
	type EditorFlowNode
} from './document';
import { emptyHistory, record, redo, undo, type History } from './history';
import { tidyDocument } from './layout';
import type { CanvasValidationIssue } from './validation';

const set: Definition = {
	type: 'kilasflow.set',
	version: 1,
	displayName: 'Set',
	category: 'Transform',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: []
} as unknown as Definition;
const definitions = [set];

function chain(count: number): Document {
	const nodes = Array.from({ length: count }, (_, index) => ({
		id: `n${index}`,
		name: `set ${index}`,
		type: 'kilasflow.set',
		typeVersion: 1,
		position: { x: index * 200, y: 0 },
		parameters: { value: 'x' }
	}));
	const connections = nodes.slice(1).map((node, index) => ({
		id: `c${index + 1}`,
		kind: 'main',
		source: { nodeId: `n${index}`, port: 'main' },
		target: { nodeId: node.id, port: 'main' }
	}));
	return { schemaVersion: 1, name: 'w', nodes, connections, settings: {} } as unknown as Document;
}

/** What Svelte Flow holds after mounting: its own copies, carrying `measured`. */
function mounted(canvas: CanvasDocument): CanvasDocument {
	return {
		...canvas,
		nodes: canvas.nodes.map((node) => ({ ...node, selected: false, measured: { width: 68, height: 68 } })),
		edges: canvas.edges.map((edge) => ({ ...edge, selected: false }))
	};
}

const none = { nodeIDs: new Set<string>(), edgeIDs: new Set<string>() };

// BUG-pzkpfr: a keystroke re-projected all 300 nodes, and Svelte Flow
// re-measured every one of them because none was the object it held.
describe('reconcileCanvas', () => {
	it('rebuilds only the node a parameter edit touched, and keeps the measured objects Flow holds', () => {
		const before = chain(300);
		const held = mounted(documentFromCanvas(before, definitions));
		const after = updateNodeProperty(before, 'n7', 'parameters', 'value', 'xy');

		const next = reconcileCanvas(held, after, definitions, [], none);

		const rebuilt = next.nodes.filter((node, index) => node !== held.nodes[index]);
		expect(rebuilt.map((node) => node.id)).toEqual(['n7']);
		expect(rebuilt[0].data.workflowNode.parameters?.value).toBe('xy');
		expect(next.nodes[3]).toBe(held.nodes[3]);
		expect(next.nodes[3].measured).toEqual({ width: 68, height: 68 });
		// No connection changed, so Flow is handed the very same edge array.
		expect(next.edges).toBe(held.edges);
	});

	it('hands back the same arrays when nothing changed at all', () => {
		const document = chain(5);
		const held = mounted(documentFromCanvas(document, definitions));
		const next = reconcileCanvas(held, document, definitions, [], none);
		expect(next.nodes).toBe(held.nodes);
		expect(next.edges).toBe(held.edges);
	});

	it('relabels the connections of a renamed node and nothing else', () => {
		const before = chain(5);
		const held = mounted(documentFromCanvas(before, definitions));
		const after = renameNode(before, 'n2', 'renamed');
		const next = reconcileCanvas(held, after, definitions, [], none);
		const relabelled = next.edges.filter((edge, index) => edge !== held.edges[index]).map((edge) => edge.id);
		expect(relabelled).toEqual(['c2', 'c3']);
		expect(next.edges[1].ariaLabel).toContain('renamed');
	});

	it('rebuilds a node and a connection whose validation message changed', () => {
		const document = chain(5);
		const held = mounted(documentFromCanvas(document, definitions));
		const next = reconcileCanvas(
			held,
			document,
			definitions,
			[
				{ nodeID: 'n1', message: 'broken', code: 'x' },
				{ connectionID: 'c4', message: 'bad wire', code: 'y' }
			] as never,
			none
		);
		expect(next.nodes.filter((node, index) => node !== held.nodes[index]).map((node) => node.id)).toEqual(['n1']);
		expect(next.nodes[1].data.validationMessage).toBe('broken');
		expect(next.edges.filter((edge, index) => edge !== held.edges[index]).map((edge) => edge.id)).toEqual(['c4']);
	});

	it('writes the selection the editor holds onto only the objects whose flag differs', () => {
		const document = chain(5);
		const held = mounted(documentFromCanvas(document, definitions));
		const next = reconcileCanvas(held, document, definitions, [], { nodeIDs: new Set(['n3']), edgeIDs: new Set(['c1']) });
		expect(next.nodes[3].selected).toBe(true);
		expect(next.nodes[3].measured).toEqual({ width: 68, height: 68 });
		expect(next.nodes.filter((node, index) => node !== held.nodes[index]).map((node) => node.id)).toEqual(['n3']);
		expect(next.edges[0].selected).toBe(true);
		expect(next.edges.filter((edge, index) => edge !== held.edges[index]).map((edge) => edge.id)).toEqual(['c1']);
	});

	it('adds and drops nodes and connections the document added or removed', () => {
		const before = chain(4);
		const held = mounted(documentFromCanvas(before, definitions));
		const after = {
			...before,
			nodes: (before.nodes ?? []).filter((node) => node.id !== 'n3'),
			connections: (before.connections ?? []).filter((connection) => connection.id !== 'c3')
		};
		const grown = chain(5);
		const shrunk = reconcileCanvas(held, after, definitions, [], none);
		expect(shrunk.nodes.map((node) => node.id)).toEqual(['n0', 'n1', 'n2']);
		expect(shrunk.edges.map((edge) => edge.id)).toEqual(['c1', 'c2']);
		const regrown = reconcileCanvas(shrunk, grown, definitions, [], none);
		expect(regrown.nodes.map((node) => node.id)).toEqual(['n0', 'n1', 'n2', 'n3', 'n4']);
	});

	it('projects exactly what documentFromCanvas projects', () => {
		const document = chain(6);
		const fresh = documentFromCanvas(document, definitions);
		const reconciled = reconcileCanvas({ nodes: [], edges: [] }, document, definitions, [], none);
		const plain = (canvas: { nodes: unknown[]; edges: unknown[] }) => JSON.parse(JSON.stringify({ nodes: canvas.nodes, edges: canvas.edges }));
		expect(plain(reconciled)).toEqual(
			plain({ nodes: fresh.nodes.map((node) => ({ ...node, selected: false })), edges: fresh.edges.map((edge) => ({ ...edge, selected: false })) })
		);
	});

	it('rebuilds everything when the catalogue changes', () => {
		const document = chain(3);
		const held = mounted(documentFromCanvas(document, definitions));
		const next = reconcileCanvas(held, document, [{ ...set }], [], none);
		expect(next.nodes.every((node, index) => node !== held.nodes[index])).toBe(true);
	});

	// Undo, redo and Tidy up of 300 nodes were one frame of 250 ms: every moved
	// node came back without its measurements, and Svelte Flow draws such a
	// node wherever it is and measures it again.
	it('keeps the tile and the measurements of a node that only moved', () => {
		const before = chain(300);
		const held = mounted(documentFromCanvas(before, definitions));
		const after = { ...before, nodes: (before.nodes ?? []).map((node) => ({ ...node, position: { x: node.position.x + 40, y: node.position.y + 8 } })) };
		const next = reconcileCanvas(held, after, definitions, [], none);
		expect(next.nodes.map((node) => node.position)).toEqual(after.nodes.map((node) => node.position));
		expect(next.nodes.every((node, index) => node.data === held.nodes[index].data && node.measured === held.nodes[index].measured)).toBe(true);
		expect(next.edges).toBe(held.edges);

		// And back again, as undo hands it over: the objects of the first draft.
		const back = reconcileCanvas(next, before, definitions, [], none);
		expect(back.nodes.map((node) => node.position)).toEqual((before.nodes ?? []).map((node) => node.position));
		expect(back.nodes.every((node, index) => node.data === held.nodes[index].data)).toBe(true);
	});

	it('leaves a dragged node as Svelte Flow holds it once the draft has its place', () => {
		const before = chain(5);
		const held = mounted(documentFromCanvas(before, definitions));
		const dragged = held.nodes.map((node) => ({ ...node, position: { x: node.position.x + 5, y: 3 }, dragging: false }));
		const after = documentFromFlow(before, dragged, held.edges);
		expect(reconcileCanvas({ nodes: dragged, edges: held.edges }, after, definitions, [], none).nodes).toBe(dragged);
	});

	it('measures a node again when it moved and changed in one step', () => {
		const before = chain(3);
		const held = mounted(documentFromCanvas(before, definitions));
		const edited = updateNodeProperty(before, 'n1', 'parameters', 'value', 'other');
		const after = { ...edited, nodes: (edited.nodes ?? []).map((node) => ({ ...node, position: { x: 1, y: 1 } })) };
		const next = reconcileCanvas(held, after, definitions, [], none);
		expect(next.nodes.map((node) => Boolean(node.measured))).toEqual([true, false, true]);
		expect(next.nodes[1].data.workflowNode.parameters?.value).toBe('other');
	});
});

/** A small seeded generator, so a failing sequence can be run again. */
function random(seed: number) {
	let state = seed;
	const next = () => {
		state = (state + 0x6d2b79f5) | 0;
		let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
		mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed;
		return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296;
	};
	return { next, below: (count: number) => Math.floor(next() * count) };
}

const note = { ...set, type: 'kilasflow.stickyNote', displayName: 'Note', inputs: [], outputs: [] } as unknown as Definition;
const catalogue = [set, note];

type Held = { nodes: EditorFlowNode[]; edges: EditorFlowEdge[] };

/** Everything the canvas draws from: measurements aside, and each node's place told once. */
function drawn({ nodes, edges }: Held) {
	return {
		nodes: nodes.map(({ measured: _measured, dragging: _dragging, selected, data, ...node }) => ({
			...node,
			selected: Boolean(selected),
			data: { ...data, pinned: data.pinned ?? false, workflowNode: { ...data.workflowNode, position: node.position } }
		})),
		edges: edges.map(({ selected, ...edge }) => ({ ...edge, selected: Boolean(selected) }))
	};
}

describe('a canvas edited, undone and redone at random', () => {
	it.each([1, 2, 3, 4, 5, 6, 7, 8])('draws what a canvas built from scratch draws (seed %i)', (seed) => {
		const pick = random(seed);
		let draft = chain(12);
		(draft.nodes ??= []).push({ id: 'note', name: 'note', type: note.type, typeVersion: 1, position: { x: 0, y: -200 }, parameters: { width: 200, height: 90 } } as never);
		(draft.nodes ??= []).push({ id: 'gone', name: 'gone', type: 'kilasflow.missing', typeVersion: 1, position: { x: 0, y: 300 }, parameters: {} } as never);
		const saved = JSON.parse(JSON.stringify(draft)) as Document;
		let history: History<Document> = emptyHistory();
		let issues: CanvasValidationIssue[] = [];
		let held: Held = { nodes: [], edges: [] };
		let created = 0;

		for (let step = 0; step < 150; step += 1) {
			const nodes = draft.nodes ?? [];
			const target = nodes[pick.below(nodes.length)];
			const edit = (next: Document) => {
				history = record(history, draft, { at: step * 10_000 });
				draft = next;
			};
			const action = pick.below(12);
			if (action === 0) edit(tidyDocument(draft));
			else if (action <= 2) {
				// A drag, of one node or of all: Svelte Flow moves its own first.
				const all = action === 2;
				const by = pick.below(90);
				held = { ...held, nodes: held.nodes.map((node) => (all || node.id === target.id ? { ...node, position: { x: node.position.x + by, y: node.position.y + 3 }, dragging: false } : node)) };
				edit(documentFromFlow(draft, held.nodes, held.edges));
			} else if (action === 3) edit(updateNodeProperty(draft, target.id, 'parameters', 'value', `v${step}`));
			else if (action === 4) edit(renameNode(draft, target.id, `name ${step}`));
			else if (action === 5) edit({ ...draft, nodes: nodes.map((node) => (node.id === target.id ? { ...node, disabled: !node.disabled } : node)) });
			else if (action === 6) edit({ ...draft, pinData: pick.next() < 0.5 ? {} : { [target.name]: [] } } as Document);
			else if (action === 7 && nodes.length > 3) {
				edit({ ...draft, nodes: nodes.filter((node) => node.id !== target.id), connections: (draft.connections ?? []).filter((wire) => wire.source.nodeId !== target.id && wire.target.nodeId !== target.id) });
			} else if (action === 8) {
				created += 1;
				edit({ ...draft, nodes: [...nodes, { ...target, id: `new${created}`, name: `new ${created}`, position: { x: step, y: step } }] });
			} else if (action === 9) issues = pick.next() < 0.5 ? [] : ([{ nodeID: target.id, message: `broken ${step}`, code: 'x' }] as CanvasValidationIssue[]);
			else {
				const back = action === 10 ? undo(history, draft) : redo(history, draft);
				if (back) {
					history = back.history;
					draft = back.state;
				}
			}

			const selection = { nodeIDs: new Set(pick.next() < 0.3 ? [target.id] : []), edgeIDs: new Set<string>() };
			const previous = new Map(held.nodes.map((node) => [node.id, node]));
			const next = reconcileCanvas(held, draft, catalogue, issues, selection);
			const scratch = documentFromCanvas(draft, catalogue, issues);
			expect(drawn(next)).toEqual(drawn({ nodes: scratch.nodes.map((node) => ({ ...node, selected: selection.nodeIDs.has(node.id) })), edges: scratch.edges }));

			// Measurements are kept for a tile that is drawn as it was, and for no other.
			for (const node of next.nodes) {
				if (!node.measured) continue;
				const { position: _was, ...before } = previous.get(node.id)!.data.workflowNode;
				const { position: _is, ...now } = (draft.nodes ?? []).find((candidate) => candidate.id === node.id)!;
				expect(now).toEqual(before);
			}
			held = { nodes: next.nodes.map((node) => (node.measured ? node : { ...node, measured: { width: 68, height: 68 } })), edges: next.edges };

			expect(workflowDocumentEquals(saved, draft)).toBe(stableJSON(saved) === stableJSON(draft));
		}
	});
});

describe('workflowDocumentEquals', () => {
	const pick = random(42);
	const leaves = [null, undefined, true, false, 0, -0, 1, '1', '', 'a', Number.NaN];
	function value(depth: number): unknown {
		const kind = depth > 0 ? pick.below(4) : 0;
		if (kind <= 1) return leaves[pick.below(leaves.length)];
		// No undefined in a list: a document comes from JSON, which has none.
		if (kind === 2) return Array.from({ length: pick.below(3) }, () => value(depth - 1) ?? null);
		return Object.fromEntries(Array.from({ length: pick.below(4) }, () => ['abcd'[pick.below(4)], value(depth - 1)]));
	}

	it('answers what comparing the two sorted JSON texts answers', () => {
		let same = 0;
		for (let round = 0; round < 20_000; round += 1) {
			const left = value(3);
			const right = pick.next() < 0.3 ? structuredClone(left) : value(3);
			const expected = stableJSON(left) === stableJSON(right);
			if (expected) same += 1;
			expect(workflowDocumentEquals(left as Document, right as Document), `${stableJSON(left)} and ${stableJSON(right)}`).toBe(expected);
		}
		expect(same).toBeGreaterThan(5_000);
	});

	it('does not mind the order of keys, and minds the order of a list', () => {
		expect(workflowDocumentEquals({ a: 1, b: [1, 2] } as never, { b: [1, 2], a: 1 } as never)).toBe(true);
		expect(workflowDocumentEquals({ b: [1, 2] } as never, { b: [2, 1] } as never)).toBe(false);
	});

	// A cleared number field writes `undefined`; JSON drops the key, so the
	// saved document comes back without it and the draft must still match.
	it('treats a key holding undefined as absent, as JSON does', () => {
		const draft = { nodes: [{ id: 'n', parameters: { model: 'm', temperature: undefined } }] };
		const saved = JSON.parse(JSON.stringify(draft));
		expect(workflowDocumentEquals(saved, draft as never)).toBe(true);
		expect(workflowDocumentEquals(draft as never, saved)).toBe(true);
		expect(stableJSON(draft)).toBe(stableJSON(saved));
	});
});

describe('a node with many outputs', () => {
	const switchNode = { ...set, type: 'kilasflow.switch', displayName: 'Switch', outputs: [{ name: '0', kind: 'main' }] } as unknown as Definition;
	const withRules = (count: number): Document =>
		({
			schemaVersion: 1,
			name: 'w',
			nodes: [{ id: 's', name: 'Switch', type: 'kilasflow.switch', typeVersion: 1, position: { x: 10, y: 20 }, parameters: { rules: Array.from({ length: count }, () => ({})) } }],
			connections: [],
			settings: {}
		}) as unknown as Document;

	it('is drawn around the place it is saved at, and is saved back at that place', () => {
		const document = withRules(6);
		const canvas = documentFromCanvas(document, [switchNode]);
		const [node] = canvas.nodes;
		const height = node!.initialHeight!;
		// Its middle is where the middle of an ordinary tile would be.
		expect(node!.position.y - height * node!.origin![1] + height / 2).toBeCloseTo(20 + 34);
		expect(canvas.toDocument(document).nodes![0]!.position).toEqual({ x: 10, y: 20 });
	});

	it('is an ordinary tile with three', () => {
		const [node] = documentFromCanvas(withRules(3), [switchNode]).nodes;
		expect(node!.origin).toBeUndefined();
		expect(node!.initialHeight).toBeUndefined();
	});

	it('redraws a placeholder when its wires change its tile, and only then', () => {
		const ports = Array.from({ length: 6 }, (_, index) => ({ name: String(index), kind: 'main' }));
		const unsupported = { ...set, type: 'kilasflow.unsupported', outputs: ports } as unknown as Definition;
		const nodes = ['u', 'a', 'b', 'c', 'd'].map((id) => ({ id, name: id, type: id === 'u' ? 'kilasflow.unsupported' : 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} }));
		const wired = (count: number): Document =>
			({ schemaVersion: 1, name: 'w', nodes, connections: ['a', 'b', 'c', 'd'].slice(0, count).map((id, index) => ({ id, kind: 'main', source: { nodeId: 'u', port: String(index) }, target: { nodeId: id, port: 'main' } })), settings: {} }) as unknown as Document;
		const all = [unsupported, set];
		const none = { nodeIDs: new Set<string>(), edgeIDs: new Set<string>() };
		const two = reconcileCanvas({ nodes: [], edges: [] }, wired(2), all, [], none);
		const three = reconcileCanvas(two, wired(3), all, [], none);
		expect(three.nodes[0]).toBe(two.nodes[0]);
		const four = reconcileCanvas(three, wired(4), all, [], none);
		expect(four.nodes[0]!.initialHeight).toBeGreaterThan(68);
	});
});
