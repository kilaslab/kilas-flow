import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import type { Definition, Document, Node, Port, PropertyDefinition } from '#lib/api/generated/models/index.js';

import { catalogEntries, entryLabel, matchedAlias, modeVariants, roleLabel, searchCatalog, withVariant, type CatalogEntry } from './catalog';
import { createWorkflowNode } from './document';
import { buildPickerRows, pickerRowID } from './picker-rows';
import { connectionForPickedNode, resolvedPorts, staleConnections } from './ports';

// FEAT-q80xe3: a vector store's ports depend on its Mode, so its static ports
// (main in, main out) never fit an attachment slot. The picker offers it once
// per mode that does fit, carrying that mode.

type GoldenCase = { name: string; nodeType: string; parameters: Record<string, unknown> | null; inputs: Port[] | null; outputs: Port[] | null };
type Golden = { definitions: Record<string, { inputs: Port[] | null; outputs: Port[] | null }>; cases: GoldenCase[] };

const golden = JSON.parse(
	readFileSync(fileURLToPath(new URL('../../../../nodes/testdata/ports_for.golden.json', import.meta.url)), 'utf8')
) as Golden;

const TOOL = 'ai_tool';
const VECTOR_STORE = 'ai_vectorStore';

/** The Mode options both stores declare in Go (nodes/pgvector.go, nodes/pgvector_customer.go). */
const MODE_OPTIONS = [
	{ label: 'Insert documents', value: 'insert' },
	{ label: 'Get many', value: 'getMany' },
	{ label: 'Retrieve as tool', value: 'retrieve-as-tool' },
	{ label: 'Retrieve (for vector store tool)', value: 'retrieve' }
];

function modeProperty(options = MODE_OPTIONS, defaultValue?: string): PropertyDefinition {
	return { key: 'mode', label: 'Mode', kind: 'options', required: false, options, ...(defaultValue !== undefined ? { default: defaultValue } : {}) };
}

function definitionOf(type: string, displayName: string, parameters: PropertyDefinition[], extra: Partial<Definition> = {}): Definition {
	const declared = golden.definitions[type];
	return {
		type,
		version: 1,
		displayName,
		category: 'AI',
		group: ['transform'],
		source: 'builtin',
		inputs: declared?.inputs ?? [{ name: 'main', kind: 'main' }],
		outputs: declared?.outputs ?? [{ name: 'main', kind: 'main' }],
		parameters,
		sharedSettings: [],
		...extra
	};
}

// The two stores as the server declares them: the native store has no Mode
// default and defaults Operation to insert; PGVector defaults Mode to insert.
const nativeStore = definitionOf('kilasflow.vectorStore', 'Vector Store', [
	modeProperty(),
	{ key: 'operation', label: 'Operation', kind: 'options', required: true, default: 'insert', options: [{ label: 'Insert documents', value: 'insert' }] },
	{ key: 'collection', label: 'Collection', kind: 'string', required: true }
]);
const pgvector = definitionOf('kilasflow.vectorStorePGVector', 'Postgres PGVector Store', [
	modeProperty(MODE_OPTIONS, 'insert'),
	{ key: 'tableName', label: 'Table name', kind: 'string', required: true, default: 'documents' }
]);
const agent = definitionOf('kilasflow.agent', 'AI Agent', []);
const vectorStoreTool = definitionOf('kilasflow.vectorStoreTool', 'Vector Store Tool', []);
const embeddings = definitionOf('kilasflow.embeddings', 'Embeddings', [modeProperty([{ label: 'Cluster', value: 'cluster' }])]);
const httpTool = definitionOf('kilasflow.httpTool', 'HTTP Tool', [], { inputs: [], outputs: [{ name: 'tool', kind: TOOL }] });
const chatModel = definitionOf('kilasflow.lmChatOpenAi', 'OpenAI Chat Model', []);

const registry = [nativeStore, pgvector, agent, vectorStoreTool, embeddings, httpTool, chatModel];

