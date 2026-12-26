import { describe, expect, it } from 'vitest';

import {
	referencedNodeNames,
	setExpressionGrammar,
	unknownExpressionRoot,
	unknownNodeReference,
	validateExpressionShape
} from './expression-grammar';

describe('unknownExpressionRoot', () => {
	it('says nothing until the server grammar has loaded', () => {
		setExpressionGrammar(undefined);
		expect(unknownExpressionRoot('{{ $whatever.x }}')).toBe(null);
	});

	it('flags a root the server did not list', () => {
		setExpressionGrammar({ roots: ['$json', '$input', '$('], functions: [] });
		expect(unknownExpressionRoot('{{ $json.a }}')).toBe(null);
		expect(unknownExpressionRoot("{{ $('Node').item }}")).toBe(null);
		expect(unknownExpressionRoot('{{ $vars.k }}')).toBe('$vars');
	});
});

describe('validateExpressionShape', () => {
	it('flags unbalanced braces before anything else', () => {
		setExpressionGrammar({ roots: ['$json'], functions: ['$json'] });
		expect(validateExpressionShape('{{ $json.a ')).toContain('Unbalanced');
	});

	it('flags an unknown root using the served list', () => {
		setExpressionGrammar({ roots: ['$json'], functions: [] });
		expect(validateExpressionShape('{{ $foo.a }}')).toContain('$foo');
	});

	it('flags an unknown method and an unknown free call', () => {
		setExpressionGrammar({ roots: ['$json'], functions: ['toUpperCase'] });
		// A method the served list does not carry: the real list is the engine's
		// own allowlist, so this checks the rule rather than a hardcoded surface.
		expect(validateExpressionShape("{{ $json.a.toFormat('x') }}")).toContain('toFormat()');
		// Node-style free call the engine does not carry.
		expect(validateExpressionShape("{{ require('fs') }}")).toContain("require()");
	});

	it('names a syntax error after unbalanced braces and before an unknown root or function', () => {
		setExpressionGrammar({ roots: ['$json'], functions: [] });
		expect(validateExpressionShape('{{ $json.a + }} {{')).toContain('Unbalanced');
		expect(validateExpressionShape('{{ $foo.a ) }}')).toBe('Syntax error at “)”. The server will reject this expression.');
		expect(validateExpressionShape("{{ require('fs') + }}")).toBe('The expression ends before it is complete. The server will reject this expression.');
		expect(validateExpressionShape('{{ $foo.a + 1 }}')).toContain('$foo');
	});

	it('accepts a carried method and a plain field access', () => {
		setExpressionGrammar({ roots: ['$json'], functions: ['toUpperCase'] });
		expect(validateExpressionShape('{{ $json.a.toUpperCase() }}')).toBe(null);
		setExpressionGrammar({ roots: ['$json'], functions: [] });
		expect(validateExpressionShape('{{ $json.a }}')).toBe(null);
	});
});

describe('validateExpressionShape, on what else JavaScript writes', () => {
	const served = { roots: ['$json', '$input', '$items', '$('], functions: ['$if', '$ifEmpty', 'Date', 'RegExp', 'Set', 'map', 'replace', 'getTime', 'toISOString', 'test', 'join', 'entries'] };

	it('reads no function in a string, a regular expression or a comment', () => {
		setExpressionGrammar(served);
		expect(validateExpressionShape('{{ $json.s.replace(/foo(bar)|\\{\\{baz(1)}}/g, "call me(now)") }}')).toBe(null);
		expect(validateExpressionShape("{{ $json.a /* then() */ + `x.y(1) ${$json.b}` // done()\n }}")).toBe(null);
		expect(validateExpressionShape('{{ `${$json.a.hack()}` }}')).toContain('hack()');
	});

	it('knows the functions that begin with a $, new, and names of the expression itself', () => {
		setExpressionGrammar(served);
		expect(validateExpressionShape("{{ $if($json.a, 'yes', 'no') }}")).toBe(null);
		expect(validateExpressionShape('{{ new Date($json.when).getTime() }}')).toBe(null);
		expect(validateExpressionShape('{{ [...new Set($json.tags)].join() }}')).toBe(null);
		expect(validateExpressionShape('{{ (() => { const twice = n => n * 2; if ($json.a) { return (twice(2)); } return 0; })() }}')).toBe(null);
		expect(validateExpressionShape('{{ (() => { const all = x => [x]; return [...all(1), ...typeof ($json.a), ...$json.b.map(function (x) { return x })]; })() }}')).toBe(null);
		expect(validateExpressionShape('{{ [...nope($json.a)] }}')).toContain('nope()');
		expect(validateExpressionShape('{{ new URL($json.u) }}')).toContain('URL()');
		expect(validateExpressionShape('{{ $nope($json.a) }}')).toContain('$nope(');
	});
});

