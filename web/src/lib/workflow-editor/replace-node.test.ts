import { describe, expect, it } from 'vitest';

import type { Connection, Definition, Document, Node } from '#lib/api/generated/models/index.js';

import { suggestedReplacement } from './placeholder';
import { replaceNode } from './replace-node';

const base = { category: 'Core', group: [], parameters: [], sharedSettings: [], source: 'builtin' } as unknown as Definition;
const port = (name: string, kind = 'main') => ({ name, kind });

const PLACEHOLDER: Definition = {
	...base,
	type: 'kilasflow.unsupported',
	version: 2,
	displayName: 'Unsupported node',
	inputs: [port('main'), port('input2'), port('inModel', 'ai_languageModel'), port('inTool', 'ai_tool')],
	outputs: [port('main'), port('output1'), port('outModel', 'ai_languageModel'), port('outTool', 'ai_tool')]
};
const HTTP: Definition = {
	...base,
	type: 'kilasflow.httpRequest',
	version: 1,
	displayName: 'HTTP Request',
	parameters: [{ key: 'url', label: 'URL', kind: 'string', required: true, default: 'https://example.com' }],
	inputs: [port('main')],
	outputs: [port('main')]
};
const IF: Definition = { ...base, type: 'kilasflow.if', version: 1, displayName: 'If', inputs: [port('main')], outputs: [port('true'), port('false')] };
const MERGE: Definition = { ...base, type: 'kilasflow.merge', version: 1, displayName: 'Merge', inputs: [port('input1'), port('input2')], outputs: [port('main')] };
const AGENT: Definition = {
	...base,
	type: 'kilasflow.agent',
	version: 1,
	displayName: 'AI Agent',
	inputs: [port('main'), port('model', 'ai_languageModel'), port('tools', 'ai_tool')],
	outputs: [port('main')]
};
const MODEL: Definition = { ...base, type: 'kilasflow.model', version: 1, displayName: 'Model', inputs: [], outputs: [port('model', 'ai_languageModel')] };
const TOOL: Definition = { ...base, type: 'kilasflow.tool', version: 1, displayName: 'Tool', inputs: [], outputs: [port('tool', 'ai_tool')] };
const SET: Definition = { ...base, type: 'kilasflow.set', version: 1, displayName: 'Set', inputs: [port('main')], outputs: [port('main')] };
const MANUAL: Definition = { ...base, type: 'kilasflow.manual', version: 1, displayName: 'Manual Trigger', group: ['trigger'], inputs: [], outputs: [port('main')] } as unknown as Definition;
const DEFINITIONS = [PLACEHOLDER, HTTP, IF, MERGE, AGENT, MODEL, TOOL, SET];

const node = (id: string, name: string, type: string, version = 1, extra: Partial<Node> = {}): Node => ({ id, name, type, typeVersion: version, position: { x: 0, y: 0 }, ...extra });
const wire = (id: string, from: string, fromPort: string, to: string, toPort: string, kind = 'main'): Connection => ({
	id,
	kind,
	source: { nodeId: from, port: fromPort },
	target: { nodeId: to, port: toPort }
});

function ids(): () => string {
	let next = 0;
	return () => `new-${String(++next)}`;
}

function wiresOf(document: Document): string[] {
	return (document.connections ?? []).map((connection) => `${connection.source.nodeId}:${connection.source.port}>${connection.target.nodeId}:${connection.target.port}`).sort();
}

const placeholder = node('p', 'SerpAPI', 'kilasflow.unsupported', 2, {
	position: { x: 400, y: 120 },
	parameters: { originalType: '@n8n/n8n-nodes-langchain.toolSerpApi', original: { type: 'x' } },
	settings: { notes: 'Search the web', notesInFlow: true, retryOnFail: true },
	disabled: true
});