/** What the slot "+" asks the catalogue for: BUG-w1jp70's filter. */
const forSlot = (kind: string) => catalogEntries(registry, { acceptsMain: true, providesKind: kind });
const summary = (entries: CatalogEntry[]) => entries.map((entry) => `${entry.type}${entry.variant ? `:${entry.variant.mode}` : ''}`);

describe('catalogEntries for a slot a store fits only in some mode', () => {
	it("offers every store in Retrieve as tool mode under an Agent's Tools slot, beside the plain tools", () => {
		expect(summary(forSlot(TOOL))).toEqual(['kilasflow.httpTool', 'kilasflow.vectorStorePGVector:retrieve-as-tool', 'kilasflow.vectorStore:retrieve-as-tool', 'kilasflow.vectorStoreTool']);
	});

	it("offers every store in Retrieve mode under a Vector Store Tool's Vector Store slot", () => {
		expect(summary(forSlot(VECTOR_STORE))).toEqual(['kilasflow.vectorStorePGVector:retrieve', 'kilasflow.vectorStore:retrieve']);
	});

	it('never offers a store in a mode that does not fit the slot', () => {
		const modes = (kind: string) => forSlot(kind).flatMap((entry) => (entry.variant ? [entry.variant.mode] : []));
		expect(modes(TOOL)).not.toContain('retrieve');
		expect(modes(VECTOR_STORE)).not.toContain('retrieve-as-tool');
		// Insert and Get Many only ever take embeddings and give main: no slot takes them.
		for (const kind of [TOOL, VECTOR_STORE, 'ai_languageModel', 'ai_embedding', 'ai_memory', 'main']) {
			expect(modes(kind)).not.toContain('insert');
			expect(modes(kind)).not.toContain('getMany');
		}
		expect(summary(forSlot('ai_languageModel'))).toEqual(['kilasflow.lmChatOpenAi']);
	});

	it('offers a type that already fits the slot as it is, never also as a variant', () => {
		// Embeddings has a Mode, and its static outputs already carry an embedding.
		expect(summary(forSlot('ai_embedding'))).toEqual(['kilasflow.embeddings']);
	});

	it('carries the parameters that select the mode, and labels the row by its role', () => {
		const [tool] = forSlot(TOOL).filter((entry) => entry.type === pgvector.type);
		const [store] = forSlot(VECTOR_STORE).filter((entry) => entry.type === nativeStore.type);

		expect(tool.variant?.parameters).toEqual({ mode: 'retrieve-as-tool' });
		expect(store.variant?.parameters).toEqual({ mode: 'retrieve' });
		expect(entryLabel(tool)).toBe('Postgres PGVector Store (as tool)');
		expect(entryLabel(store)).toBe('Vector Store (retrieve)');
		// The type's own name is what the new node is named after.
		expect(tool.displayName).toBe('Postgres PGVector Store');
	});

	it('names the role by the slot it fits, however the mode is spelled', () => {
		// retrieveAsTool and a padded value are spellings Go reads as retrieve-as-tool.
		for (const value of ['retrieveAsTool', ' retrieve-as-tool ', 'RETRIEVE_AS_TOOL']) {
			const custom = definitionOf('kilasflow.vectorStore', 'Test Store', [modeProperty([{ label: 'Retrieve Fast', value }])]);
			expect(modeVariants(custom, TOOL).map(entryLabel)).toEqual(['Test Store (as tool)']);
		}
		const store = definitionOf('kilasflow.vectorStore', 'Test Store', [modeProperty([{ label: 'R', value: 'Retrieve' }])]);
		expect(modeVariants(store, VECTOR_STORE).map(entryLabel)).toEqual(['Test Store (retrieve)']);
	});

	it('names a role with no message of its own by the mode option', () => {
		expect(roleLabel('Test Store', 'ai_memory', 'Remember')).toBe('Test Store (Remember)');
	});

	it('offers one entry per port shape, however many option values resolve to it', () => {
		const aliases = definitionOf('kilasflow.vectorStore', 'Test Store', [
			modeProperty([
				{ label: 'As tool', value: 'retrieve-as-tool' },
				{ label: 'As tool (n8n spelling)', value: 'retrieveAsTool' },
				{ label: 'Retrieve', value: 'retrieve' }
			])
		]);
		expect(modeVariants(aliases, TOOL).map((entry) => entry.variant?.mode)).toEqual(['retrieve-as-tool']);
	});

	it('offers nothing for a type with no Mode, or whose Mode is not an options list', () => {
		expect(modeVariants(definitionOf('test.plain', 'Plain', []), TOOL)).toEqual([]);
		// A Mode on a type whose ports do not follow it: every mode resolves the static ports.
		expect(modeVariants(definitionOf('test.plain', 'Plain', [modeProperty()]), TOOL)).toEqual([]);
		expect(modeVariants(definitionOf('kilasflow.vectorStore', 'Free text mode', [{ key: 'mode', label: 'Mode', kind: 'string', required: false }]), TOOL)).toEqual([]);
	});

	it('offers no variant of a store this deployment cannot run', () => {
		const entries = catalogEntries([{ ...nativeStore, unavailable: 'no vector driver' }, pgvector], { acceptsMain: true, providesKind: TOOL });
		expect(summary(entries)).toEqual(['kilasflow.vectorStorePGVector:retrieve-as-tool']);
	});

	it('offers the latest version of a store in its mode', () => {
		const older = { ...pgvector, version: 1, displayName: 'Old PGVector' };
		const newer = { ...pgvector, version: 2 };
		const entries = catalogEntries([newer, older], { acceptsMain: true, providesKind: TOOL });
		expect(entries.map((entry) => [entry.version, entryLabel(entry)])).toEqual([[2, 'Postgres PGVector Store (as tool)']]);
	});
});

