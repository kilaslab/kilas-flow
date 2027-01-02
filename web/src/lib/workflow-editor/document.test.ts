import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import type { Definition, Document } from '#lib/api/generated/models/index.js';

import {
	BRANCH_COLUMN,
	COLUMN,
	columnAfter,
	startLeadsTo,
	upstreamNodeNames,
	createWorkflowNode,
	mintedPathKey,
	nextNodePosition,
	positionAfter,
	positionBelow,
	positionFree,
	freeOffset,
	documentFromCanvas,
	documentFromFlow,
	duplicateNodes,
	renameNode,
	resolveDefinition,
	uniqueNodeName,
	toWorkflowInput,
	toggleNodesDisabled,
	setPinnedData,
	updateNodeProperty,
	workflowDocumentEquals
} from './document';
import { referencedNodeNames } from './expression-grammar';

const manual: Definition = {
	type: 'kilasflow.manual',
	version: 1,
	displayName: 'Manual Trigger',
	category: 'Triggers',
	group: ['transform'],
	source: 'builtin',
	inputs: [],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: [{ key: 'continueOnFail', label: 'Continue on fail', kind: 'boolean', required: false, default: false }]
};

const set: Definition = {
	type: 'kilasflow.set',
	version: 1,
	displayName: 'Set',
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [{ key: 'assignments', label: 'Assignments', kind: 'keyValue', required: true }],
	sharedSettings: []
};

function savedDocument(): Document {
	return {
		id: 'workflow-1',
		schemaVersion: 1,
		name: 'Welcome customer',
		nodes: [
			{ id: 'manual-1', name: 'Manual Trigger', type: manual.type, typeVersion: 1, position: { x: 32, y: 48 }, settings: { continueOnFail: false } },
			{ id: 'set-1', name: 'Set', type: set.type, typeVersion: 1, position: { x: 292, y: 48 }, parameters: { assignments: { status: 'ready' } } }
		],
		connections: [{ id: 'edge-1', kind: 'main', source: { nodeId: 'manual-1', port: 'main' }, target: { nodeId: 'set-1', port: 'main' } }],
		settings: {}
	};
}

