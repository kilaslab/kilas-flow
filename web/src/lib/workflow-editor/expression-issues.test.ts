import { beforeEach, describe, expect, it } from 'vitest';

import type { Definition, Document, Node as WorkflowNode, PropertyDefinition } from '#lib/api/generated/models/index.js';
import { setLocale } from '#lib/i18n/locale.svelte.js';

import { setExpressionGrammar, unterminatedExpression } from './expression-grammar';
import { EXPRESSION_ISSUE_CODE, expressionIssues, expressionProblem } from './expression-issues';

const property = (key: string, label: string, extra: Partial<PropertyDefinition> = {}): PropertyDefinition => ({ key, label, kind: 'string', required: false, ...extra });

const definition = (type: string, parameters: PropertyDefinition[]): Definition => ({
	type,
	version: 1,
	displayName: type,
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters,
	sharedSettings: []
});

const definitions: Definition[] = [
	definition('test.http', [property('url', 'URL'), property('headers', 'Headers', { kind: 'keyValue' }), property('code', 'Code')]),
	definition('test.set', [property('assignments', 'Fields to Set', { kind: 'assignmentCollection' })])
];

const expression = (value: string) => ({ mode: 'expression', value });

const node = (id: string, name: string, type: string, parameters: Record<string, unknown>, extra: Partial<WorkflowNode> = {}): WorkflowNode => ({
	id,
	name,
	type,
	typeVersion: 1,
	position: { x: 0, y: 0 },
	parameters,
	...extra
});

const documentOf = (...nodes: WorkflowNode[]): Document => ({ id: 'wf', schemaVersion: 1, name: 'Flow', nodes, connections: [], settings: {} });

const fetch = node('fetch', 'Fetch orders', 'test.http', { url: 'https://example.com' });

beforeEach(() => setExpressionGrammar({ roots: ['$json', '$input', '$node', '$items', '$('], functions: ['first', 'item'] }));

describe('unterminatedExpression', () => {
	it('reads a template as the server does', () => {
		expect(unterminatedExpression('{{ $json.x')).toBe(true);
		expect(unterminatedExpression('{{ $json.a }} and {{ $json.b')).toBe(true);
		expect(unterminatedExpression(`{{ "}}" + $json.x`)).toBe(true);
		// A }} inside a string or an object does not end the body, so this closes.
		expect(unterminatedExpression(`{{ JSON.parse('{"a":{"b":1}}') }}`)).toBe(false);
		expect(unterminatedExpression('{{ $json.a }} and {{ $json.b }}')).toBe(false);
		expect(unterminatedExpression('no template here }}')).toBe(false);
	});
});

describe('expressionProblem', () => {
	it('names an unclosed template, an unknown root and an unknown node, in that order', () => {
		expect(expressionProblem('{{ $json.x', ['A'])).toContain('Unbalanced');
		expect(expressionProblem('{{ $jsn.x }}', ['A'])).toContain('$jsn');
		expect(expressionProblem(`{{ $('Nope').item.json.x }}`, ['A'])).toContain('No node named "Nope"');
		expect(expressionProblem(`{{ $node["A"].json.x }} {{ $('A').first() }}`, ['A'])).toBe(null);
	});

	it('names a body that is not an expression', () => {
		expect(expressionProblem('{{ $json.path + }}', ['A'])).toBe('The expression ends before it is complete. The server will reject this expression.');
		expect(expressionProblem('{{ $json.a ) }}', ['A'])).toBe('Syntax error at “)”. The server will reject this expression.');
	});

	it('names one problem per expression, the one the server meets first', () => {
		// Unclosed beats a broken body before it: the unclosed part is what fails first on the server.
		expect(expressionProblem('{{ $json.a + }} {{ $json.b', ['A'])).toContain('Unbalanced');
		// A body that does not parse has no root or node name worth naming yet.
		expect(expressionProblem('{{ $jsn.a + }}', ['A'])).toBe('The expression ends before it is complete. The server will reject this expression.');
		expect(expressionProblem(`{{ $('Nope').item.json.x ) }}`, ['A'])).toBe('Syntax error at “)”. The server will reject this expression.');
		// Once it parses, the root and then the name are named.
		expect(expressionProblem('{{ $jsn.a + 1 }}', ['A'])).toContain('$jsn');
		expect(expressionProblem(`{{ $('Nope').item.json.x + 1 }}`, ['A'])).toContain('No node named "Nope"');
	});

	it('leaves to the server what it alone can decide', () => {
		// JavaScript the server's subset refuses, a shape the subset reads and
		// JavaScript does not, and a function name that might sit in a string literal.
		expect(expressionProblem('{{ $json.a = 1 }}', ['A'])).toBe(null);
		expect(expressionProblem('{{ $json.items.0 }}', ['A'])).toBe(null);
		expect(expressionProblem(`{{ "call me()" }}`, ['A'])).toBe(null);
		// A name built at run time is not checked.
		expect(expressionProblem(`{{ $('Row ' + $json.n).item }}`, ['A'])).toBe(null);
	});
});