describe('catalogEntries without a slot', () => {
	it('lists each store once, plainly, in the general picker and after a main output', () => {
		for (const filter of [{}, { acceptsMain: true }]) {
			const stores = catalogEntries(registry, filter).filter((entry) => entry.type === nativeStore.type || entry.type === pgvector.type);
			expect(summary(stores)).toEqual(['kilasflow.vectorStorePGVector', 'kilasflow.vectorStore']);
			expect(stores.every((entry) => entry.variant === undefined)).toBe(true);
		}
	});

	it('offers no variants for an input-side filter, which the picker never asks for', () => {
		expect(catalogEntries(registry, { acceptsKind: 'ai_embedding' }).every((entry) => !entry.variant)).toBe(true);
	});
});

describe('searching and listing variants', () => {
	it('finds a store by its role as well as its name', () => {
		const entries = forSlot(TOOL);
		expect(summary(searchCatalog(entries, 'as tool'))).toEqual(['kilasflow.vectorStorePGVector:retrieve-as-tool', 'kilasflow.vectorStore:retrieve-as-tool']);
		expect(summary(searchCatalog(entries, 'pgvector'))).toEqual(['kilasflow.vectorStorePGVector:retrieve-as-tool']);
		// The label matched, so no alias is printed beside it.
		expect(matchedAlias(entries.find((entry) => entry.variant)!, 'tool')).toBeNull();
	});

	it('gives a variant row an id of its own and leaves a plain row the id it had', () => {
		const [tool] = forSlot(TOOL).filter((entry) => entry.type === pgvector.type);
		expect(pickerRowID(tool)).toBe('node-option-kilasflow.vectorStorePGVector@1~retrieve-as-tool');
		expect(pickerRowID(pgvector)).toBe('node-option-kilasflow.vectorStorePGVector@1');

		// The same type in two roles is two distinct rows, so the keyed list never aborts.
		const both = [...modeVariants(pgvector, TOOL), ...modeVariants(pgvector, VECTOR_STORE)];
		const ids = buildPickerRows(both).flat.map((row) => row.id);
		expect(new Set(ids).size).toBe(2);
	});

	it('keeps a variant id a valid element id whatever the mode value holds', () => {
		const padded = modeVariants(definitionOf('kilasflow.vectorStore', 'Padded', [modeProperty([{ label: 'As tool', value: ' retrieve-as-tool ' }])]), TOOL);
		expect(padded).toHaveLength(1);
		expect(pickerRowID(padded[0])).toBe('node-option-kilasflow.vectorStore@1~%20retrieve-as-tool%20');
		expect(pickerRowID(padded[0])).not.toMatch(/\s/);
	});
});