describe('workflow editor document helpers', () => {
	it('creates a node only from registry metadata and its declared defaults', () => {
		const node = createWorkflowNode(manual, { x: 120, y: 180 }, () => 'manual-2');

		expect(node).toEqual({
			id: 'manual-2',
			name: 'Manual Trigger',
			type: 'kilasflow.manual',
			typeVersion: 1,
			position: { x: 120, y: 180 },
			settings: { continueOnFail: false }
		});
	});

	it('copies an expression-marker default onto a freshly placed node', () => {
		const agent: Definition = {
			...set,
			type: 'kilasflow.agent',
			displayName: 'AI Agent',
			parameters: [
				{
					key: 'prompt',
					label: 'Prompt',
					kind: 'string',
					required: true,
					default: { mode: 'expression', value: '{{ $json.chatInput }}' }
				}
			]
		};
		const node = createWorkflowNode(agent, { x: 0, y: 0 }, () => 'agent-1');
		expect(node.parameters?.prompt).toEqual({ mode: 'expression', value: '{{ $json.chatInput }}' });
	});

	it('allocates a client node ID when a picker does not supply one', () => {
		const node = createWorkflowNode(manual, { x: 0, y: 0 });

		expect(node.id).toMatch(/^[0-9a-f-]{36}$/i);
	});

	it('spaces new canvas nodes so their handles remain reachable at the default fit zoom', () => {
		expect(nextNodePosition(0)).toEqual({ x: 60, y: 60 });
		expect(nextNodePosition(1)).toEqual({ x: 212, y: 60 });
		expect(nextNodePosition(4)).toEqual({ x: 60, y: 196 });
	});

	it('never drops a step from a port on top of one already added from a sibling port', () => {
		// The regression this exists for: the button that adds a step only appears
		// while its port is unconnected, so counting that port's connections to
		// fan a branch out always counted zero, and an IF's second branch landed
		// exactly on its first.
		const source = { x: 60, y: 60 };
		const first = positionAfter(source, []);
		expect(first).toEqual({ x: 212, y: 60 });

		const second = positionAfter(source, [first]);
		expect(second.x).toBe(212);
		expect(second.y).toBeGreaterThan(first.y + 100);

		const third = positionAfter(source, [first, second]);
		expect([first, second].some((taken) => taken.x === third.x && taken.y === third.y)).toBe(false);
	});

	it('steps past a node the user had already dragged into the destination', () => {
		const dragged = { x: 212, y: 60 };
		expect(positionAfter({ x: 60, y: 60 }, [dragged]).y).toBeGreaterThan(dragged.y);
		// A node in the next column over is not in the way.
		expect(positionAfter({ x: 60, y: 60 }, [{ x: 500, y: 60 }])).toEqual({ x: 212, y: 60 });
	});

	// FEAT-w7n7x6: nodes added with nothing selected all landed on the exact
	// centre of the view, one on top of the other.
	it('puts a node added with no source at the preferred spot, or the first free row under it', () => {
		const centre = { x: 400, y: 300 };
		const first = positionFree(centre, []);
		expect(first).toEqual(centre);

		const second = positionFree(centre, [first]);
		expect(second.x).toBe(centre.x);
		expect(second.y).toBeGreaterThan(first.y + 100);

		const third = positionFree(centre, [first, second]);
		expect(third.y).toBeGreaterThan(second.y + 100);
		// A node a column away is not in the way.
		expect(positionFree(centre, [{ x: 400 + 152, y: 300 }])).toEqual(centre);
	});

	it('starts the next column past a wide tile, so a step after an agent does not land on it', () => {
		// A 68px tile keeps the ordinary pitch, as does one not measured yet.
		expect(columnAfter(68, 1)).toBe(COLUMN);
		expect(columnAfter(0, 1)).toBe(COLUMN);
		expect(columnAfter(68, 2)).toBe(BRANCH_COLUMN);
		// Four and more names sit on their wires, past the grip of a selected one.
		expect(columnAfter(68, 4)).toBeGreaterThan(BRANCH_COLUMN);
		// The gap after a hub is the gap after a tile.
		expect(columnAfter(192, 1) - 192).toBe(COLUMN - 68);
	});

	it('keeps a new sticky note clear of the steps it would cover', () => {
		const centre = { x: 400, y: 300 };
		// A tile a column to the right is clear of a tile, but under a 240px note.
		const neighbour = { x: 400 + 152, y: 300 };
		const note = positionFree(centre, [neighbour], { x: 264, y: 184 });
		expect(note.x).toBe(centre.x);
		expect(note.y - neighbour.y).toBeGreaterThanOrEqual(184);
	});

	it('moves a pasted fragment as one piece until none of it sits on an existing node', () => {
		const fragment = [
			{ x: 0, y: 0 },
			{ x: 152, y: 0 }
		];
		const offset = { x: 400, y: 300 };
		expect(freeOffset(fragment, offset, [])).toEqual(offset);
		// Only the fragment's second node collides; the whole fragment moves.
		const moved = freeOffset(fragment, offset, [{ x: 552, y: 300 }]);
		expect(moved.x).toBe(400);
		expect(moved.y).toBeGreaterThan(300 + 100);
		expect(offset).toEqual({ x: 400, y: 300 });
	});

	it('keeps a new step off all of a hub, which is wider than a tile', () => {
		const hub = { x: 152, y: 0, width: 240 };
		// The hub ends at 392, so the column at 304 is under it.
		expect(positionAfter({ x: 152, y: 0 }, [hub]).y).toBeGreaterThan(0);
		expect(positionAfter({ x: 304, y: 0 }, [hub])).toEqual({ x: 456, y: 0 });
	});

	it('leaves room under a slot for its "+" and for the toolbar of the node that fills the one beside it', () => {
		// The "+" ends 120px below the consumer's top; the toolbar takes 38 above the new node.
		expect(positionBelow({ x: 0, y: 0 }, []).y - 38).toBeGreaterThan(120);
	});

	// BUG-w1jp70: a sub-node picked for an attachment slot belongs under the
	// consumer, where the slot's handle and its dashed "+" are.
	it('puts a node added for an attachment slot below its consumer, and steps sideways past what is there', () => {
		const consumer = { x: 400, y: 60 };
		const first = positionBelow(consumer, []);
		expect(first.x).toBe(400);
		expect(first.y).toBeGreaterThan(consumer.y + 100);

		const second = positionBelow(consumer, [first]);
		expect(second.y).toBe(first.y);
		expect(second.x).toBeGreaterThan(first.x + 100);

		// A node in the next row down is not in the way, and one the user dragged
		// there earlier is stepped past.
		expect(positionBelow(consumer, [{ x: 400, y: first.y + 400 }])).toEqual(first);
		const third = positionBelow(consumer, [first, second]);
		expect([first, second].some((taken) => taken.x === third.x && taken.y === third.y)).toBe(false);
	});

	it('draws an attachment connection as a distinct kind of edge, and keeps it out of the saved document', () => {
		const original = savedDocument();
		original.nodes?.push({ id: 'model-1', name: 'GPT', type: 'kilasflow.chatModel', typeVersion: 1, position: { x: 292, y: 200 } });
		original.connections?.push({
			id: 'edge-2',
			kind: 'ai_languageModel',
			source: { nodeId: 'model-1', port: 'model' },
			target: { nodeId: 'set-1', port: 'model' }
		});

		const canvas = documentFromCanvas(original, [manual, set]);
		const attachment = canvas.edges[1];

		expect(attachment.type).toBe('default');
		expect(attachment.class).toBe('kf-edge-attachment');
		// An attachment carries configuration, not items, so it gets no arrowhead.
		expect(attachment.markerEnd).toBeUndefined();
		expect(canvas.edges[0].markerEnd).toBeDefined();
		// Canvas-only styling must not reach the canonical document.
		expect(canvas.toDocument(original)).toEqual(original);
	});

	it('round-trips the stored graph without leaking workflow identity into a save input', () => {
		const original = savedDocument();
		const canvas = documentFromCanvas(original, [manual, set]);
		const restored = canvas.toDocument(original);

		expect(restored).toEqual(original);
		expect(toWorkflowInput(restored)).toEqual({
			schemaVersion: 1,
			name: 'Welcome customer',
			nodes: original.nodes,
			connections: original.connections,
			settings: {},
			tags: []
		});
	});

	// A save is the whole truth about a workflow: the server replaces its tags
	// with the ones in the body, so an editor save that left them out would
	// silently untag every workflow it touched.
	it('carries the workflow tags into a save input, through the canvas round trip', () => {
		const original = { ...savedDocument(), tags: ['Prod', 'billing'] };
		const canvas = documentFromCanvas(original, [manual, set]);
		const restored = canvas.toDocument(original);

		expect(restored.tags).toEqual(['Prod', 'billing']);
		expect(toWorkflowInput(restored).tags).toEqual(['Prod', 'billing']);
		// A copy, so editing the input never edits the open document.
		expect(toWorkflowInput(restored).tags).not.toBe(restored.tags);
		expect(toWorkflowInput(savedDocument()).tags).toEqual([]);
	});

	it('accepts a reactive proxy returned by the server-state client', () => {
		const reactiveDocument = new Proxy(savedDocument(), {});
		const canvas = documentFromCanvas(reactiveDocument, [manual, set]);

		expect(canvas.toDocument(reactiveDocument)).toEqual(savedDocument());
	});

	it('preserves a stored node whose registry version is temporarily unavailable', () => {
		const original = savedDocument();
		original.nodes?.push({
			id: 'retired-1',
			name: 'Retired node',
			type: 'kilasflow.retired',
			typeVersion: 4,
			position: { x: 640, y: 48 },
			parameters: { retained: true }
		});
		original.connections?.push({
			id: 'edge-2',
			kind: 'main',
			source: { nodeId: 'set-1', port: 'main' },
			target: { nodeId: 'retired-1', port: 'input' }
		});

		const canvas = documentFromCanvas(original, [manual, set]);

		expect(canvas.nodes).toHaveLength(3);
		expect(canvas.nodes[2].data.definition.category).toBe('Unavailable');
		expect(canvas.toDocument(original)).toEqual(original);
	});

	it('projects compiler issues onto their stored node and connection without changing the canonical document', () => {
		const original = savedDocument();
		const canvas = documentFromCanvas(original, [manual, set], [
			{ message: 'Set needs an input', nodeID: 'set-1' },
			{ message: 'Ports cannot be connected', connectionID: 'edge-1' }
		]);

		expect(canvas.nodes[1].data.validationMessage).toBe('Set needs an input');
		expect(canvas.edges[0].data.validationMessage).toBe('Ports cannot be connected');
		expect(canvas.edges[0].ariaLabel).toContain('Ports cannot be connected');
		expect(canvas.toDocument(original)).toEqual(original);
	});

	it('gives a node every issue it has, each once and in order, rather than the last one', () => {
		const original = savedDocument();
		const canvas = documentFromCanvas(original, [manual, set], [
			{ message: 'URL is required', nodeID: 'set-1' },
			{ message: 'Body is required', nodeID: 'set-1' },
			{ message: 'URL is required', nodeID: 'set-1' },
			{ message: 'Ports cannot be connected', connectionID: 'edge-1' },
			{ message: 'Port kinds differ', connectionID: 'edge-1' }
		]);

		expect(canvas.nodes[1].data.validationMessage).toBe('URL is required; Body is required');
		expect(canvas.nodes[1].ariaLabel).toBe(`${canvas.nodes[1].data.workflowNode.name}: URL is required; Body is required`);
		expect(canvas.nodes[0].data.validationMessage).toBeUndefined();
		expect(canvas.edges[0].data.validationMessage).toBe('Ports cannot be connected; Port kinds differ');
	});

	it('updates one generic property without mutating the saved document', () => {
		const original = savedDocument();
		const next = updateNodeProperty(original, 'set-1', 'parameters', 'assignments', { status: 'queued' });

		expect(next.nodes?.[1].parameters).toEqual({ assignments: { status: 'queued' } });
		expect(original.nodes?.[1].parameters).toEqual({ assignments: { status: 'ready' } });
		expect(workflowDocumentEquals(original, next)).toBe(false);
		expect(workflowDocumentEquals(original, savedDocument())).toBe(true);
	});

	it('rounds an imported typeVersion down to the highest registered version at or below it', () => {
		const catalog: Definition[] = [
			{ ...set, version: 1 },
			{ ...set, version: 2 },
			{ ...manual, type: 'kilasflow.httpRequest', version: 1, displayName: 'HTTP' }
		];

		expect(resolveDefinition('kilasflow.set', 3.4, catalog)?.version).toBe(2);
		expect(resolveDefinition('kilasflow.httpRequest', 4.2, catalog)?.version).toBe(1);
		expect(resolveDefinition('kilasflow.set', 1, catalog)?.version).toBe(1);
	});

	it('falls back to the latest registered version when nothing is at or below the stored one', () => {
		const catalog: Definition[] = [{ ...set, version: 2 }, { ...set, version: 3 }];

		expect(resolveDefinition('kilasflow.set', 1, catalog)?.version).toBe(3);
		expect(resolveDefinition('kilasflow.unknown', 1, catalog)).toBeNull();
	});

	it('projects an imported node through its resolved definition with real ports', () => {
		const original = savedDocument();
		original.nodes?.push({
			id: 'imported-set',
			name: 'Edit Fields',
			type: 'kilasflow.set',
			typeVersion: 3.4,
			position: { x: 552, y: 48 },
			parameters: { assignments: { status: 'ready' } }
		});

		const canvas = documentFromCanvas(original, [manual, { ...set, version: 1 }]);
		const projected = canvas.nodes.find((node) => node.id === 'imported-set');

		expect(projected?.data.definition.version).toBe(1);
		expect(projected?.data.definition.category).not.toBe('Unavailable');
	});
});