describe('referencedNodeNames', () => {
	it('reads every reference form, in both quote styles', () => {
		expect(referencedNodeNames(`{{ $('Fetch').item.json.id }}`)).toEqual(['Fetch']);
		expect(referencedNodeNames(`{{ $("Fetch").first().json }}`)).toEqual(['Fetch']);
		expect(referencedNodeNames(`{{ $items('Fetch', 1)[0].json }}`)).toEqual(['Fetch']);
		expect(referencedNodeNames(`{{ $node["Fetch"].json.id }}`)).toEqual(['Fetch']);
		expect(referencedNodeNames(`{{ $node[ 'Fetch' ].json.id }}`)).toEqual(['Fetch']);
	});

	it('collects references from every {{ }} part, in order', () => {
		expect(referencedNodeNames(`Hi {{ $('A').item.json.n }} and {{ $node["B"].json.n }}`)).toEqual(['A', 'B']);
	});

	it('ignores text outside the braces, which is sent as written', () => {
		expect(referencedNodeNames(`$('Nope') {{ $json.a }}`)).toEqual([]);
	});

	it('reads an escaped quote inside a name as the quote', () => {
		expect(referencedNodeNames(`{{ $('Ann\\'s list').item.json }}`)).toEqual(["Ann's list"]);
		expect(referencedNodeNames(`{{ $("Say \\"hi\\"").item.json }}`)).toEqual(['Say "hi"']);
	});

	it('leaves a name built at run time alone', () => {
		expect(referencedNodeNames(`{{ $('Row ' + $json.n).item.json }}`)).toEqual([]);
		expect(referencedNodeNames(`{{ $items('Row ' + 1) }}`)).toEqual([]);
	});

	it('decodes escapes the way the evaluator does', () => {
		expect(referencedNodeNames(`{{ $('Caf\\u00e9').item.json }}`)).toEqual(['Café']);
		expect(referencedNodeNames(`{{ $('Caf\\u{e9}').item.json }}`)).toEqual(['Café']);
		expect(referencedNodeNames(`{{ $('Caf\\xe9').item.json }}`)).toEqual(['Café']);
		expect(referencedNodeNames(`{{ $('Tab\\there').item.json }}`)).toEqual(['Tab\there']);
		expect(referencedNodeNames(`{{ $('\\d').item.json }}`)).toEqual(['d']);
	});

	it('leaves a name with a malformed escape to the shape check', () => {
		expect(referencedNodeNames(`{{ $('Bad\\u00').item.json }}`)).toEqual([]);
	});

	it('reads a backtick name, but not one with an interpolation', () => {
		expect(referencedNodeNames('{{ $(`Fetch`).item.json }}')).toEqual(['Fetch']);
		expect(referencedNodeNames('{{ $(`Row ${$json.n}`).item.json }}')).toEqual([]);
	});

	it('treats a $(…) written inside a string as text', () => {
		expect(referencedNodeNames(`{{ "use $('X') here" }}`)).toEqual([]);
		expect(referencedNodeNames("{{ `see $('X')` }}")).toEqual([]);
		expect(referencedNodeNames(`{{ 'a' + $('Real').item.json.b }}`)).toEqual(['Real']);
	});

	it('does not end a part at a }} inside a string or an object', () => {
		expect(referencedNodeNames(`{{ JSON.parse('{"a":{"b":1}}').a && $('After').item.json }}`)).toEqual(['After']);
		expect(referencedNodeNames(`{{ ({ a: { b: 1 }}).a && $('After').item.json }}`)).toEqual(['After']);
	});

	it('needs a $ that starts a name, not one inside another', () => {
		expect(referencedNodeNames(`{{ a$('X') }}`)).toEqual([]);
		expect(referencedNodeNames(`{{ $$('X') }}`)).toEqual([]);
	});

	it('is not fooled by other roots that take a quoted argument', () => {
		expect(referencedNodeNames(`{{ $fromAI('email') }}`)).toEqual([]);
		expect(referencedNodeNames(`{{ $json['Fetch'] }}`)).toEqual([]);
	});
});

describe('unknownNodeReference', () => {
	const names = ['Manual', 'Fetch orders', "Ann's list"];

	it('names the first node the workflow does not have', () => {
		expect(unknownNodeReference(`{{ $('Fetch orders').item.json.id }} {{ $('Nope').item.json.x }}`, names)).toBe('Nope');
	});

	it('accepts names the workflow has, whatever the quotes', () => {
		expect(unknownNodeReference(`{{ $("Fetch orders").item.json.id }}`, names)).toBe(null);
		expect(unknownNodeReference(`{{ $('Ann\\'s list').item.json }}`, names)).toBe(null);
		expect(unknownNodeReference(`{{ $node["Manual"].json }}`, names)).toBe(null);
	});

	it('matches names exactly, so a case or spacing slip is caught', () => {
		expect(unknownNodeReference(`{{ $('fetch orders').item.json.id }}`, names)).toBe('fetch orders');
		expect(unknownNodeReference(`{{ $('Fetch orders ').item.json.id }}`, names)).toBe('Fetch orders ');
	});

	it('says nothing when the workflow’s names are not known', () => {
		expect(unknownNodeReference(`{{ $('Nope').item.json.x }}`, [])).toBe(null);
	});

	it('says nothing for a template with no node reference', () => {
		expect(unknownNodeReference(`{{ $json.a }}`, names)).toBe(null);
	});
});

describe('referencedNodeNames after a spread', () => {
	it('reads a node read that a spread starts', () => {
		expect(referencedNodeNames(`{{ Math.max(...$('A').all().map(i => i.json.n)) }}`)).toEqual(['A']);
		expect(referencedNodeNames(`{{ [...$items('A')] }}`)).toEqual(['A']);
		expect(referencedNodeNames(`{{ concat(...$node['A'].json) }}`)).toEqual(['A']);
		expect(referencedNodeNames(`{{ f(... $node.A.json) }}`)).toEqual(['A']);
	});

	it('still reads a member named $ as a member', () => {
		expect(referencedNodeNames(`{{ $json.x.$('A') }}`)).toEqual([]);
		expect(referencedNodeNames(`{{ $json.x?.$('A') }}`)).toEqual([]);
		expect(referencedNodeNames(`{{ a$('A') }}`)).toEqual([]);
	});
});
