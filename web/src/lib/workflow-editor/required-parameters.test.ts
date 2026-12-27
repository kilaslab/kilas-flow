import { describe, expect, it } from 'vitest';

import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';

import fixture from '../../../../internal/property/testdata/required.json';
import { setLocale } from '#lib/i18n/locale.svelte.js';
import { createWorkflowNode } from './document';
import {
	REQUIRED_PARAMETER_CODE,
	SERVER_REQUIRED_CODE,
	mergeRequiredIssues,
	missingRequiredParameters,
	missingRequiredProperties,
	requiredParameterIssues,
	requiredValueMissing,
	restatedReason
} from './required-parameters';
import type { CanvasValidationIssue } from './validation';

type ValueCase = { name: string; property: Pick<PropertyDefinition, 'kind' | 'typeOptions'>; value?: unknown; missing: boolean };
type NodeCase = { name: string; properties: PropertyDefinition[]; parameters: Record<string, unknown>; typeVersion?: string; missing: string[] };

/**
 * The other half of the anti-drift mechanism: internal/property/required.go
 * and the node registry read this same file, so the badge here and the
 * compiler's refusal name the same fields.
 */
describe('the required-field rule, against the shared fixture', () => {
	const { values, nodes } = fixture as unknown as { values: ValueCase[]; nodes: NodeCase[] };

	it('has cases to run', () => {
		expect(values.length).toBeGreaterThan(0);
		expect(nodes.length).toBeGreaterThan(0);
	});

	for (const testCase of values) {
		it(`value: ${testCase.name}`, () => {
			// No `value` key is the parameter left out of the node.
			expect(requiredValueMissing(testCase.property, 'value' in testCase ? testCase.value : undefined)).toBe(testCase.missing);
		});
	}

	// Every code point, against the fixture's list: JavaScript's trim and Go's
	// TrimSpace disagree on U+0085 and U+FEFF, so both sides use one explicit
	// list, and the Go side checks the same list the same way.
	it('counts exactly the fixture’s blank characters as blank text', () => {
		const { blankCharacters } = fixture as unknown as { blankCharacters: string };
		expect(blankCharacters).toContain('\u0085');
		expect(blankCharacters).toContain('\ufeff');
		const wrong: string[] = [];
		for (let code = 0; code <= 0x10ffff; code++) {
			if (code >= 0xd800 && code <= 0xdfff) continue;
			const character = String.fromCodePoint(code);
			if (requiredValueMissing({ kind: 'string' }, character) !== blankCharacters.includes(character)) wrong.push(code.toString(16));
		}
		expect(wrong).toEqual([]);
	});

	for (const testCase of nodes) {
		it(`node: ${testCase.name}`, () => {
			const missing = missingRequiredProperties(testCase.properties, testCase.parameters, testCase.typeVersion ?? '');
			expect(missing.map((property) => property.key)).toEqual(testCase.missing);
		});
	}
});

const property = (key: string, extra: Partial<PropertyDefinition> = {}): PropertyDefinition => ({ key, label: key.toUpperCase(), kind: 'string', required: false, ...extra });

const http: Definition = {
	type: 'test.http',
	version: 2,
	displayName: 'HTTP',
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [
		property('method', { kind: 'options', required: true, default: 'GET', options: [{ label: 'GET', value: 'GET' }, { label: 'POST', value: 'POST' }] }),
		property('url', { label: 'URL', required: true }),
		// Shown only for POST, so a GET never asks for it.
		property('body', { label: 'Body', required: true, displayOptions: { show: [{ key: 'method', values: ['POST'] }] } }),
		property('note', { kind: 'notice', required: true }),
		property('headers', { kind: 'fixedCollection', required: true, default: {} }),
		property('retries', { kind: 'number', required: true, default: 0 }),
		property('follow', { kind: 'boolean', required: true, default: false }),
		property('documentId', { label: 'Document', kind: 'resourceLocator', required: true, displayOptions: { show: [{ key: 'method', values: ['POST'] }] } }),
		property('optional')
	],
	sharedSettings: []
};

// What a node added from the picker stores besides method and url: the
// defaults of the required fields that have one.
const stored = { headers: {}, retries: 0, follow: false };