describe('canvas authoring helpers', () => {
	it('names a new node so two of the same type stay addressable by name', () => {
		const first = createWorkflowNode(set, { x: 0, y: 0 }, () => 'set-2', ['Set']);
		expect(first.name).toBe('Set1');

		const third = createWorkflowNode(set, { x: 0, y: 0 }, () => 'set-3', ['Set', 'Set1']);
		expect(third.name).toBe('Set2');

		expect(uniqueNodeName('Set1', ['Set'])).toBe('Set1');
		expect(uniqueNodeName('Set1', ['Set1'])).toBe('Set2');
		// A name with no stem at all still gets one, rather than becoming "1".
		expect(uniqueNodeName('2', ['2'])).toBe('21');
	});

	it('rewrites the expressions that name a node when it is renamed', () => {
		const original = savedDocument();
		original.nodes = [
			...original.nodes!,
			{
				id: 'set-2',
				name: 'Flag',
				type: set.type,
				typeVersion: 1,
				position: { x: 400, y: 48 },
				parameters: {
					assignments: {
						owner: "={{ $('Set').item.json.status }}",
						other: "={{ $node['Set'].json.status }}",
						unrelated: "={{ $('Set fields').json.status }}",
						settings: '={{ $items("Set").length }}'
					},
					original: { name: 'Set' }
				}
			}
		];

		const renamed = renameNode(original, 'set-1', 'Set fields');
		const target = renamed.nodes?.find((node) => node.id === 'set-1');
		const referencing = renamed.nodes?.find((node) => node.id === 'set-2');

		expect(target?.name).toBe('Set fields');
		expect(referencing?.parameters?.assignments).toEqual({
			owner: "={{ $('Set fields').item.json.status }}",
			other: "={{ $node['Set fields'].json.status }}",
			unrelated: "={{ $('Set fields').json.status }}",
			settings: '={{ $items("Set fields").length }}'
		});
		// The import capsule is a verbatim copy of the source node; rewriting
		// inside it would corrupt what an export returns.
		expect((referencing?.parameters as { original: { name: string } }).original).toEqual({ name: 'Set' });
	});

	it('rewrites what the command line rewrites (internal/docedit/testdata/rename.json)', () => {
		const file = JSON.parse(readFileSync(fileURLToPath(new URL('../../../../internal/docedit/testdata/rename.json', import.meta.url)), 'utf8')) as {
			cases: { from: string; to: string; text: string; want: string }[];
		};
		expect(file.cases.length).toBeGreaterThan(20);
		for (const { from, to, text, want } of file.cases) {
			const original = savedDocument();
			original.nodes = [
				{ id: 'named', name: from, type: set.type, typeVersion: 1, position: { x: 0, y: 0 } },
				{ id: 'reader', name: 'reader', type: set.type, typeVersion: 1, position: { x: 0, y: 0 }, parameters: { deep: [{ value: text }] } }
			];
			expect([from, to, renameNode(original, 'named', to).nodes?.[1].parameters]).toEqual([from, to, { deep: [{ value: want }] }]);
		}
	});

	describe('rewrites every reference form the reader reads', () => {
		const renamedTo = (to: string, assignments: Record<string, string>, from = 'Set') => {
			const original = savedDocument();
			original.nodes = [
				...original.nodes!,
				{ id: 'set-2', name: 'Flag', type: set.type, typeVersion: 1, position: { x: 400, y: 48 }, parameters: { assignments } }
			];
			const named = original.nodes.find((node) => node.id === 'set-1')!;
			named.name = from;
			const renamed = renameNode(original, 'set-1', to);
			return renamed.nodes?.find((node) => node.id === 'set-2')?.parameters?.assignments as Record<string, string>;
		};
		const forms = {
			member: '={{ $node.Set.json.a }}',
			optionalMember: '={{ $node?.Set.json.a }}',
			optionalIndex: `={{ $node?.['Set'].json.a }}`,
			spacedCall: `={{ $ ('Set').item.json.a }}`,
			tabbedItems: '={{ $items\t("Set")[0].json.a }}',
			spread: `={{ Math.max(...$('Set').all().map(i => i.json.n)) }}`,
			backtick: '={{ $(`Set`).item.json.a }}'
		};

		it('to a name that is an identifier', () => {
			expect(renamedTo('Totals', forms)).toEqual({
				member: '={{ $node.Totals.json.a }}',
				optionalMember: '={{ $node?.Totals.json.a }}',
				optionalIndex: `={{ $node?.['Totals'].json.a }}`,
				spacedCall: `={{ $ ('Totals').item.json.a }}`,
				tabbedItems: '={{ $items\t("Totals")[0].json.a }}',
				spread: `={{ Math.max(...$('Totals').all().map(i => i.json.n)) }}`,
				backtick: '={{ $(`Totals`).item.json.a }}'
			});
		});

		it('to a name with a space, which a member cannot spell', () => {
			expect(renamedTo('Set fields', forms)).toEqual({
				member: `={{ $node['Set fields'].json.a }}`,
				optionalMember: `={{ $node?.['Set fields'].json.a }}`,
				optionalIndex: `={{ $node?.['Set fields'].json.a }}`,
				spacedCall: `={{ $ ('Set fields').item.json.a }}`,
				tabbedItems: '={{ $items\t("Set fields")[0].json.a }}',
				spread: `={{ Math.max(...$('Set fields').all().map(i => i.json.n)) }}`,
				backtick: '={{ $(`Set fields`).item.json.a }}'
			});
		});

		it("to a name with a quote, escaped for each literal's own quote", () => {
			expect(renamedTo(`Ann's "list"`, forms)).toEqual({
				member: `={{ $node['Ann\\'s "list"'].json.a }}`,
				optionalMember: `={{ $node?.['Ann\\'s "list"'].json.a }}`,
				optionalIndex: `={{ $node?.['Ann\\'s "list"'].json.a }}`,
				spacedCall: `={{ $ ('Ann\\'s "list"').item.json.a }}`,
				tabbedItems: '={{ $items\t("Ann\'s \\"list\\"")[0].json.a }}',
				spread: `={{ Math.max(...$('Ann\\'s "list"').all().map(i => i.json.n)) }}`,
				backtick: '={{ $(`Ann\'s "list"`).item.json.a }}'
			});
			// A name with only a single quote reads best between double quotes.
			expect(renamedTo(`Ann's`, { member: '={{ $node.Set.json.a }}' })).toEqual({ member: `={{ $node["Ann's"].json.a }}` });
		});

		it('and reads each rewritten form back as the new name', () => {
			for (const to of ['Totals', 'Set fields', `Ann's "list"`, 'back\\slash', 'a ${b}']) {
				const rewritten = renamedTo(to, forms);
				for (const [form, text] of Object.entries(rewritten)) {
					expect([form, referencedNodeNames(text.slice(1))]).toEqual([form, [to]]);
				}
			}
		});

		it('from a name written with escapes', () => {
			expect(renamedTo('Bob', { call: `={{ $('Ann\\'s').item }}`, index: `={{ $node["Ann's"].json }}` }, `Ann's`)).toEqual({
				call: `={{ $('Bob').item }}`,
				index: `={{ $node["Bob"].json }}`
			});
		});

		it('and leaves alone what only looks like a reference', () => {
			const lookalikes = {
				field: `={{ $json['Set'] }}`,
				memberOfAField: '={{ $json.node.Set }}',
				methodNamedDollar: `={{ $json.x.$('Set') }}`,
				longerName: '={{ $node.Settings.json }}',
				otherRoot: `={{ $nodes['Set'] }}`,
				built: '={{ $(`Set${1}`).item }}',
				otherNode: `={{ $('Setup').item }}`
			};
			expect(renamedTo('Set fields', lookalikes)).toEqual(lookalikes);
		});
	});

	it("rewrites the node's reads of itself, as a running total in a loop has them", () => {
		const total = (name: string) => `={{ $json.n + ($('${name}').isExecuted ? $('${name}').last().json.sum : 0) }}`;
		const original = savedDocument();
		original.nodes = (original.nodes ?? []).map((node) => (node.id === 'set-1' ? { ...node, parameters: { sum: total('Set') } } : node));
		const renamed = renameNode(original, 'set-1', 'Sum').nodes?.find((node) => node.id === 'set-1');
		expect(renamed).toMatchObject({ name: 'Sum', parameters: { sum: total('Sum') } });
	});

	it('refuses a rename that changes nothing, and one that would blank the name', () => {
		const original = savedDocument();
		expect(renameNode(original, 'set-1', 'Set')).toBe(original);
		expect(renameNode(original, 'set-1', '   ')).toBe(original);
	});

	it('duplicates a selection offset from the original, with fresh ids and unique names', () => {
		const original = savedDocument();
		let counter = 0;
		const { document: copy, nodeIDs } = duplicateNodes(original, ['set-1'], { x: 40, y: 40 }, () => `copy-${(counter += 1)}`);

		expect(nodeIDs).toEqual(['copy-1']);
		expect(copy.nodes?.at(-1)?.name).toBe('Set1');
		expect(copy.nodes?.at(-1)?.position).toEqual({ x: 332, y: 88 });
		// The copy is not wired to the node it was copied from.
		expect(copy.connections).toEqual(original.connections);
		expect(duplicateNodes(original, [], { x: 0, y: 0 }).document).toBe(original);
	});

	it('has the copies read each other where the originals did', () => {
		const step = (id: string, name: string, reads: string) => ({ id, name, type: set.type, typeVersion: 1, position: { x: 0, y: 0 }, parameters: { assignments: { x: { mode: 'expression', value: reads } } } });
		const original = {
			id: 'wf', name: 'Copies', schemaVersion: 1, connections: [], settings: {},
			nodes: [step('a', 'Set', "{{ $('Start').item.json.id }}"), step('b', 'Set1', "{{ $('Set').item.json.x }}"), step('c', 'Use', `{{ $node["Set1"].json.x + $('Set').item.json.x }}`)]
		} as unknown as Document;
		let next = 0;
		const { document: copied } = duplicateNodes(original, ['a', 'b', 'c'], undefined, () => `copy-${next++}`);
		const reads = (copied.nodes ?? []).map((node) => [node.name, ((node.parameters?.assignments as { x: { value: string } }).x).value]);

		expect(reads.slice(0, 3)).toEqual([['Set', "{{ $('Start').item.json.id }}"], ['Set1', "{{ $('Set').item.json.x }}"], ['Use', `{{ $node["Set1"].json.x + $('Set').item.json.x }}`]]);
		// "Set2" is the copy of "Set", "Set3" that of "Set1". What was not copied is still read by its name.
		expect(reads.slice(3)).toEqual([['Set2', "{{ $('Start').item.json.id }}"], ['Set3', "{{ $('Set2').item.json.x }}"], ['Use1', `{{ $node["Set3"].json.x + $('Set2').item.json.x }}`]]);
	});

	it('copies a large workflow at once, names that hold quotes included', () => {
		const names = Array.from({ length: 1000 }, (_, index) => `Bob's "step" ${index}`);
		const nodes = names.map((name, index) => ({
			id: `n${index}`, name, type: set.type, typeVersion: 1, position: { x: 0, y: 0 },
			parameters: Object.fromEntries(['a', 'b', 'c', 'd', 'e', 'f'].map((key) => [key, `{{ $(${JSON.stringify(names[Math.max(0, index - 1)])}).item.json.${key} }}`]))
		}));
		const large = { id: 'wf', name: 'Large', schemaVersion: 1, connections: [], settings: {}, nodes } as unknown as Document;
		const copies = (duplicateNodes(large, nodes.map((node) => node.id)).document.nodes ?? []).slice(1000);

		for (const index of [1, 500, 999]) expect(copies[index].parameters?.a).toBe(`{{ $(${JSON.stringify(copies[index - 1].name)}).item.json.a }}`);
	});

	it('shares the untouched nodes when one property changes', () => {
		const original = savedDocument();
		const next = updateNodeProperty(original, 'set-1', 'parameters', 'assignments', { status: 'queued' });

		expect(next.nodes?.[0]).toBe(original.nodes?.[0]);
		expect(next.nodes?.[1]).not.toBe(original.nodes?.[1]);
		expect(updateNodeProperty(original, 'missing', 'parameters', 'x', 1)).toBe(original);
	});

	it('carries over every node a drag did not move, so letting go redraws only what moved', () => {
		const at = (id: string, x: number): Document['nodes'] => [{ id, name: id, type: manual.type, typeVersion: 1, position: { x, y: 0 } }];
		const document = { id: 'wf', name: 'Drag', schemaVersion: 1, nodes: [...at('a', 0)!, ...at('b', 200)!], connections: [], settings: {} } as unknown as Document;
		const canvas = documentFromCanvas(document, [manual]);
		const moved = canvas.nodes.map((node) => (node.id === 'b' ? { ...node, position: { x: 260, y: 40 } } : node));
		const next = documentFromFlow(document, moved, canvas.edges);
		expect(next.nodes?.[0]).toBe(document.nodes![0]);
		expect(next.nodes?.[1]).toEqual({ ...document.nodes![1], position: { x: 260, y: 40 } });
		expect(document.nodes![1]!.position).toEqual({ x: 200, y: 0 });
	});

	it('draws a sticky note as a sized rectangle behind the graph, and names its edges' + ' by node name', () => {
		const original = savedDocument();
		original.nodes?.push({
			id: 'note-1',
			name: 'Sticky Note',
			type: 'kilasflow.stickyNote',
			typeVersion: 1,
			position: { x: 0, y: 200 },
			parameters: { content: '## Steps', width: 320, height: 200, color: 3 }
		});
		const note: Definition = {
			type: 'kilasflow.stickyNote',
			version: 1,
			displayName: 'Sticky Note',
			category: 'Annotation',
			group: ['organization'],
			source: 'builtin',
			inputs: [],
			outputs: [],
			parameters: [],
			sharedSettings: []
		};

		const canvas = documentFromCanvas(original, [manual, set, note]);
		const projected = canvas.nodes.find((node) => node.id === 'note-1');

		expect(projected?.style).toBe('width: 320px; height: 200px');
		expect(projected?.zIndex).toBe(-1);
		// A step is unaffected: it keeps Svelte Flow's own geometry.
		expect(canvas.nodes[0].style).toBeUndefined();
		expect(canvas.nodes[0].zIndex).toBeUndefined();

		expect(canvas.edges[0].ariaLabel).toBe('Manual Trigger main to Set main');
		expect(canvas.toDocument(original)).toEqual(original);
	});
});