describe('creating a node from a variant', () => {
	const consumer = (definition: Definition, id: string): Node => ({ id, name: definition.displayName, type: definition.type, typeVersion: 1, position: { x: 0, y: 0 } }) as Node;

	function pick(entry: CatalogEntry, slotOwner: Node, slot: string, kind: string) {
		const node = withVariant(createWorkflowNode(entry, { x: 0, y: 200 }, () => 'store'), entry);
		const ports = resolvedPorts(node, entry);
		const nodes = [slotOwner, node];
		const connection = connectionForPickedNode({ id: node.id, ports }, { nodeID: slotOwner.id, port: slot }, kind, nodes, registry, [], () => 'wire');
		return { node, ports, nodes, connection };
	}

	it('creates the node already in its mode, keeps its other defaults, and wires it into the Tools slot', () => {
		const [entry] = forSlot(TOOL).filter((candidate) => candidate.type === pgvector.type);
		const { node, ports, connection } = pick(entry, consumer(agent, 'agent'), 'tools', TOOL);

		expect(node.name).toBe('Postgres PGVector Store');
		expect(node.parameters).toEqual({ mode: 'retrieve-as-tool', tableName: 'documents' });
		// Its embedding input is drawn as the mode resolves it.
		expect(ports).toEqual({ inputs: [{ name: 'embedding', kind: 'ai_embedding' }], outputs: [{ name: 'tool', kind: TOOL }] });
		expect(connection).toEqual({ id: 'wire', kind: TOOL, source: { nodeId: 'store', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } });
	});

	it("wires a Retrieve store into a Vector Store Tool's slot, with the required embedding input", () => {
		const [entry] = forSlot(VECTOR_STORE).filter((candidate) => candidate.type === nativeStore.type);
		const { node, ports, connection } = pick(entry, consumer(vectorStoreTool, 'vst'), 'vectorStore', VECTOR_STORE);

		// Operation keeps its default; Mode decides the ports.
		expect(node.parameters).toEqual({ mode: 'retrieve', operation: 'insert' });
		expect(ports.inputs).toEqual([{ name: 'embedding', kind: 'ai_embedding', required: true, maxConnections: 1 }]);
		expect(connection?.source).toEqual({ nodeId: 'store', port: 'vectorStore' });
	});

	it('the wire goes stale, and is found, when the mode is changed afterwards', () => {
		const [entry] = forSlot(TOOL).filter((candidate) => candidate.type === pgvector.type);
		const { nodes, connection } = pick(entry, consumer(agent, 'agent'), 'tools', TOOL);
		const document = { nodes, connections: [connection!] } as unknown as Document;

		expect(staleConnections(document, 'store', registry)).toEqual([]);
		const changed = {
			...document,
			nodes: nodes.map((node) => (node.id === 'store' ? { ...node, parameters: { ...node.parameters, mode: 'insert' } } : node))
		};
		expect(staleConnections(changed, 'store', registry)).toEqual([connection]);
	});

	it('gives every node its own copy of the parameters', () => {
		const [entry] = forSlot(TOOL).filter((candidate) => candidate.type === pgvector.type);
		const first = withVariant(createWorkflowNode(entry, { x: 0, y: 0 }, () => 'a'), entry);
		(first.parameters as Record<string, unknown>).mode = 'insert';
		const second = withVariant(createWorkflowNode(entry, { x: 0, y: 0 }, () => 'b'), entry);

		expect(second.parameters?.['mode']).toBe('retrieve-as-tool');
		expect(entry.variant?.parameters).toEqual({ mode: 'retrieve-as-tool' });
	});

	it('leaves a plain entry exactly as created', () => {
		const node = createWorkflowNode(pgvector, { x: 0, y: 0 }, () => 'plain');
		expect(withVariant(node, pgvector)).toBe(node);
	});
});