const node = (parameters: Record<string, unknown> | undefined, extra: Partial<WorkflowNode> = {}): WorkflowNode => ({
	id: 'n1',
	name: 'Call API',
	type: 'test.http',
	typeVersion: 2,
	position: { x: 0, y: 0 },
	...(parameters ? { parameters: { ...stored, ...parameters } } : {}),
	...extra
});

const keys = (properties: PropertyDefinition[]) => properties.map((entry) => entry.key);

describe('missingRequiredParameters', () => {
	it('flags a new node’s required field that has no default', () => {
		const created = createWorkflowNode(http, { x: 0, y: 0 }, () => 'n1');
		expect(keys(missingRequiredParameters(created, http))).toEqual(['url']);
	});

	it('flags blank text and clears once the field holds a value or an expression', () => {
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: '  ' }), http))).toEqual(['url']);
		expect(missingRequiredParameters(node({ method: 'GET', url: 'https://example.com' }), http)).toEqual([]);
		expect(missingRequiredParameters(node({ method: 'GET', url: { mode: 'expression', value: '{{ $json.url }}' } }), http)).toEqual([]);
		// An expression field with nothing typed yet is still empty.
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: { mode: 'expression', value: '' } }), http))).toEqual(['url']);
	});

	it('asks only for the fields the node’s configuration shows', () => {
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: 'x' }), http))).toEqual([]);
		expect(keys(missingRequiredParameters(node({ method: 'POST', url: 'x' }), http))).toEqual(['body', 'documentId']);
		// An expression in the controlling field shows the dependent ones.
		expect(keys(missingRequiredParameters(node({ method: { mode: 'expression', value: '{{ "POST" }}' }, url: 'x' }), http))).toEqual(['body', 'documentId']);
	});

	it('asks for a locator until something is chosen in it', () => {
		const locator = (value: unknown) => ({ __rl: true, mode: 'list', value });
		expect(keys(missingRequiredParameters(node({ method: 'POST', url: 'x', body: 'b', documentId: locator('') }), http))).toEqual(['documentId']);
		expect(keys(missingRequiredParameters(node({ method: 'POST', url: 'x', body: 'b', documentId: locator('doc_1') }), http))).toEqual([]);
	});

	it('leaves a field with a default alone, since the node runs on that default', () => {
		// An imported or API-made node stores only what differs from the
		// defaults, and the compiler accepts it: only url has none.
		expect(keys(missingRequiredParameters(node({ url: 'x' }), http))).toEqual([]);
		expect(keys(missingRequiredParameters(node(undefined), http))).toEqual(['url']);
	});

	it('asks for a list of values until it has an entry, even with an element default', () => {
		const list: Definition = { ...http, type: 'test.list', parameters: [property('fields', { kind: 'fixedCollection', required: true, default: {}, typeOptions: { multipleValues: true } })] };
		const listNode = (parameters?: Record<string, unknown>) => ({ ...node(undefined, { type: 'test.list' }), ...(parameters ? { parameters } : {}) });
		expect(keys(missingRequiredParameters(listNode(), list))).toEqual(['fields']);
		expect(keys(missingRequiredParameters(listNode({ fields: { values: [] } }), list))).toEqual(['fields']);
		expect(missingRequiredParameters(listNode({ fields: { values: [{ name: 'a' }] } }), list)).toEqual([]);
	});

	it('never flags notices, collections, zero or false', () => {
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: 'x', headers: {}, retries: 0, follow: false }), http))).toEqual([]);
	});

	it('does not look inside a collection’s entries, as the compiler does not', () => {
		const nested: Definition = {
			...http,
			type: 'test.nested',
			parameters: [
				property('rules', {
					kind: 'fixedCollection',
					required: true,
					typeOptions: { multipleValues: true },
					groups: [{ key: 'rule', label: 'Rule', fields: [property('field', { required: true })] }]
				})
			]
		};
		const entryWithBlankField = { ...node(undefined, { type: 'test.nested' }), parameters: { rules: { rule: [{ field: '' }] } } };
		expect(missingRequiredParameters(entryWithBlankField, nested)).toEqual([]);
	});

	it('asks nothing of a disabled node or one with no definition', () => {
		expect(missingRequiredParameters(node({}, { disabled: true }), http)).toEqual([]);
		expect(missingRequiredParameters(node({}), null)).toEqual([]);
		expect(missingRequiredParameters(node({}), undefined)).toEqual([]);
	});
});