it('startLeadsTo follows every kind of connection from a node that is there and on', () => {
	const node = (id: string, disabled = false) => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, disabled });
	const edge = (source: string, target: string, kind = 'main') => ({ id: `${source}-${target}`, kind, source: { nodeId: source, port: 'main' }, target: { nodeId: target, port: 'main' } });
	const graph: Document = {
		id: 'w',
		schemaVersion: 1,
		name: 'Two starts',
		nodes: [node('one'), node('two'), node('off', true), node('loader'), node('store'), node('last')],
		connections: [edge('one', 'loader'), edge('loader', 'store', 'document'), edge('store', 'last'), edge('last', 'loader'), edge('off', 'last')],
		settings: {}
	};
	expect(startLeadsTo(graph, 'one', 'last')).toBe(true);
	expect(startLeadsTo(graph, 'two', 'last')).toBe(false);
	expect(startLeadsTo(graph, 'off', 'last')).toBe(false);
	expect(startLeadsTo(graph, 'gone', 'last')).toBe(false);
});

describe('upstreamNodeNames', () => {
	const node = (id: string, name: string) => ({ id, name, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 } });
	const edge = (id: string, source: string, target: string, kind = 'main') => ({
		id,
		kind,
		source: { nodeId: source, port: 'main' },
		target: { nodeId: target, port: 'main' }
	});
	const graph: Document = {
		id: 'w',
		schemaVersion: 1,
		name: 'Graph',
		nodes: [node('a', 'Trigger'), node('b', 'Fetch'), node('c', 'Code'), node('d', 'After'), node('m', 'Model'), node('x', 'Unrelated')],
		connections: [edge('1', 'a', 'b'), edge('2', 'b', 'c'), edge('3', 'c', 'd'), edge('4', 'm', 'c', 'ai_languageModel'), edge('5', 'd', 'b')],
		settings: {}
	};

	it('names every node with an item path into the node, in document order', () => {
		// d → b closes a loop, so d is upstream of c too; the walk still ends.
		expect(upstreamNodeNames(graph, 'c')).toEqual(['Trigger', 'Fetch', 'After']);
	});

	it('leaves out attachments, nodes downstream, and nodes on no path', () => {
		expect(upstreamNodeNames(graph, 'a')).toEqual([]);
		expect(upstreamNodeNames(graph, 'c')).not.toContain('Model');
		expect(upstreamNodeNames(graph, 'c')).not.toContain('Unrelated');
	});
});