describe('replaceNode', () => {
	it('puts the new node where the old one stood, with its name, note and disabled flag, and fresh parameters', () => {
		const document: Document = { schemaVersion: 1, name: 'w', nodes: [node('a', 'Start', 'kilasflow.set'), placeholder, node('b', 'After', 'kilasflow.set')], connections: [] } as unknown as Document;
		const result = replaceNode(document, 'p', HTTP, DEFINITIONS, ids(), ids());
		expect(result).not.toBeNull();
		const nodes = result!.document.nodes ?? [];
		// Same place in the list, so the canvas order and tidy-up do not move.
		expect(nodes.map((entry) => entry.id)).toEqual(['a', 'new-1', 'b']);
		expect(nodes[1]).toMatchObject({
			id: 'new-1',
			name: 'SerpAPI',
			type: 'kilasflow.httpRequest',
			typeVersion: 1,
			position: { x: 400, y: 120 },
			disabled: true,
			parameters: { url: 'https://example.com' },
			settings: { notes: 'Search the web', notesInFlow: true }
		});
		// The old type's configuration and settings do not leak into the new type.
		expect(nodes[1].parameters).not.toHaveProperty('originalType');
		expect(nodes[1].settings).not.toHaveProperty('retryOnFail');
		expect(result!.nodeID).toBe('new-1');
	});

	it('moves main wires to the same input and output positions', () => {
		const document = {
			nodes: [node('a', 'A', 'kilasflow.set'), node('b', 'B', 'kilasflow.set'), placeholder, node('c', 'C', 'kilasflow.set'), node('d', 'D', 'kilasflow.set')],
			connections: [wire('1', 'a', 'main', 'p', 'main'), wire('2', 'b', 'main', 'p', 'input2'), wire('3', 'p', 'main', 'c', 'main'), wire('4', 'p', 'output1', 'd', 'main')]
		} as unknown as Document;

		const merged = replaceNode(document, 'p', MERGE, DEFINITIONS, ids(), ids())!;
		expect(wiresOf(merged.document)).toEqual(['a:main>new-1:input1', 'b:main>new-1:input2', 'new-1:main>c:main']);
		expect(merged).toMatchObject({ kept: 3, dropped: 1 });

		const branched = replaceNode(document, 'p', IF, DEFINITIONS, ids(), ids())!;
		expect(wiresOf(branched.document)).toEqual(['a:main>new-1:main', 'new-1:false>d:main', 'new-1:true>c:main']);
		expect(branched).toMatchObject({ kept: 3, dropped: 1 });
	});

	it('moves attachment wires by kind, and drops the ones the new node has no port for', () => {
		const document = {
			nodes: [node('m', 'Model', 'kilasflow.model'), node('t', 'Tool', 'kilasflow.tool'), node('a', 'A', 'kilasflow.set'), placeholder],
			connections: [wire('1', 'a', 'main', 'p', 'main'), wire('2', 'm', 'model', 'p', 'inModel', 'ai_languageModel'), wire('3', 't', 'tool', 'p', 'inTool', 'ai_tool')]
		} as unknown as Document;

		const agent = replaceNode(document, 'p', AGENT, DEFINITIONS, ids(), ids())!;
		expect(wiresOf(agent.document)).toEqual(['a:main>new-1:main', 'm:model>new-1:model', 't:tool>new-1:tools']);
		expect(agent.dropped).toBe(0);
		for (const connection of agent.document.connections ?? []) {
			expect(connection.id.startsWith('new-')).toBe(true);
		}

		const http = replaceNode(document, 'p', HTTP, DEFINITIONS, ids(), ids())!;
		expect(wiresOf(http.document)).toEqual(['a:main>new-1:main']);
		expect(http).toMatchObject({ kept: 1, dropped: 2 });
	});

	it('leaves wires between other nodes alone', () => {
		const document = {
			nodes: [node('a', 'A', 'kilasflow.set'), node('b', 'B', 'kilasflow.set'), placeholder],
			connections: [wire('keep', 'a', 'main', 'b', 'main'), wire('1', 'b', 'main', 'p', 'main')]
		} as unknown as Document;
		const result = replaceNode(document, 'p', HTTP, DEFINITIONS, ids(), ids())!;
		expect(result.document.connections?.find((connection) => connection.id === 'keep')).toEqual(wire('keep', 'a', 'main', 'b', 'main'));
	});

	it('answers null for a node that is not there', () => {
		const document = { nodes: [node('a', 'A', 'kilasflow.set')], connections: [] } as unknown as Document;
		expect(replaceNode(document, 'missing', HTTP, DEFINITIONS)).toBeNull();
	});

	it('works when the new type is missing from the list it is given', () => {
		const document = { nodes: [node('a', 'A', 'kilasflow.set'), placeholder], connections: [wire('1', 'a', 'main', 'p', 'main')] } as unknown as Document;
		const result = replaceNode(document, 'p', HTTP, [PLACEHOLDER, SET], ids(), ids())!;
		expect(wiresOf(result.document)).toEqual(['a:main>new-1:main']);
	});
	it('keeps an error output on the error output, never on an ordinary branch', () => {
		const failing = { ...placeholder, settings: { onError: 'continueErrorOutput' } } as Node;
		const document = {
			nodes: [node('a', 'A', 'kilasflow.set'), failing, node('ok', 'OK', 'kilasflow.set'), node('err', 'Handler', 'kilasflow.set')],
			connections: [wire('1', 'a', 'main', 'p', 'main'), wire('2', 'p', 'main', 'ok', 'main'), wire('3', 'p', 'error', 'err', 'main')]
		} as unknown as Document;
		const before = JSON.stringify(document);

		// If has a second main output, false: the error wire must not land there.
		const branched = replaceNode(document, 'p', IF, DEFINITIONS, ids(), ids())!;
		expect(branched.document.nodes?.[1].settings).toMatchObject({ onError: 'continueErrorOutput' });
		expect(wiresOf(branched.document)).toEqual(['a:main>new-1:main', 'new-1:error>err:main', 'new-1:true>ok:main']);
		expect(branched).toMatchObject({ kept: 3, dropped: 0 });
		// The document it was given is left as it was.
		expect(JSON.stringify(document)).toBe(before);
	});

	it('drops an error wire when the old node no longer continues through an error output', () => {
		const document = {
			nodes: [placeholder, node('err', 'Handler', 'kilasflow.set')],
			connections: [wire('1', 'p', 'error', 'err', 'main')]
		} as unknown as Document;
		const result = replaceNode(document, 'p', IF, DEFINITIONS, ids(), ids())!;
		expect(wiresOf(result.document)).toEqual([]);
		expect(result).toMatchObject({ kept: 0, dropped: 1 });
	});

	it('drops a main wire from a port the old node does not declare instead of moving it to the first branch', () => {
		const document = {
			nodes: [{ ...placeholder, type: 'kilasflow.gone' } as Node, node('c', 'C', 'kilasflow.set')],
			connections: [wire('1', 'p', 'output3', 'c', 'main')]
		} as unknown as Document;
		const result = replaceNode(document, 'p', IF, DEFINITIONS, ids(), ids())!;
		expect(result).toMatchObject({ kept: 0, dropped: 1 });
	});

	it('drops the wires into a placeholder replaced by a trigger, and keeps the ones out of it', () => {
		// The importer suggests the Manual Trigger for n8n's legacy Start node,
		// which may have had a wire in: a trigger has no input to keep it on.
		const document = {
			nodes: [node('a', 'A', 'kilasflow.set'), placeholder, node('c', 'C', 'kilasflow.set')],
			connections: [wire('1', 'a', 'main', 'p', 'main'), wire('2', 'p', 'main', 'c', 'main')]
		} as unknown as Document;
		const result = replaceNode(document, 'p', MANUAL, [...DEFINITIONS, MANUAL], ids(), ids())!;
		expect(wiresOf(result.document)).toEqual(['new-1:main>c:main']);
		expect(result).toMatchObject({ kept: 1, dropped: 1 });
	});

	it("keeps the placeholder's name even when another node already has the new type's name", () => {
		// The fresh node is first named apart from the others (HTTP Request 1),
		// then takes the old name, which no other node has: the workflow ends
		// with no two nodes of one name and no rename to chase in expressions.
		const document = {
			nodes: [node('h', 'HTTP Request', 'kilasflow.httpRequest'), placeholder],
			connections: []
		} as unknown as Document;
		const result = replaceNode(document, 'p', HTTP, DEFINITIONS, ids(), ids())!;
		const names = (result.document.nodes ?? []).map((entry) => entry.name);
		expect(names).toEqual(['HTTP Request', 'SerpAPI']);
	});

	it("replaces a placeholder with the importer's suggestion as with any picked node", () => {
		const suggested = { ...placeholder, parameters: { ...placeholder.parameters, reason: 'r', replacement: 'Use HTTP Request (kilasflow.httpRequest).', replacementType: 'kilasflow.httpRequest' } } as Node;
		const document = { nodes: [node('a', 'A', 'kilasflow.set'), suggested], connections: [wire('1', 'a', 'main', 'p', 'main')] } as unknown as Document;
		const entry = suggestedReplacement(suggested, DEFINITIONS);
		expect(entry?.type).toBe('kilasflow.httpRequest');
		const result = replaceNode(document, 'p', entry!, DEFINITIONS, ids(), ids())!;
		const fresh = result.document.nodes?.[1];
		expect(fresh).toMatchObject({ type: 'kilasflow.httpRequest', name: 'SerpAPI', position: { x: 400, y: 120 } });
		// What the importer stored belongs to the placeholder and goes with it.
		expect(fresh?.parameters).toEqual({ url: 'https://example.com' });
		expect(wiresOf(result.document)).toEqual(['a:main>new-1:main']);
	});

	it('works the same for a placeholder with no suggestion', () => {
		const document = { nodes: [node('a', 'A', 'kilasflow.set'), placeholder], connections: [wire('1', 'a', 'main', 'p', 'main')] } as unknown as Document;
		expect(suggestedReplacement(placeholder, DEFINITIONS)).toBeNull();
		const result = replaceNode(document, 'p', SET, DEFINITIONS, ids(), ids())!;
		expect(result.document.nodes?.[1]).toMatchObject({ type: 'kilasflow.set', name: 'SerpAPI' });
		expect(result).toMatchObject({ kept: 1, dropped: 0 });
	});

	describe('a vector store placeholder', () => {
		// The real Qdrant store's shape: main in and out statically, its ports
		// decided by its mode, which defaults to insert.
		const QDRANT: Definition = {
			...base,
			type: 'kilasflow.vectorStoreQdrant',
			version: 1,
			displayName: 'Qdrant Vector Store',
			category: 'AI',
			parameters: [
				{
					key: 'mode',
					label: 'Mode',
					kind: 'options',
					required: false,
					default: 'insert',
					options: [
						{ label: 'Insert documents', value: 'insert' },
						{ label: 'Get many', value: 'getMany' },
						{ label: 'Retrieve as tool', value: 'retrieve-as-tool' },
						{ label: 'Retrieve (for vector store tool)', value: 'retrieve' }
					]
				}
			],
			inputs: [port('main')],
			outputs: [port('main')]
		} as unknown as Definition;
		const STORE_PLACEHOLDER: Definition = {
			...PLACEHOLDER,
			version: 1,
			inputs: [port('main'), port('inEmbedding', 'ai_embedding')],
			outputs: [port('main'), port('outTool', 'ai_tool')]
		};
		const EMBEDDINGS: Definition = { ...base, type: 'kilasflow.embeddingsStub', version: 1, displayName: 'Embeddings', inputs: [], outputs: [port('embedding', 'ai_embedding')] };
		const STORE_DEFINITIONS = [STORE_PLACEHOLDER, QDRANT, AGENT, EMBEDDINGS];

		const weaviate = (parameters: Record<string, unknown>) =>
			node('p', 'Weaviate', 'kilasflow.unsupported', 1, {
				parameters: {
					originalType: '@n8n/n8n-nodes-langchain.vectorStoreWeaviate',
					original: { type: '@n8n/n8n-nodes-langchain.vectorStoreWeaviate', parameters: { mode: 'retrieve-as-tool' } },
					reason: 'KilasFlow has no equivalent of the n8n node "@n8n/n8n-nodes-langchain.vectorStoreWeaviate".',
					replacement: 'Keep the documents in a vector store KilasFlow has: Qdrant Vector Store (kilasflow.vectorStoreQdrant).',
					replacementType: 'kilasflow.vectorStoreQdrant',
					...parameters
				}
			});
		const wired = (store: Node): Document =>
			({
				nodes: [node('agent', 'Agent', 'kilasflow.agent'), node('emb', 'Embeddings', 'kilasflow.embeddingsStub'), store],
				connections: [wire('1', 'p', 'outTool', 'agent', 'tools', 'ai_tool'), wire('2', 'emb', 'embedding', 'p', 'inEmbedding', 'ai_embedding')]
			}) as unknown as Document;

		it('keeps its agent tool and embeddings wires when replaced with the suggestion in the stored mode', () => {
			const store = weaviate({ replacementParameters: { mode: 'retrieve-as-tool' } });
			const entry = suggestedReplacement(store, STORE_DEFINITIONS);
			expect(entry?.type).toBe('kilasflow.vectorStoreQdrant');
			const result = replaceNode(wired(store), 'p', entry!, STORE_DEFINITIONS, ids(), ids())!;
			expect(result.document.nodes?.[2]).toMatchObject({ type: 'kilasflow.vectorStoreQdrant', name: 'Weaviate', parameters: { mode: 'retrieve-as-tool' } });
			expect(wiresOf(result.document)).toEqual(['emb:embedding>new-1:embedding', 'new-1:tool>agent:tools']);
			expect(result).toMatchObject({ kept: 2, dropped: 0 });
			// The stored parameters are the importer's, and do not travel as settings.
			expect(result.document.nodes?.[2].parameters).not.toHaveProperty('replacementParameters');
		});

		it('loses the agent wire in the default mode, which is what the stored mode prevents', () => {
			const store = weaviate({});
			const result = replaceNode(wired(store), 'p', QDRANT, STORE_DEFINITIONS, ids(), ids())!;
			expect(result.document.nodes?.[2].parameters).toMatchObject({ mode: 'insert' });
			expect(wiresOf(result.document)).toEqual(['emb:embedding>new-1:embedding']);
			expect(result).toMatchObject({ kept: 1, dropped: 1 });
		});

		it('leaves out a stored value the picked node does not offer, and a key it does not declare', () => {
			const store = weaviate({ replacementParameters: { mode: 'update', collection: 'x' } });
			const result = replaceNode(wired(store), 'p', QDRANT, STORE_DEFINITIONS, ids(), ids())!;
			expect(result.document.nodes?.[2].parameters).toEqual({ mode: 'insert' });
		});
	});
});
