import { describe, expect, it } from 'vitest';

import type { Connection, Definition, Document, Node, Port } from '#lib/api/generated/models/index.js';

import { acceptsAnother, canConnect, connectTargets, connectionFromCanvas, connectionToNode, portLabel, removeNodesReconnecting, resolvedPorts } from './ports';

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
	sharedSettings: []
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
	parameters: [],
	sharedSettings: []
};

const toolConsumer: Definition = {
	type: 'kilasflow.agent',
	version: 1,
	displayName: 'Agent',
	category: 'AI',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'tool', kind: 'ai_tool' }],
	outputs: [],
	parameters: [],
	sharedSettings: []
};

const nodes: Node[] = [
	{ id: 'manual-1', name: 'Manual Trigger', type: manual.type, typeVersion: 1, position: { x: 0, y: 0 } },
	{ id: 'set-1', name: 'Set', type: set.type, typeVersion: 1, position: { x: 240, y: 0 } },
	{ id: 'agent-1', name: 'Agent', type: toolConsumer.type, typeVersion: 1, position: { x: 480, y: 0 } }
];

describe('registry-driven canvas connections', () => {
	it('creates a canonical connection only for matching declared output and input handles', () => {
		const connection = connectionFromCanvas(
			{ source: 'manual-1', sourceHandle: 'main', target: 'set-1', targetHandle: 'main' },
			nodes,
			[manual, set, toolConsumer],
			[],
			() => 'edge-1'
		);

		expect(connection).toEqual({
			id: 'edge-1',
			kind: 'main',
			source: { nodeId: 'manual-1', port: 'main' },
			target: { nodeId: 'set-1', port: 'main' }
		});
	});

	it('rejects incompatible, reversed, duplicate, and self connections before they reach the API', () => {
		const valid = { source: 'manual-1', sourceHandle: 'main', target: 'set-1', targetHandle: 'main' };
		const saved = [{ id: 'edge-1', kind: 'main', source: { nodeId: 'manual-1', port: 'main' }, target: { nodeId: 'set-1', port: 'main' } }];

		expect(canConnect({ source: 'manual-1', sourceHandle: 'main', target: 'agent-1', targetHandle: 'tool' }, nodes, [manual, set, toolConsumer], [])).toBe(false);
		expect(canConnect({ source: 'set-1', sourceHandle: 'main', target: 'manual-1', targetHandle: 'main' }, nodes, [manual, set, toolConsumer], [])).toBe(false);
		expect(canConnect(valid, nodes, [manual, set, toolConsumer], saved)).toBe(false);
		expect(canConnect({ source: 'set-1', sourceHandle: 'main', target: 'set-1', targetHandle: 'main' }, nodes, [manual, set, toolConsumer], [])).toBe(false);
	});
});