// The variants are judged by resolvedPorts, a hand mirror of Go's PortsFor.
// ports.golden.test.ts holds that mirror to the server case by case; this
// suite holds the variants themselves to the golden, so a store whose Go ports
// stop fitting a slot cannot keep being offered for it.
describe('variants against the ports Go resolves', () => {
	const slotKinds = [TOOL, VECTOR_STORE];
	const goldenOutputs = (nodeType: string, parameters: Record<string, unknown>) =>
		golden.cases.find((c) => c.nodeType === nodeType && JSON.stringify(c.parameters) === JSON.stringify(parameters))?.outputs;

	// Every type the server says becomes a store or a tool in some mode.
	// A node with one fixed slot output, like the AI Agent Tool, is offered as
	// itself: variants are for the stores, whose output follows their mode.
	const byMode = golden.cases.filter((c) => (golden.definitions[c.nodeType]?.outputs ?? []).every((port) => !slotKinds.includes(port.kind)));
	const storeTypes = [...new Set(byMode.filter((c) => (c.outputs ?? []).some((port) => slotKinds.includes(port.kind))).map((c) => c.nodeType))].sort();

	it('knows every vector store type the server registers', () => {
		expect(storeTypes).toEqual(['kilasflow.vectorStore', 'kilasflow.vectorStorePGVector', 'kilasflow.vectorStorePinecone', 'kilasflow.vectorStoreQdrant', 'kilasflow.vectorStoreSupabase']);
		// And the slots are the kinds the consumers really declare.
		expect(golden.definitions['kilasflow.agent'].inputs?.find((port) => port.name === 'tools')?.kind).toBe(TOOL);
		expect(golden.definitions['kilasflow.vectorStoreTool'].inputs?.find((port) => port.name === 'vectorStore')?.kind).toBe(VECTOR_STORE);
	});

	for (const type of storeTypes) {
		const definition = definitionOf(type, type, [modeProperty()]);

		it(`${type}: its static ports fit neither slot, so only a variant can offer it`, () => {
			for (const kind of slotKinds) expect((definition.outputs ?? []).some((port) => port.kind === kind)).toBe(false);
		});

		for (const [kind, mode] of [
			[TOOL, 'retrieve-as-tool'],
			[VECTOR_STORE, 'retrieve']
		] as const) {
			it(`${type}: offered for ${kind} in ${mode} mode, which Go resolves to an ${kind} output`, () => {
				const variants = modeVariants(definition, kind);
				expect(variants.map((entry) => entry.variant?.mode)).toEqual([mode]);

				const parameters = variants[0].variant!.parameters;
				expect((goldenOutputs(type, parameters) ?? []).some((port) => port.kind === kind)).toBe(true);
				// The created node resolves the same ports Go does for that configuration.
				const node = withVariant(createWorkflowNode(definition, { x: 0, y: 0 }, () => 'n'), variants[0]);
				const goldenCase = golden.cases.find((c) => c.nodeType === type && JSON.stringify(c.parameters) === JSON.stringify(parameters))!;
				expect(resolvedPorts(node, definition)).toEqual({ inputs: goldenCase.inputs ?? [], outputs: goldenCase.outputs ?? [] });
			});
		}

		it(`${type}: every mode value Go knows lands on a slot the picker offers it for, or on none`, () => {
			// Every Mode spelling in the golden (aliases, other cases, padding)
			// offered as an option: a variant is only ever made where Go agrees.
			const spellings = [...new Set(golden.cases.filter((c) => c.nodeType === type && typeof c.parameters?.['mode'] === 'string' && Object.keys(c.parameters!).length === 1).map((c) => c.parameters!['mode'] as string))];
			expect(spellings.length).toBeGreaterThan(4);
			const everything = definitionOf(type, type, [modeProperty(spellings.map((value) => ({ label: value, value })))]);
			for (const kind of slotKinds) {
				const variants = modeVariants(everything, kind);
				expect(variants).toHaveLength(1);
				for (const variant of variants) expect((goldenOutputs(type, variant.variant!.parameters) ?? []).some((port) => port.kind === kind)).toBe(true);
			}
		});
	}
});