// UXE-10: D disables the selection, the way n8n's D does.
describe('toggleNodesDisabled', () => {
	const node = (id: string, disabled?: boolean) => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, ...(disabled === undefined ? {} : { disabled }) });
	const doc = (...nodes: ReturnType<typeof node>[]): Document => ({ schemaVersion: 1, name: 'w', nodes, connections: [], settings: {} }) as unknown as Document;

	it('disables every named node when any of them is enabled', () => {
		const next = toggleNodesDisabled(doc(node('a'), node('b', true), node('c')), ['a', 'b']);
		expect(next.nodes?.map((n) => n.disabled)).toEqual([true, true, undefined]);
	});

	it('enables them again when all of them are disabled, dropping the flag', () => {
		const next = toggleNodesDisabled(doc(node('a', true), node('b', true)), ['a', 'b']);
		expect(next.nodes?.map((n) => 'disabled' in n)).toEqual([false, false]);
	});

	it('leaves the other nodes as the same objects, and an empty selection alone', () => {
		const start = doc(node('a'), node('b'));
		const next = toggleNodesDisabled(start, ['a']);
		expect(next.nodes?.[1]).toBe(start.nodes?.[1]);
		expect(toggleNodesDisabled(start, [])).toBe(start);
		expect(toggleNodesDisabled(start, ['missing'])).toBe(start);
	});
});