const document = (nodes: WorkflowNode[], pinData?: Document['pinData']): Document => ({ id: 'w', schemaVersion: 1, name: 'W', nodes, connections: [], settings: {}, ...(pinData ? { pinData } : {}) });

describe('requiredParameterIssues', () => {
	it('gives one issue per empty field, named by its label', () => {
		const issues = requiredParameterIssues(document([node({ method: 'POST' }), node({ method: 'GET', url: 'x' }, { id: 'n2', name: 'Fine' })]), [http]);
		expect(issues).toEqual([
			{ code: REQUIRED_PARAMETER_CODE, nodeID: 'n1', parameter: 'url', message: 'URL is required' },
			{ code: REQUIRED_PARAMETER_CODE, nodeID: 'n1', parameter: 'body', message: 'Body is required' },
			{ code: REQUIRED_PARAMETER_CODE, nodeID: 'n1', parameter: 'documentId', message: 'Document is required' }
		]);
	});

	it('skips a pinned node, which never runs', () => {
		expect(requiredParameterIssues(document([node({ method: 'GET' })], { 'Call API': [{ json: {} }] }), [http])).toEqual([]);
	});

	it('skips a node whose type the catalogue does not have', () => {
		expect(requiredParameterIssues(document([node({}, { type: 'test.gone' })]), [http])).toEqual([]);
	});

	it('answers again when the node or the catalogue changes, and reuses the answer otherwise', () => {
		const held = node({ method: 'GET' });
		const catalogue = [http];
		expect(requiredParameterIssues(document([held]), catalogue)).toHaveLength(1);
		expect(requiredParameterIssues(document([{ ...held, parameters: { ...held.parameters, url: 'x' } }]), catalogue)).toHaveLength(0);
		const relaxed: Definition = { ...http, parameters: http.parameters!.map((entry) => ({ ...entry, required: false })) };
		expect(requiredParameterIssues(document([held]), [relaxed])).toHaveLength(0);
		expect(requiredParameterIssues(document([held]), catalogue)).toHaveLength(1);
	});
});