describe('expressionIssues', () => {
	it('badges a node whose expression names a node the workflow does not have, by its field', () => {
		const reader = node('reader', 'Reader', 'test.http', { url: expression(`https://x/{{ $('Nope').item.json.id }}`) });
		expect(expressionIssues(documentOf(fetch, reader), definitions)).toEqual([
			{ code: EXPRESSION_ISSUE_CODE, nodeID: 'reader', message: expect.stringContaining('“URL”: No node named "Nope"') }
		]);
	});

	it('names a Set row by its name, and an unnamed one by its position', () => {
		const set = node('set', 'Set', 'test.set', {
			assignments: {
				assignments: [
					{ id: 'a', name: 'ok', type: 'string', value: expression(`{{ $('Fetch orders').item.json.id }}`) },
					{ id: 'b', name: 'x', type: 'string', value: expression(`{{ $("Ann's list").item.json.x }}`) }
				]
			}
		});
		const [issue] = expressionIssues(documentOf(fetch, set), definitions);
		expect(issue.message).toContain('“Fields to Set → x”: No node named "Ann\'s list"');

		const unnamed = node('set', 'Set', 'test.set', {
			assignments: { assignments: [{ id: 'a', name: '', type: 'string', value: expression('{{ $json.x') }] }
		});
		expect(expressionIssues(documentOf(unnamed), definitions)[0].message).toContain('“Fields to Set → row 1”');
	});

	it('badges a syntax error once, by its field, and a Set row by its name', () => {
		const reader = node('reader', 'Reader', 'test.http', { url: expression('https://x/{{ $json.path + }}'), headers: { A: expression('{{ [1, 2 }}') } });
		expect(expressionIssues(documentOf(fetch, reader), definitions)).toEqual([
			{ code: EXPRESSION_ISSUE_CODE, nodeID: 'reader', message: '“Headers”: The expression ends before it is complete. The server will reject this expression.' }
		]);
		const set = node('set', 'Set', 'test.set', {
			assignments: { assignments: [{ id: 'a', name: 'total', type: 'number', value: expression('{{ $json.a $json.b }}') }] }
		});
		expect(expressionIssues(documentOf(set), definitions)).toEqual([
			{ code: EXPRESSION_ISSUE_CODE, nodeID: 'set', message: '“Fields to Set → total”: Syntax error at “$json.b”. The server will reject this expression.' }
		]);
	});

	it('words a cached badge again when the locale changes', () => {
		const reader = node('reader', 'Reader', 'test.http', { url: expression('{{ $json.path + }}') });
		const document = documentOf(reader);
		expect(expressionIssues(document, definitions)[0].message).toContain('The server will reject this expression.');
		try {
			expect(setLocale('id')).toBe(true);
			expect(expressionIssues(document, definitions)[0].message).toContain('Server akan menolak expression ini.');
		} finally {
			setLocale('en');
		}
		expect(expressionIssues(document, definitions)[0].message).toContain('The server will reject this expression.');
	});

	it('reads nested collections and key/value rows', () => {
		const reader = node('reader', 'Reader', 'test.http', {
			url: 'https://example.com',
			headers: { Authorization: expression(`Bearer {{ $node["Auth"].json.token }}`) }
		});
		expect(expressionIssues(documentOf(reader), definitions)[0].message).toContain('“Headers”: No node named "Auth"');
	});

	it('reads only expression markers, so fixed text and code are not flagged', () => {
		const reader = node('reader', 'Reader', 'test.http', {
			url: `https://x/{{ $('Nope') }}`,
			code: `return $('Nope').all() // {{ $json.x`
		});
		expect(expressionIssues(documentOf(reader), definitions)).toEqual([]);
	});

	it('skips a disabled node, which never evaluates its parameters', () => {
		const reader = node('reader', 'Reader', 'test.http', { url: expression(`{{ $('Nope').item }}`) }, { disabled: true });
		expect(expressionIssues(documentOf(reader), definitions)).toEqual([]);
	});

	it('follows renames: a reference becomes unknown, then known again', () => {
		const reader = node('reader', 'Reader', 'test.http', { url: expression(`{{ $('Fetch orders').item.json.url }}`) });
		expect(expressionIssues(documentOf(fetch, reader), definitions)).toEqual([]);
		const renamed = { ...fetch, name: 'Fetch all orders' };
		// The same reader object, a different workflow: the cache must not answer.
		expect(expressionIssues(documentOf(renamed, reader), definitions)).toHaveLength(1);
		expect(expressionIssues(documentOf(fetch, reader), definitions)).toEqual([]);
	});

	it('names a field by its key when the definition is not loaded', () => {
		const reader = node('reader', 'Reader', 'test.unknown', { target: expression(`{{ $('Nope').item }}`) });
		expect(expressionIssues(documentOf(reader), definitions)[0].message).toContain('“target”');
	});
});

describe('the $fromAI spellings', () => {
	// The roots GET /api/v1/expression-grammar serves (expression.Roots()):
	// every spelling of $fromAI the evaluator accepts is listed, so an imported
	// workflow's `$fromai(…)` is not badged while the server runs it.
	const servedRoots = ['$json', '$input', '$node', '$env', '$execution', '$workflow', '$itemIndex', '$runIndex', '$vars', '$now', '$today', '$fromAI', '$fromai', '$fromAi', '$items', '$('];

	it('badges none of the spellings n8n accepts, and still badges a misspelling', () => {
		setExpressionGrammar({ roots: servedRoots, functions: [] });
		for (const spelling of ['$fromAI', '$fromai', '$fromAi']) {
			const tool = node('tool', 'Tool', 'test.http', { url: expression(`https://example.com/{{ ${spelling}('city') }}`) });
			expect(expressionIssues(documentOf(tool), definitions)).toEqual([]);
		}
		const typo = node('tool', 'Tool', 'test.http', { url: expression(`{{ $fromAl('city') }}`) });
		expect(expressionIssues(documentOf(typo), definitions)[0].message).toContain('$fromAl');
	});
});