// FEAT-jrrqs2 / FEAT-70j6dn: a pin is the node's entry in the document's
// pinData, keyed by name; a manual run feeds the pinned items instead of
// executing the node. What is pinned always comes from the caller.
describe('setPinnedData', () => {
	const node = (id: string) => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 } });
	const doc = (...nodes: ReturnType<typeof node>[]): Document => ({ schemaVersion: 1, name: 'w', nodes, connections: [], settings: {} }) as unknown as Document;

	it('pins each named node with the items given for it', () => {
		const next = setPinnedData(doc(node('a'), node('b')), new Map([['a', [{ json: { ran: 1 } }]], ['b', []]]));
		expect(next.pinData).toEqual({ a: [{ json: { ran: 1 } }], b: [] });
	});

	it('replaces a pin, and keeps the ones it was not given', () => {
		const start = { ...doc(node('a'), node('b')), pinData: { a: [{ json: { old: true } }], b: [{ json: { kept: true } }] } } as Document;
		const next = setPinnedData(start, new Map([['a', [{ json: { edited: true } }]]]));
		expect(next.pinData).toEqual({ a: [{ json: { edited: true } }], b: [{ json: { kept: true } }] });
	});

	it('unpins on null, dropping the field with the last pin', () => {
		const start = { ...doc(node('a'), node('b')), pinData: { a: [], b: [] } } as Document;
		expect(setPinnedData(start, new Map([['a', null]])).pinData).toEqual({ b: [] });
		const next = setPinnedData(start, new Map([['a', null], ['b', null]]));
		expect('pinData' in next).toBe(false);
		// Pinned and unpinned is byte-identical: no empty map is left behind.
		expect(next).toEqual(doc(node('a'), node('b')));
	});

	it('leaves an empty request alone, and unknown names', () => {
		const start = doc(node('a'));
		expect(setPinnedData(start, new Map())).toBe(start);
		expect(setPinnedData(start, new Map([['missing', []]]))).toBe(start);
	});

	it('carries a pin with a rename, the key pinData is keyed by', () => {
		const start = { ...doc(node('a')), pinData: { a: [{ json: { kept: true } }] } } as Document;
		const next = renameNode(start, 'a', 'Renamed');
		expect(next.pinData).toEqual({ Renamed: [{ json: { kept: true } }] });
	});

	it('shows the pin on the canvas projection, and only there', () => {
		const start = { ...doc(node('a'), node('b')), pinData: { a: [] } } as unknown as Document;
		const canvas = documentFromCanvas(start, []);
		expect(canvas.nodes[0].data.pinned).toBe(true);
		expect(canvas.nodes[1].data.pinned).toBeUndefined();
	});
});