describe('mergeRequiredIssues', () => {
	const serverRequired = (parameter: string, nodeID = 'n1'): CanvasValidationIssue => ({
		code: SERVER_REQUIRED_CODE,
		nodeID,
		parameter,
		message: `node "Call API": ${parameter} is required`
	});

	it('reports a field the server and the live check both found once, readably, on the list and on the node', () => {
		const doc = document([node({ method: 'GET' })]);
		const live = requiredParameterIssues(doc, [http]);
		const { list, canvas } = mergeRequiredIssues([serverRequired('url')], live, doc, [http]);
		expect(list).toEqual([{ code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'url', message: 'Call API: URL is required' }]);
		expect(canvas).toEqual(live);
	});

	it('drops a server line for a field filled since, without waiting for the next save', () => {
		const doc = document([node({ method: 'GET', url: 'https://example.com' })]);
		const { list, canvas } = mergeRequiredIssues([serverRequired('url')], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list).toEqual([]);
		expect(canvas).toEqual([]);
	});

	it('lists a field the server reported twice once', () => {
		const doc = document([node({ method: 'GET' })]);
		const { list } = mergeRequiredIssues([serverRequired('url'), serverRequired('url')], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list).toHaveLength(1);
	});

	it('lists an empty field once when the node\'s validator refused it too', () => {
		const doc = document([node({ method: 'GET' })]);
		const invalid = { code: 'config.invalid', nodeID: 'n1', message: 'node "Call API" configuration is invalid: url must be a non-empty string' };
		const other = { code: 'config.invalid', nodeID: 'n1', message: 'node "Call API" configuration is invalid: method is not one of GET, POST' };
		const { list } = mergeRequiredIssues([invalid, other, serverRequired('url')], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list.map((issue) => issue.message)).toEqual([`Call API: ${other.message.split('invalid: ')[1]}`, 'Call API: URL is required']);
	});

	it('does not list a field only the live check found, which the server has not been asked about', () => {
		const doc = document([node({ method: 'GET' })]);
		const { list, canvas } = mergeRequiredIssues([], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list).toEqual([]);
		expect(canvas).toHaveLength(1);
	});

	it('keeps every other server issue, with the node on the canvas named once and in front', () => {
		const doc = document([node({ method: 'GET' })]);
		const live = requiredParameterIssues(doc, [http]);
		const other: CanvasValidationIssue[] = [
			{ code: 'config.invalid', nodeID: 'n1', message: 'node "Call API" configuration is invalid: url must use http or https' },
			{ code: 'config.required', nodeID: 'n1', message: 'node "Call API" requires a httpBasicAuth credential' },
			{ code: 'topology.invalid', connectionID: 'c1', message: 'connection must reference declared ports' },
			// A node the canvas no longer has, and a type the catalogue does not.
			serverRequired('url', 'gone'),
			{ ...serverRequired('url', 'n2') }
		];
		const unknownType = node({}, { id: 'n2', name: 'Unknown', type: 'test.gone' });
		const withUnknown = document([node({ method: 'GET' }), unknownType]);
		const { list, canvas } = mergeRequiredIssues(other, live, withUnknown, [http]);
		const reason = { ...other[0], message: 'url must use http or https' };
		const missing = { ...other[4], message: 'url is required' };
		expect(list).toEqual([{ ...reason, message: `Call API: ${reason.message}` }, ...other.slice(1, 4), { ...missing, message: 'Unknown: url is required' }]);
		expect(canvas).toEqual([...live, reason, ...other.slice(1, 4), missing]);
	});

	it('says a refusal of ours in the reader\'s language, after the name of the node', () => {
		const doc = document([node({ method: 'GET', url: 'x' })]);
		const refused = { code: 'config.invalid', nodeID: 'n1', message: 'node "Call API" configuration is invalid: "Fields to compare" takes the names of fields, not an expression: switch it to Fixed and write No. HP' };
		setLocale('id');
		try {
			expect(mergeRequiredIssues([refused], [], doc, [http]).list.map((issue) => issue.message)).toEqual(['Call API: Isi dengan nama field, bukan expression: ubah ke Fixed lalu tulis No. HP']);
		} finally {
			setLocale('en');
		}
	});

	it('says a missing credential, an empty slot and an unconnected node once each, in words', () => {
		const doc = document([node({ method: 'GET', url: 'x' }), node({ method: 'GET', url: 'x' }, { id: 'n2', name: 'Agent' })]);
		const refused: CanvasValidationIssue[] = [
			{ code: 'config.required', nodeID: 'n1', credential: 'postgres', message: 'node "Call API" requires a postgres credential' },
			{ code: 'config.invalid', nodeID: 'n1', message: 'node "Call API" configuration is invalid: a postgres credential pointing at the database is required' },
			{ code: 'port.required', nodeID: 'n2', message: 'node "Agent" requires a connection on port "Chat Model"' },
			{ code: 'workflow.invalid_topology', nodeID: 'n2', message: 'workflow node "Agent" requires an incoming "main" connection' },
			{ code: 'workflow.invalid_topology', nodeID: 'n2', message: 'workflow node "Agent" is disconnected from the trigger' }
		];
		const gone = { code: 'node.unknown_type', nodeID: 'n1', message: 'node type "x.gone" version 1 is not registered' };
		expect(mergeRequiredIssues([gone, gone], [], doc, [http]).list.map((issue) => issue.message)).toEqual(['Call API: This server does not have this node. Replace it, or install its pack.']);
		// Refused by a run and again by an activation.
		const { list, canvas } = mergeRequiredIssues([...refused, ...refused], [], doc, [http], () => 'PostgreSQL');
		expect(list.map((issue) => issue.message)).toEqual([
			'Call API: Choose a PostgreSQL credential',
			'Agent: Chat Model is still empty. Add one with the + under the node.',
			'Agent: Nothing leads to this node yet. Connect it, or delete it.'
		]);
		expect(canvas).toHaveLength(3);
		const chosen = document([node({ method: 'GET', url: 'x' }, { credentials: { postgres: 'cred' } })]);
		expect(mergeRequiredIssues(refused.slice(0, 1), [], chosen, [http]).list).toEqual([]);
	});

	// Activation compiles without pins, so it refuses a pinned node's empty
	// field that the live check (which follows the manual run) never looks at.
	// Dropping that refusal for want of a live issue left the run refused with
	// nothing listed and no badge.
	it('keeps a refusal for a pinned node, which the live check did not look at, listed readably and on the node', () => {
		const doc = document([node({ method: 'GET' })], { 'Call API': [{ json: {} }] });
		const live = requiredParameterIssues(doc, [http]);
		expect(live).toEqual([]);
		const { list, canvas } = mergeRequiredIssues([serverRequired('url'), serverRequired('url')], live, doc, [http]);
		expect(list).toEqual([{ code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'url', message: 'Call API: URL is required' }]);
		expect(canvas).toEqual([{ code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'url', message: 'URL is required' }]);
	});

	it('keeps a refusal for a pinned node even once the field looks filled, since the live check did not answer for it', () => {
		const doc = document([node({ method: 'GET', url: 'https://example.com' })], { 'Call API': [{ json: {} }] });
		const { list } = mergeRequiredIssues([serverRequired('url')], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list).toHaveLength(1);
	});

	it('keeps a refusal for a disabled node, which the live check does not look at either', () => {
		const doc = document([node({ method: 'GET' }, { disabled: true })]);
		const { list, canvas } = mergeRequiredIssues([serverRequired('url')], requiredParameterIssues(doc, [http]), doc, [http]);
		expect(list).toEqual([{ code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'url', message: 'Call API: URL is required' }]);
		expect(canvas).toHaveLength(1);
	});

	it('keeps a refusal for a field the catalogue does not declare in the server words for it, and one it does not ask for readably', () => {
		const doc = document([node({ method: 'GET', url: 'x' })]);
		const live = requiredParameterIssues(doc, [http]);
		const undeclared = serverRequired('timeout');
		// `retries` is declared with a default, so the live check never asks for it.
		const defaulted = serverRequired('retries');
		const { list, canvas } = mergeRequiredIssues([undeclared, defaulted], live, doc, [http]);
		expect(list).toEqual([{ ...undeclared, message: 'Call API: timeout is required' }, { code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'retries', message: 'Call API: RETRIES is required' }]);
		expect(canvas).toHaveLength(2);
	});

	it('keeps the reason the server gave after the requirement, on the list and on the badge', () => {
		const doc = document([node({ method: 'GET' })]);
		const live = requiredParameterIssues(doc, [http]);
		const withReason = { ...serverRequired('url'), message: 'node "Call API": url is required so the request knows where to go' };
		const { list, canvas } = mergeRequiredIssues([withReason], live, doc, [http]);
		expect(list).toEqual([
			{ code: SERVER_REQUIRED_CODE, nodeID: 'n1', parameter: 'url', message: 'Call API: URL is required so the request knows where to go' }
		]);
		expect(canvas).toEqual([{ ...live[0], message: 'URL is required so the request knows where to go' }]);
		// The live issue the editor keeps is not changed in place.
		expect(live[0].message).toBe('URL is required');
	});

	it('still drops a refusal that carried a reason once the field is filled', () => {
		const doc = document([node({ method: 'GET', url: 'https://example.com' })]);
		const withReason = { ...serverRequired('url'), message: 'node "Call API": url is required so the request knows where to go' };
		expect(mergeRequiredIssues([withReason], requiredParameterIssues(doc, [http]), doc, [http]).list).toEqual([]);
	});
});

describe('restatedReason', () => {
	it.each([
		['the bare requirement', 'node "x": url is required', ''],
		['a reason after a space', 'node "x": url is required so it can be called', ' so it can be called'],
		['a reason after a colon', 'node "x": url is required: give an https address', ': give an https address'],
		['a node name with a quote in it', 'node "say \\"hi\\"": url is required for this', ' for this'],
		['a sentence without the node prefix', 'url is required here', ' here'],
		['another field whose key starts the same', 'node "x": urlBase is required', ''],
		['another sentence altogether', 'node "x": url must use https', '']
	])('%s', (_name, message, reason) => {
		expect(restatedReason(message, 'url')).toBe(reason);
	});
});