describe('canConnect port limits', () => {
	/**
	 * A port may bound how many edges it accepts — one language model, one
	 * memory, many tools. The compiler enforces this too; refusing here is what
	 * stops the editor offering a connection the server rejects on save.
	 */
	const agentDefinitions: Definition[] = [
		{
			type: 'test.model',
			version: 1,
			displayName: 'Model',
			category: 'AI',
			group: ['transform'],
			source: 'builtin',
			inputs: [],
			outputs: [{ name: 'model', kind: 'ai_languageModel' }],
			parameters: [],
			sharedSettings: []
		},
		{
			type: 'test.agent',
			version: 1,
			displayName: 'Agent',
			category: 'AI',
			group: ['transform'],
			source: 'builtin',
			inputs: [
				{ name: 'model', displayName: 'Chat Model', kind: 'ai_languageModel', maxConnections: 1 },
				{ name: 'tools', displayName: 'Tools', kind: 'ai_tool' }
			],
			outputs: [{ name: 'main', kind: 'main' }],
			parameters: [],
			sharedSettings: []
		}
	];

	const agentNodes: Node[] = [
		{ id: 'm1', name: 'M1', type: 'test.model', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'm2', name: 'M2', type: 'test.model', typeVersion: 1, position: { x: 0, y: 80 } },
		{ id: 'agent', name: 'Agent', type: 'test.agent', typeVersion: 1, position: { x: 200, y: 0 } }
	];

	it('wires a drop on a node’s body to the first port that can take it', () => {
		const drop = (from: { nodeID: string; port: string; type: 'source' | 'target' }, nodeID: string, existing: Connection[] = []) => connectionToNode(from, nodeID, agentNodes, agentDefinitions, existing);
		const wire = { source: 'm1', sourceHandle: 'model', target: 'agent', targetHandle: 'model' };
		expect(drop({ nodeID: 'm1', port: 'model', type: 'source' }, 'agent')).toEqual(wire);
		// Dragged the other way, from the slot to the node that fills it.
		expect(drop({ nodeID: 'agent', port: 'model', type: 'target' }, 'm1')).toEqual(wire);
		// The slot is full, the node takes nothing, or it is the node itself.
		const full = [{ id: 'e', kind: 'ai_languageModel', source: { nodeId: 'm1', port: 'model' }, target: { nodeId: 'agent', port: 'model' } }];
		expect(drop({ nodeID: 'm2', port: 'model', type: 'source' }, 'agent', full)).toBeNull();
		expect(drop({ nodeID: 'agent', port: 'main', type: 'source' }, 'm1')).toBeNull();
		expect(drop({ nodeID: 'agent', port: 'main', type: 'source' }, 'agent')).toBeNull();
	});

	it('accepts the first connection to a single-slot port', () => {
		expect(
			canConnect(
				{ source: 'm1', sourceHandle: 'model', target: 'agent', targetHandle: 'model' },
				agentNodes,
				agentDefinitions,
				[]
			)
		).toBe(true);
	});

	it('refuses a second connection to a single-slot port', () => {
		const existing: Connection[] = [
			{
				id: 'c1',
				kind: 'ai_languageModel',
				source: { nodeId: 'm1', port: 'model' },
				target: { nodeId: 'agent', port: 'model' }
			}
		];
		expect(
			canConnect(
				{ source: 'm2', sourceHandle: 'model', target: 'agent', targetHandle: 'model' },
				agentNodes,
				agentDefinitions,
				existing
			)
		).toBe(false);
	});

	// The slot's `+` stays while the port can take one more: a full single
	// slot loses it, the Tools port keeps it after its first tool.
	it('says whether a port takes another connection', () => {
		const model: Port = { name: 'model', kind: 'ai_languageModel', maxConnections: 1 };
		const tools: Port = { name: 'tools', kind: 'ai_tool' };
		expect(acceptsAnother(model, 0)).toBe(true);
		expect(acceptsAnother(model, 1)).toBe(false);
		expect(acceptsAnother(tools, 0)).toBe(true);
		expect(acceptsAnother(tools, 3)).toBe(true);
		expect(acceptsAnother({ ...tools, maxConnections: 0 }, 5)).toBe(true);
	});
});
describe('portLabel', () => {
	it('prefers the display name and falls back to the port name', () => {
		expect(portLabel({ name: 'model', kind: 'ai_languageModel', displayName: 'Chat Model' })).toBe('Chat Model');
		expect(portLabel({ name: 'main', kind: 'main' })).toBe('main');
	});
});