describe('a new trigger’s minted path', () => {
	const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
	const trigger = (path: Partial<NonNullable<Definition['parameters']>[number]>, webhook: Definition['webhook'] | null = { name: 'default', pathParameter: 'path' }): Definition => ({
		type: 'test.hook',
		version: 1,
		displayName: 'Hook',
		category: 'Triggers',
		group: ['trigger'],
		source: 'builtin',
		inputs: [],
		outputs: [{ name: 'main', kind: 'main' }],
		parameters: [
			{ key: 'path', label: 'Path', kind: 'string', required: true, ...path },
			{ key: 'httpMethod', label: 'Method', kind: 'options', required: true, default: 'GET' }
		],
		sharedSettings: [],
		...(webhook ? { webhook } : {})
	});

	it('gives a webhook-style trigger a random path of its own', () => {
		const first = createWorkflowNode(trigger({}), { x: 0, y: 0 }, () => 'a');
		const second = createWorkflowNode(trigger({}), { x: 0, y: 0 }, () => 'b');
		expect(first.parameters?.path).toMatch(uuid);
		expect(second.parameters?.path).toMatch(uuid);
		expect(first.parameters?.path).not.toBe(second.parameters?.path);
		expect(first.parameters?.httpMethod).toBe('GET');
		expect(mintedPathKey(trigger({}))).toBe('path');
	});

	it('follows the parameter the webhook declaration names', () => {
		const chat: Definition = { ...trigger({}, { name: 'default', pathParameter: 'chatPath' }), parameters: [{ key: 'chatPath', label: 'Chat path', kind: 'string', required: true }] };
		expect(createWorkflowNode(chat, { x: 0, y: 0 }).parameters?.chatPath).toMatch(uuid);
	});

	it('keeps a declared default, and leaves alone a node that binds no path', () => {
		expect(createWorkflowNode(trigger({ default: '/' }), { x: 0, y: 0 }).parameters?.path).toBe('/');
		expect(createWorkflowNode(trigger({}, null), { x: 0, y: 0 }).parameters).not.toHaveProperty('path');
		expect(createWorkflowNode(trigger({ kind: 'options' }), { x: 0, y: 0 }).parameters).not.toHaveProperty('path');
		expect(mintedPathKey(trigger({ default: '/' }))).toBeNull();
	});

	it('treats an empty default as no path yet', () => {
		expect(createWorkflowNode(trigger({ default: '' }), { x: 0, y: 0 }).parameters?.path).toMatch(uuid);
	});

	it('copies a path as it is on duplicate, since the route is minted per node', () => {
		const minted = '0f8fad5b-d9cb-469f-a165-70867728950e';
		const document: Document = {
			id: 'w',
			schemaVersion: 1,
			name: 'W',
			settings: {},
			connections: [],
			nodes: [
				{ id: 'h1', name: 'Hook', type: 'test.hook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { path: minted } },
				{ id: 'h2', name: 'Orders', type: 'test.hook', typeVersion: 1, position: { x: 0, y: 200 }, parameters: { path: 'orders' } }
			]
		};
		let next = 0;
		const { document: copied, nodeIDs } = duplicateNodes(document, ['h1', 'h2'], undefined, () => `copy-${next++}`);
		const copies = (copied.nodes ?? []).filter((node) => nodeIDs.includes(node.id));
		expect(copies.map((node) => node.parameters?.path)).toEqual([minted, 'orders']);
		expect(copies.map((node) => node.id)).toEqual(['copy-0', 'copy-1']);
	});
});
