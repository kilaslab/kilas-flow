import { describe, expect, it } from 'vitest';

import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';

import { createWorkflowNode } from './document';
import { REQUIRED_PARAMETER_CODE, isEmpty, missingRequiredParameters, requiredMessage, requiredParameterIssues } from './required-parameters';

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
		property('url', { required: true }),
		// Shown only for POST, so a GET never asks for it.
		property('body', { required: true, displayOptions: { show: [{ key: 'method', values: ['POST'] }] } }),
		property('note', { kind: 'notice', required: true }),
		property('headers', { kind: 'fixedCollection', required: true, default: {} }),
		property('retries', { kind: 'number', required: true, default: 0 }),
		property('follow', { kind: 'boolean', required: true, default: false }),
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

describe('isEmpty', () => {
	it('counts absent, null and blank text as empty', () => {
		for (const value of [undefined, null, '', '   ', '\n\t']) expect(isEmpty(value)).toBe(true);
	});

	it('leaves every other value to the server', () => {
		for (const value of ['x', 0, false, [], {}, { mode: 'expression', value: '' }]) expect(isEmpty(value)).toBe(false);
	});
});

describe('missingRequiredParameters', () => {
	it('flags a new node’s required field that has no default', () => {
		const created = createWorkflowNode(http, { x: 0, y: 0 }, () => 'n1');
		expect(keys(missingRequiredParameters(created, http))).toEqual(['url']);
	});

	it('flags blank text and clears once the field holds a value or an expression', () => {
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: '  ' }), http))).toEqual(['url']);
		expect(missingRequiredParameters(node({ method: 'GET', url: 'https://example.com' }), http)).toEqual([]);
		expect(missingRequiredParameters(node({ method: 'GET', url: { mode: 'expression', value: '{{ $json.url }}' } }), http)).toEqual([]);
	});

	it('asks only for the fields the node’s configuration shows', () => {
		expect(keys(missingRequiredParameters(node({ method: 'GET', url: 'https://example.com' }), http))).toEqual([]);
		expect(keys(missingRequiredParameters(node({ method: 'POST', url: 'https://example.com' }), http))).toEqual(['body']);
		// An expression in the controlling field shows the dependent one.
		expect(keys(missingRequiredParameters(node({ method: { mode: 'expression', value: '{{ "POST" }}' }, url: 'x' }), http))).toEqual(['body']);
	});

	it('leaves a field with a default alone, since the node runs on that default', () => {
		// An imported or API-made node stores only what differs from the
		// defaults, and the compiler accepts it: only url has none.
		expect(keys(missingRequiredParameters(node({ url: 'x' }), http))).toEqual([]);
		expect(keys(missingRequiredParameters(node(undefined), http))).toEqual(['url']);
	});

	it('still asks for a list of values even when it defaults to an empty one', () => {
		const list: Definition = { ...http, type: 'test.list', parameters: [property('fields', { kind: 'fixedCollection', required: true, default: [], typeOptions: { multipleValues: true } })] };
		expect(keys(missingRequiredParameters(node(undefined, { type: 'test.list' }), list))).toEqual(['fields']);
		expect(keys(missingRequiredParameters(node(undefined, { type: 'test.list', parameters: { fields: [] } }), list))).toEqual([]);
	});

	it('never flags notices, collections, numbers or booleans that hold a value', () => {
		const flagged = keys(missingRequiredParameters(node({ method: 'GET', url: 'x', headers: {}, retries: 0, follow: false }), http));
		expect(flagged).toEqual([]);
	});

	it('asks nothing of a disabled node or one with no definition', () => {
		expect(missingRequiredParameters(node({}, { disabled: true }), http)).toEqual([]);
		expect(missingRequiredParameters(node({}), null)).toEqual([]);
		expect(missingRequiredParameters(node({}), undefined)).toEqual([]);
	});
});

describe('requiredParameterIssues', () => {
	const document = (nodes: WorkflowNode[], pinData?: Document['pinData']): Document => ({ id: 'w', schemaVersion: 1, name: 'W', nodes, connections: [], settings: {}, ...(pinData ? { pinData } : {}) });

	it('gives one issue per node, named by the field', () => {
		const issues = requiredParameterIssues(document([node({ method: 'GET' }), node({ method: 'GET', url: 'x' }, { id: 'n2', name: 'Fine' })]), [http]);
		expect(issues).toEqual([{ code: REQUIRED_PARAMETER_CODE, nodeID: 'n1', message: '“URL” is required and empty' }]);
	});

	it('lists every empty field when there are several', () => {
		const [issue] = requiredParameterIssues(document([node({ method: 'POST' })]), [http]);
		expect(issue.message).toBe('2 required fields are empty: URL, BODY');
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

describe('requiredMessage', () => {
	it('names one field, or counts and names several', () => {
		expect(requiredMessage([property('url', { label: 'URL' })])).toBe('“URL” is required and empty');
		expect(requiredMessage([property('a', { label: 'A' }), property('b', { label: 'B' }), property('c', { label: 'C' })])).toBe('3 required fields are empty: A, B, C');
	});
});