describe('version-tolerant port lookup', () => {
	it('connects an imported node through its resolved definition', () => {
		const imported: Node[] = [
			{ id: 'manual-1', name: 'Manual Trigger', type: manual.type, typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set-1', name: 'Edit Fields', type: set.type, typeVersion: 3.4, position: { x: 240, y: 0 } }
		];

		expect(
			canConnect(
				{ source: 'manual-1', sourceHandle: 'main', target: 'set-1', targetHandle: 'main' },
				imported,
				[manual, set],
				[]
			)
		).toBe(true);
	});
});

// Switch, Merge and the datastore derive their ports from their own parameters
// on the server (nodes/flow.go, nodes/datastore.go); these definitions mirror
// what the registry publishes for them.
const switchDefinition: Definition = {
	type: 'kilasflow.switch',
	version: 1,
	displayName: 'Switch',
	category: 'Flow',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: '0', displayName: 'Rule 1', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

const mergeDefinition: Definition = {
	type: 'kilasflow.merge',
	version: 1,
	displayName: 'Merge',
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [
		{ name: 'input1', displayName: 'Input 1', kind: 'main' },
		{ name: 'input2', displayName: 'Input 2', kind: 'main' }
	],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

const datastoreDefinition: Definition = {
	type: 'kilasflow.datastore',
	version: 1,
	displayName: 'Data table',
	category: 'Datastore',
	group: ['input'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

const switchBase = { id: 'switch-1', name: 'Switch', type: switchDefinition.type, typeVersion: 1, position: { x: 0, y: 0 } };
const mergeBase = { id: 'merge-1', name: 'Merge', type: mergeDefinition.type, typeVersion: 1, position: { x: 0, y: 0 } };
const datastoreBase = {
	id: 'datastore-1',
	name: 'Data table',
	type: datastoreDefinition.type,
	typeVersion: 1,
	position: { x: 0, y: 0 }
};

describe('resolvedPorts', () => {
	it('draws one Switch output per rule, named by position', () => {
		const node: Node = { ...switchBase, parameters: { rules: [{ conditions: [] }, { conditions: [] }, { conditions: [] }] } };
		const { inputs, outputs } = resolvedPorts(node, switchDefinition);

		expect(inputs).toEqual(switchDefinition.inputs);
		expect(outputs.map((port) => port.name)).toEqual(['0', '1', '2']);
		expect(outputs.map(portLabel)).toEqual(['Rule 1', 'Rule 2', 'Rule 3']);
	});

	it('labels a renamed Switch branch without moving its wire', () => {
		const node: Node = {
			...switchBase,
			parameters: {
				rules: [{ outputKey: 'gold' }, { renameOutput: 'silver' }, { outputKey: '', renameOutput: '' }]
			}
		};
		const { outputs } = resolvedPorts(node, switchDefinition);

		expect(outputs.map((port) => port.name)).toEqual(['0', '1', '2']);
		expect(outputs.map(portLabel)).toEqual(['gold', 'silver', 'Rule 3']);
	});

	it('reads the rules out of the n8n {values} wrapper', () => {
		const node: Node = { ...switchBase, parameters: { rules: { values: [{ outputKey: 'gold' }, {}] } } };
		const { outputs } = resolvedPorts(node, switchDefinition);

		expect(outputs.map((port) => port.name)).toEqual(['0', '1']);
		expect(outputs.map(portLabel)).toEqual(['gold', 'Rule 2']);
	});

	it('keeps the one port the picker shows when the server would reject the rule set', () => {
		const unreadable: Node[] = [
			{ ...switchBase, parameters: {} },
			{ ...switchBase, parameters: { rules: 'gold' } },
			{ ...switchBase, parameters: { rules: {}, fallbackOutput: 'extra' } },
			// An empty list is an error server-side too, so it falls back with
			// the rest rather than drawing a node with no way out.
			{ ...switchBase, parameters: { rules: [] } },
			// One entry that is not an object fails the whole node's rule set.
			{ ...switchBase, parameters: { rules: [{}, 'not an object'] } },
			// Past the ceiling the server declares nothing rather than the first
			// sixty-four, so the canvas must not either.
			{ ...switchBase, parameters: { rules: Array.from({ length: 65 }, () => ({})) } }
		];

		for (const node of unreadable) {
			expect(resolvedPorts(node, switchDefinition).outputs).toEqual([
				{ name: '0', displayName: 'Rule 1', kind: 'main' }
			]);
		}
	});

	it('adds the fallback output after the rules that are there', () => {
		const node: Node = { ...switchBase, parameters: { rules: [{}, {}], fallbackOutput: 'extra' } };
		const { outputs } = resolvedPorts(node, switchDefinition);

		expect(outputs.map((port) => port.name)).toEqual(['0', '1', '2']);
		expect(outputs.map(portLabel)).toEqual(['Rule 1', 'Rule 2', 'Fallback']);
	});

	it('draws every rule up to the server ceiling', () => {
		const rules = Array.from({ length: 64 }, (_, index) => ({ outputKey: `rule-${index}` }));
		const node: Node = { ...switchBase, parameters: { rules } };
		const { outputs } = resolvedPorts(node, switchDefinition);

		expect(outputs).toHaveLength(64);
		expect(outputs.at(-1)).toEqual({ name: '63', displayName: 'rule-63', kind: 'main' });
	});

	it('gives Merge as many inputs as it was told to take', () => {
		const absent: Node = { ...mergeBase, parameters: {} };
		const four: Node = { ...mergeBase, parameters: { numberInputs: 4 } };
		const one: Node = { ...mergeBase, parameters: { numberInputs: 1 } };
		const ninetyNine: Node = { ...mergeBase, parameters: { numberInputs: 99 } };

		expect(resolvedPorts(absent, mergeDefinition).inputs.map((port) => port.name)).toEqual(['input1', 'input2']);
		expect(resolvedPorts(four, mergeDefinition).inputs.map(portLabel)).toEqual([
			'Input 1',
			'Input 2',
			'Input 3',
			'Input 4'
		]);
		expect(resolvedPorts(one, mergeDefinition).inputs).toHaveLength(2);
		expect(resolvedPorts(ninetyNine, mergeDefinition).inputs).toHaveLength(32);
		expect(resolvedPorts(four, mergeDefinition).outputs).toEqual(mergeDefinition.outputs);
	});

	it('forks a datastore branch operation into two reachable outputs', () => {
		const labels = (operation: string) => {
			const node: Node = { ...datastoreBase, parameters: { operation } };
			const { inputs, outputs } = resolvedPorts(node, datastoreDefinition);

			expect(inputs).toEqual(datastoreDefinition.inputs);
			// Distinct names: the canvas handle id is the port name, so two
			// ports sharing one collapse into a single unreachable handle.
			expect(outputs.map((port) => port.name)).toEqual(['true', 'false']);
			return outputs.map(portLabel);
		};

		// The test the operation asks and its inverse, in that order.
		expect(labels('ifExists')).toEqual(['Row found', 'No row']);
		expect(labels('ifNotExists')).toEqual(['No row', 'Row found']);

		const insert: Node = { ...datastoreBase, parameters: { operation: 'insert' } };
		expect(resolvedPorts(insert, datastoreDefinition).outputs).toEqual(datastoreDefinition.outputs);
	});

	it('leaves a node without a port resolver on its definition', () => {
		const node: Node = { id: 'set-1', name: 'Set', type: set.type, typeVersion: 1, position: { x: 0, y: 0 } };
		const { inputs, outputs } = resolvedPorts(node, set);

		expect(inputs).toEqual(set.inputs);
		expect(outputs).toEqual(set.outputs);
	});
});

// nodes/ai_summarization.go `summarizationV2Inputs`: version 2 of the
// Summarization Chain resolves its inputs; version 1 keeps the ports it declares.
describe('the Summarization Chain', () => {
	const model = { name: 'model', displayName: 'Chat Model', kind: 'ai_languageModel', required: true, maxConnections: 1 };
	const definition: Definition = {
		type: 'kilasflow.chainSummarization',
		version: 2,
		displayName: 'Summarization Chain',
		category: 'AI',
		group: ['transform'],
		source: 'builtin',
		inputs: [{ name: 'main', kind: 'main' }, model],
		outputs: [{ name: 'main', kind: 'main' }],
		parameters: [],
		sharedSettings: []
	};
	const base = { id: 'sum-1', name: 'Summarize', type: definition.type, typeVersion: 2, position: { x: 0, y: 0 } };

	it('reads items on main with a model by default', () => {
		expect(resolvedPorts({ ...base, parameters: {} }, definition).inputs).toEqual([{ name: 'main', kind: 'main' }, model]);
	});

	it('adds a text splitter in advanced chunking', () => {
		const { inputs } = resolvedPorts({ ...base, parameters: { chunkingMode: 'advanced' } }, definition);
		expect(inputs.map((port) => port.name)).toEqual(['main', 'model', 'splitter']);
		expect(inputs[2]).toEqual({ name: 'splitter', displayName: 'Text Splitter', kind: 'ai_textSplitter', maxConnections: 1 });
	});

	it('takes a document loader instead of main when it reads documents', () => {
		const { inputs, outputs } = resolvedPorts(
			{ ...base, parameters: { operationMode: 'documentLoader', chunkingMode: 'advanced' } },
			definition
		);
		expect(inputs).toEqual([
			model,
			{ name: 'document', displayName: 'Document', kind: 'ai_document', required: true, maxConnections: 1 }
		]);
		expect(outputs).toEqual([{ name: 'main', kind: 'main' }]);
	});

	it('leaves version 1 with the ports it declares', () => {
		const v1 = { ...definition, version: 1 };
		const node = { ...base, typeVersion: 1, parameters: { operationMode: 'documentLoader' } };
		expect(resolvedPorts(node, v1).inputs).toEqual(definition.inputs);
	});
});

// nodes/ai_sentiment.go `sentimentPorts`: version 2 of Sentiment Analysis has
// one output per category; version 1 keeps its one output.
describe('Sentiment Analysis', () => {
	const model = { name: 'model', displayName: 'Chat Model', kind: 'ai_languageModel', required: true, maxConnections: 1 };
	const definition: Definition = {
		type: 'kilasflow.sentimentAnalysis',
		version: 2,
		displayName: 'Sentiment Analysis',
		category: 'AI',
		group: ['transform'],
		source: 'builtin',
		inputs: [{ name: 'main', kind: 'main' }, model],
		outputs: [
			{ name: '0', displayName: 'Positive', kind: 'main' },
			{ name: '1', displayName: 'Neutral', kind: 'main' },
			{ name: '2', displayName: 'Negative', kind: 'main' }
		],
		parameters: [],
		sharedSettings: []
	};
	const base = { id: 'sentiment-1', name: 'Sentiment', type: definition.type, typeVersion: 2, position: { x: 0, y: 0 } };
	const labels = (parameters: Node['parameters'], typeVersion = 2) =>
		resolvedPorts({ ...base, typeVersion, parameters }, definition).outputs.map((port) => `${port.name}=${port.displayName}`);
	const placeholder = ['0=Category 1'];

	it('has the default categories when the option is absent', () => {
		const defaults = ['0=Positive', '1=Neutral', '2=Negative'];
		expect(labels(undefined)).toEqual(defaults);
		expect(labels({})).toEqual(defaults);
		expect(labels({ options: {} })).toEqual(defaults);
		expect(labels({ options: { categories: null } })).toEqual(defaults);
		expect(labels({ options: 'x' })).toEqual(defaults);
		expect(labels({ options: ['Happy'] })).toEqual(defaults);
	});

	it('has one output per category, trimmed, in order', () => {
		expect(labels({ options: { categories: '  Happy ,Sad,   Angry  ' } })).toEqual(['0=Happy', '1=Sad', '2=Angry']);
		expect(labels({ options: { categories: 'Urgent' } })).toEqual(['0=Urgent']);
		const sixteen = Array.from({ length: 16 }, (_, index) => `mood ${index}`).join(',');
		expect(labels({ options: { categories: sixteen } })).toHaveLength(16);
	});

	it('draws the placeholder for a list the server refuses', () => {
		const seventeen = Array.from({ length: 17 }, (_, index) => `mood ${index}`).join(',');
		for (const categories of [
			'',
			'   ',
			'Happy,,Sad',
			'Happy, Sad,',
			'Happy, Sad, Happy',
			'Happy, sad, SAD',
			seventeen,
			3,
			['Happy'],
			{ mode: 'expression', value: '{{ $json.moods }}' }
		]) {
			expect(labels({ options: { categories } })).toEqual(placeholder);
		}
	});

	it('keeps the model input and adds the error output after the categories', () => {
		const { inputs, outputs } = resolvedPorts(
			{ ...base, parameters: { options: { categories: 'Happy, Sad' } }, settings: { onError: 'continueErrorOutput' } },
			definition
		);
		expect(inputs).toEqual(definition.inputs);
		expect(outputs.map((port) => port.name)).toEqual(['0', '1', 'error']);
	});

	it('leaves version 1 with its one output', () => {
		const v1: Definition = { ...definition, version: 1, outputs: [{ name: 'main', kind: 'main' }] };
		const node = { ...base, typeVersion: 1, parameters: { options: { categories: 'Happy, Sad' } } };
		expect(resolvedPorts(node, v1).outputs).toEqual([{ name: 'main', kind: 'main' }]);
	});

	it('reads the version off the resolved definition, not the node', () => {
		// The server picks the ports by the definition the node resolved to,
		// so where the node's own number and the definition disagree, the
		// definition decides.
		const parameters = { options: { categories: 'Happy, Sad' } };
		const v1: Definition = { ...definition, version: 1, outputs: [{ name: 'main', kind: 'main' }] };
		expect(resolvedPorts({ ...base, typeVersion: 2, parameters }, v1).outputs).toEqual([{ name: 'main', kind: 'main' }]);
		expect(resolvedPorts({ ...base, typeVersion: 1, parameters }, definition).outputs.map((port) => port.name)).toEqual(['0', '1']);
	});
});

describe('canConnect through resolved ports', () => {
	it('accepts a wire to a Switch branch the rules declare and refuses one past them', () => {
		const canvas: Node[] = [
			{ ...switchBase, parameters: { rules: [{}, {}, {}] } },
			{ id: 'set-1', name: 'Set', type: set.type, typeVersion: 1, position: { x: 240, y: 0 } }
		];

		expect(
			canConnect(
				{ source: 'switch-1', sourceHandle: '2', target: 'set-1', targetHandle: 'main' },
				canvas,
				[switchDefinition, set],
				[]
			)
		).toBe(true);
		expect(
			canConnect(
				{ source: 'switch-1', sourceHandle: '3', target: 'set-1', targetHandle: 'main' },
				canvas,
				[switchDefinition, set],
				[]
			)
		).toBe(false);
	});

	it('accepts a wire to the fourth Merge input and refuses a fifth', () => {
		const canvas: Node[] = [
			{ id: 'manual-1', name: 'Manual Trigger', type: manual.type, typeVersion: 1, position: { x: 0, y: 0 } },
			{ ...mergeBase, parameters: { numberInputs: 4 } }
		];

		expect(
			canConnect(
				{ source: 'manual-1', sourceHandle: 'main', target: 'merge-1', targetHandle: 'input4' },
				canvas,
				[manual, mergeDefinition],
				[]
			)
		).toBe(true);
		expect(
			canConnect(
				{ source: 'manual-1', sourceHandle: 'main', target: 'merge-1', targetHandle: 'input5' },
				canvas,
				[manual, mergeDefinition],
				[]
			)
		).toBe(false);
	});
});

describe('a node on continue-using-error-output', () => {
	const definition: Definition = {
		type: 'kilasflow.httpRequest',
		version: 1,
		displayName: 'HTTP Request',
		category: 'Core',
		group: ['transform'],
		source: 'builtin',
		inputs: [{ name: 'main', kind: 'main' }],
		outputs: [{ name: 'main', kind: 'main' }],
		parameters: [],
		sharedSettings: []
	};
	const node: Node = { id: 'call', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 0, y: 0 } };

	it('gains an Error output labelled Success / Error, mirroring the compiler', () => {
		// The engine routes failed items down an `error` port; a canvas that did
		// not draw it left the branch invisible and uneditable while the
		// Settings tab claimed errors stopped the node.
		const outputs = resolvedPorts({ ...node, settings: { onError: 'continueErrorOutput' } }, definition).outputs;

		expect(outputs.map((port) => port.name)).toEqual(['main', 'error']);
		expect(outputs.map((port) => port.displayName)).toEqual(['Success', 'Error']);
	});

	it('keeps the plain shape for every other On error mode', () => {
		expect(resolvedPorts(node, definition).outputs.map((port) => port.name)).toEqual(['main']);
		expect(resolvedPorts({ ...node, settings: { onError: 'continueRegularOutput' } }, definition).outputs.map((port) => port.name)).toEqual(['main']);
		expect(resolvedPorts({ ...node, settings: { onError: 'stopWorkflow' } }, definition).outputs.map((port) => port.name)).toEqual(['main']);
	});

	it('never duplicates an error port the document already declares', () => {
		const withError: Definition = { ...definition, outputs: [{ name: 'main', kind: 'main' }, { name: 'error', kind: 'main' }] };
		expect(resolvedPorts({ ...node, settings: { onError: 'continueErrorOutput' } }, withError).outputs.map((port) => port.name)).toEqual(['main', 'error']);
	});
});

// FEAT-w7n7x6: deleting the middle of a chain left its neighbours unwired.
describe('removeNodesReconnecting', () => {
	const ifNode: Definition = {
		...set,
		type: 'kilasflow.if',
		displayName: 'IF',
		outputs: [
			{ name: 'true', kind: 'main' },
			{ name: 'false', kind: 'main' }
		]
	};
	const merge: Definition = { ...set, type: 'kilasflow.merge', displayName: 'Merge' };
	const model: Definition = { ...set, type: 'test.model', displayName: 'Model', inputs: [], outputs: [{ name: 'model', kind: 'ai_languageModel' }] };
	const agent: Definition = {
		...set,
		type: 'test.agent',
		displayName: 'Agent',
		inputs: [
			{ name: 'main', kind: 'main' },
			{ name: 'model', kind: 'ai_languageModel', maxConnections: 1 }
		]
	};
	const catalogue = [manual, set, ifNode, merge, model, agent];

	const step = (id: string, definition: Definition = set, settings?: Node['settings']): Node => ({
		id,
		name: id,
		type: definition.type,
		typeVersion: 1,
		position: { x: 0, y: 0 },
		...(settings ? { settings } : {})
	});
	const wire = (id: string, from: string, to: string, sourcePort = 'main', targetPort = 'main', kind = 'main'): Connection => ({
		id,
		kind,
		source: { nodeId: from, port: sourcePort },
		target: { nodeId: to, port: targetPort }
	});
	const workflow = (nodeList: Node[], connections: Connection[]): Document => ({ id: 'w', schemaVersion: 1, name: 'w', nodes: nodeList, connections, settings: {} });
	const ids = () => {
		let next = 0;
		return () => `bridge-${(next += 1)}`;
	};
	const pairs = (document: Document) => (document.connections ?? []).map((c) => `${c.source.nodeId}.${c.source.port}>${c.target.nodeId}.${c.target.port}`);

	it('joins the single predecessor and successor of a removed middle node', () => {
		const before = workflow([step('a', manual), step('b'), step('c')], [wire('1', 'a', 'b'), wire('2', 'b', 'c')]);
		const { document: after, bridged } = removeNodesReconnecting(before, ['b'], catalogue, ids());

		expect((after.nodes ?? []).map((node) => node.id)).toEqual(['a', 'c']);
		expect(after.connections).toEqual([{ id: 'bridge-1', kind: 'main', source: { nodeId: 'a', port: 'main' }, target: { nodeId: 'c', port: 'main' } }]);
		expect(bridged).toHaveLength(1);
		// The input is not written to: the caller's draft is the undo step.
		expect(before.connections).toHaveLength(2);
	});

	it('keeps the ports the wires used, so a branch stays on its branch', () => {
		// IF.false → b → c: the bridge leaves from the false output, not the first.
		const before = workflow([step('if', ifNode), step('b'), step('c')], [wire('1', 'if', 'b', 'false'), wire('2', 'b', 'c')]);
		expect(pairs(removeNodesReconnecting(before, ['b'], catalogue, ids()).document)).toEqual(['if.false>c.main']);
	});

	it('only removes the wires at the ends of a chain', () => {
		const before = workflow([step('a', manual), step('b'), step('c')], [wire('1', 'a', 'b'), wire('2', 'b', 'c')]);
		expect(pairs(removeNodesReconnecting(before, ['a'], catalogue, ids()).document)).toEqual(['b.main>c.main']);
		expect(pairs(removeNodesReconnecting(before, ['c'], catalogue, ids()).document)).toEqual(['a.main>b.main']);
	});

	it('does not guess when a node has several inputs or several outputs', () => {
		// Two inputs: a Merge fed by two branches.
		const fanIn = workflow([step('a', manual), step('x'), step('m', merge), step('c')], [wire('1', 'a', 'm'), wire('2', 'x', 'm'), wire('3', 'm', 'c')]);
		expect(removeNodesReconnecting(fanIn, ['m'], catalogue, ids()).document.connections).toEqual([]);

		// Two connected outputs: both branches of an IF.
		const branches = workflow([step('a', manual), step('if', ifNode), step('t'), step('f')], [wire('1', 'a', 'if'), wire('2', 'if', 't', 'true'), wire('3', 'if', 'f', 'false')]);
		expect(removeNodesReconnecting(branches, ['if'], catalogue, ids()).document.connections).toEqual([]);

		// One output that fans out to two nodes.
		const fanOut = workflow([step('a', manual), step('b'), step('c'), step('d')], [wire('1', 'a', 'b'), wire('2', 'b', 'c'), wire('3', 'b', 'd')]);
		expect(removeNodesReconnecting(fanOut, ['b'], catalogue, ids()).document.connections).toEqual([]);
	});

	it('bridges an IF with one connected branch, which has one way through it', () => {
		const before = workflow([step('a', manual), step('if', ifNode), step('t')], [wire('1', 'a', 'if'), wire('2', 'if', 't', 'true')]);
		expect(pairs(removeNodesReconnecting(before, ['if'], catalogue, ids()).document)).toEqual(['a.main>t.main']);
	});

	it('never carries an error output over, and does not let it block the main path', () => {
		const failing = { onError: 'continueErrorOutput' };
		// Main path and an error branch: the main path is joined, the error wire goes.
		const both = workflow([step('a', manual), step('b', set, failing), step('c'), step('handler')], [wire('1', 'a', 'b'), wire('2', 'b', 'c'), wire('3', 'b', 'handler', 'error')]);
		expect(pairs(removeNodesReconnecting(both, ['b'], catalogue, ids()).document)).toEqual(['a.main>c.main']);

		// Only an error branch: joining it would send every item to the handler.
		const onlyError = workflow([step('a', manual), step('b', set, failing), step('handler')], [wire('1', 'a', 'b'), wire('2', 'b', 'handler', 'error')]);
		expect(removeNodesReconnecting(onlyError, ['b'], catalogue, ids()).document.connections).toEqual([]);
	});

	it('leaves attachment connections out of it', () => {
		// An agent with a model attached, in the middle of a chain: the main path
		// is joined and the model is left on the canvas, unwired.
		const before = workflow([step('a', manual), step('agent', agent), step('gpt', model), step('c')], [wire('1', 'a', 'agent'), wire('2', 'agent', 'c'), wire('3', 'gpt', 'agent', 'model', 'model', 'ai_languageModel')]);
		const after = removeNodesReconnecting(before, ['agent'], catalogue, ids()).document;
		expect(pairs(after)).toEqual(['a.main>c.main']);
		expect((after.nodes ?? []).map((node) => node.id)).toEqual(['a', 'gpt', 'c']);

		// Removing the sub-node itself joins nothing.
		const withoutModel = removeNodesReconnecting(before, ['gpt'], catalogue, ids());
		expect(pairs(withoutModel.document)).toEqual(['a.main>agent.main', 'agent.main>c.main']);
		expect(withoutModel.bridged).toEqual([]);
	});

	it('does not add a wire the canvas would refuse', () => {
		// a already reaches c directly: the bridge would be a duplicate.
		const duplicate = workflow([step('a', manual), step('b'), step('c')], [wire('1', 'a', 'b'), wire('2', 'b', 'c'), wire('3', 'a', 'c')]);
		expect(pairs(removeNodesReconnecting(duplicate, ['b'], catalogue, ids()).document)).toEqual(['a.main>c.main']);
		expect(removeNodesReconnecting(duplicate, ['b'], catalogue, ids()).bridged).toEqual([]);

		// A two-node loop: the bridge would wire a node to itself.
		const loop = workflow([step('a'), step('b')], [wire('1', 'a', 'b'), wire('2', 'b', 'a')]);
		expect(removeNodesReconnecting(loop, ['b'], catalogue, ids()).document.connections).toEqual([]);
	});

	it('joins what is left when several neighbours are removed together', () => {
		const before = workflow([step('a', manual), step('b'), step('c'), step('d')], [wire('1', 'a', 'b'), wire('2', 'b', 'c'), wire('3', 'c', 'd')]);
		const result = removeNodesReconnecting(before, ['b', 'c'], catalogue, ids());
		expect(pairs(result.document)).toEqual(['a.main>d.main']);
		// The wire made for the first removal went with the second; one is reported.
		expect(result.bridged).toHaveLength(1);
		expect(pairs(removeNodesReconnecting(before, ['c', 'b'], catalogue, ids()).document)).toEqual(['a.main>d.main']);
	});

	it('ignores an id that is not in the document', () => {
		const before = workflow([step('a', manual), step('b')], [wire('1', 'a', 'b')]);
		expect(removeNodesReconnecting(before, ['missing'], catalogue, ids()).document).toEqual(before);
	});
});

const classifierDefinition: Definition = {
	type: 'kilasflow.textClassifier',
	version: 1,
	displayName: 'Text Classifier',
	category: 'AI',
	group: ['transform'],
	source: 'builtin',
	inputs: [
		{ name: 'main', kind: 'main' },
		{ name: 'model', kind: 'ai_languageModel' },
	],
	outputs: [{ name: '0', displayName: 'Category 1', kind: 'main' }],
	parameters: [],
	sharedSettings: [],
};

function classifierNode(parameters: Record<string, unknown>): Node {
	return {
		id: 'classifier-1',
		name: 'Classify',
		type: classifierDefinition.type,
		typeVersion: 1,
		position: { x: 0, y: 0 },
		parameters,
	} as Node;
}

const categories = (...names: unknown[]) => ({
	values: names.map((category) => ({ category })),
});

describe('resolvedPorts for the Text Classifier', () => {
	it('draws one output per category, named by position and labelled by category', () => {
		const { outputs } = resolvedPorts(
			classifierNode({ categories: categories('billing', ' bug ') }),
			classifierDefinition,
		);
		expect(outputs).toEqual([
			{ name: '0', displayName: 'billing', kind: 'main' },
			{ name: '1', displayName: 'bug', kind: 'main' },
		]);
	});

	it('adds Other after the categories when the extra branch is on', () => {
		const { outputs } = resolvedPorts(
			classifierNode({
				categories: categories('billing', 'bug'),
				options: { fallback: 'other' },
			}),
			classifierDefinition,
		);
		expect(outputs.map((port) => `${port.name}:${port.displayName}`)).toEqual([
			'0:billing',
			'1:bug',
			'2:Other',
		]);
		const discard = resolvedPorts(
			classifierNode({
				categories: categories('billing'),
				options: { fallback: 'discard' },
			}),
			classifierDefinition,
		);
		expect(discard.outputs).toHaveLength(1);
	});

	it('draws the placeholder for a category set the server refuses', () => {
		for (const parameters of [
			{},
			{ categories: { values: [] } },
			{ categories: categories('a', 'a') },
			{ categories: categories('a', '') },
			{ categories: { values: 'not a list' } },
			{
				categories: categories(...Array.from({ length: 17 }, (_, index) => `c${index}`)),
			},
			{ categories: categories('other'), options: { fallback: 'other' } },
			{ categories: categories('a'), options: { fallback: 'elsewhere' } },
			{
				categories: categories('a'),
				options: { fallback: { mode: 'expression', value: "{{ 'other' }}" } },
			},
			{ categories: categories('a'), options: { fallbackCategory: 'nowhere' } },
		]) {
			expect(resolvedPorts(classifierNode(parameters), classifierDefinition).outputs).toEqual(
				classifierDefinition.outputs,
			);
		}
	});

	it('keeps the error output after the categories', () => {
		const node = {
			...classifierNode({ categories: categories('a', 'b') }),
			settings: { onError: 'continueErrorOutput' },
		} as Node;
		expect(resolvedPorts(node, classifierDefinition).outputs.map((port) => port.name)).toEqual([
			'0',
			'1',
			'error',
		]);
	});
});

// The menu that draws a wire without a drag (WCAG 2.5.7) offers what a drag
// would be allowed to do, and nothing else.
describe('connectTargets', () => {
	const branch: Definition = { ...set, type: 'kilasflow.if', displayName: 'IF', outputs: [{ name: 'true', kind: 'main' }, { name: 'false', kind: 'main' }] };
	const at = (id: string, type: string, x: number): Node => ({ id, name: id, type, typeVersion: 1, position: { x, y: 0 } });
	const all = [manual, set, toolConsumer, branch];

	it('lists the steps that take the output, the nearest first, and never the node itself or a trigger', () => {
		const canvas = [at('start', manual.type, 0), at('far', set.type, 900), at('near', set.type, 300), at('agent', toolConsumer.type, 100)];
		expect(connectTargets('start', canvas, all, []).map((target) => target.name)).toEqual(['near', 'far']);
		expect(connectTargets('near', canvas, all, []).map((target) => target.name)).toEqual(['far']);
	});

	it('leaves out a wire that is there already, and offers a branch by each of its outputs', () => {
		const canvas = [at('check', branch.type, 0), at('next', set.type, 300)];
		const wire: Connection = { id: 'c', kind: 'main', source: { nodeId: 'check', port: 'true' }, target: { nodeId: 'next', port: 'main' } };
		expect(connectTargets('check', canvas, all, []).map((target) => target.output.name)).toEqual(['true', 'false']);
		expect(connectTargets('check', canvas, all, [wire]).map((target) => target.output.name)).toEqual(['false']);
	});

	it('is empty for a node the catalogue does not know', () => {
		expect(connectTargets('x', [at('x', 'pack.gone', 0), at('next', set.type, 300)], all, [])).toEqual([]);
		expect(connectTargets('nobody', [], all, [])).toEqual([]);
	});
});
