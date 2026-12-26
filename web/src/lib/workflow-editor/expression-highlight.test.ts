import { describe, expect, it } from 'vitest';

import fixture from '../../../../internal/expression/testdata/syntax.json';
import { COLOURED_LENGTH, expressionPieces, templatePieces } from './expression-highlight';

const show = (template: string) => templatePieces(template).map(({ part, text }) => (part === 'text' ? text : `${part}<${text}>`)).join('');

describe('templatePieces', () => {
	it('tells the braces, the data, functions, strings and numbers from the text around them', () => {
		expect(show('Halo {{ $json.customer.name }}, total {{ $json.total * 1.1 }}')).toBe(
			'Halo brace<{{> data<$json>.data<customer>.data<name> brace<}}>, total brace<{{> data<$json>.data<total> * literal<1.1> brace<}}>'
		);
		expect(show("{{ $json.name.trim() || 'pelanggan' }}")).toBe("brace<{{> data<$json>.data<name>.function<trim>() || string<'pelanggan'> brace<}}>");
		expect(show('{{ $json.paid ? true : null }}')).toBe('brace<{{> data<$json>.data<paid> ? literal<true> : literal<null> brace<}}>');
	});

	it('reads an earlier step as data, not as a function', () => {
		expect(show("{{ $('Orders').item.json.id }}")).toBe("brace<{{> data<$>(string<'Orders'>).data<item>.data<json>.data<id> brace<}}>");
		expect(show("{{ $items('Orders') }}")).toContain('data<$items>');
	});

	it('draws a regular expression as text in quotes, and its braces close nothing', () => {
		expect(show("{{ $json.s.replace(/[}'{]{2}/g, '') }}")).toBe("brace<{{> data<$json>.data<s>.function<replace>(string</[}'{]{2}/g>, string<''>) brace<}}>");
	});

	it('leaves text without braces alone', () => {
		expect(templatePieces('No $json here, "quoted" or not')).toEqual([{ part: 'text', text: 'No $json here, "quoted" or not' }]);
		expect(templatePieces('')).toEqual([]);
	});

	it('ends a part where the server does, not at the first }}', () => {
		expect(show(`{{ JSON.parse('{"a":{"b":1}}').a }} end`)).toBe(`brace<{{> data<JSON>.function<parse>(string<'{"a":{"b":1}}'>).data<a> brace<}}> end`);
	});

	it('keeps the colours of an expression that is still being typed', () => {
		expect(show('Hi {{ $json.na')).toBe('Hi brace<{{> data<$json>.data<na>');
		expect(show("{{ $json.a + 'open")).toContain('data<$json>.data<a>');
		expect(show('{{  }}')).toBe('brace<{{>  brace<}}>');
	});

	it('gives the template back whole, whatever is in it', () => {
		const cases = (fixture as unknown as { cases: { template: string }[] }).cases.map((entry) => entry.template);
		expect(cases.length).toBeGreaterThan(40);
		const templates = [
			...cases,
			'{{',
			'}}',
			'{{{{ $json }}}}',
			'{{ $json.x',
			'a\n\n{{ $json.b }}\n',
			'{{ `a ${$json.b} c` }}',
			'{{ "😀" + $json.名前 }} 😀',
			"{{ 'unclosed }}",
			'{{ // comment }}',
			'\t{{\t$json\t}}\t'
		];
		for (const template of templates) {
			for (let end = 0; end <= template.length; end++) {
				const typed = template.slice(0, end);
				expect(templatePieces(typed).map((piece) => piece.text).join('')).toBe(typed);
			}
		}
	});

	it('draws a very long template in one colour', () => {
		const long = '{{ $json.a }}'.repeat(COLOURED_LENGTH / 10);
		expect(templatePieces(long)).toEqual([{ part: 'text', text: long }]);
	});
});

describe('expressionPieces', () => {
	it('colours a suggestion as it will be in the box', () => {
		expect(expressionPieces('$json.id')).toEqual([
			{ part: 'data', text: '$json' },
			{ part: 'text', text: '.' },
			{ part: 'data', text: 'id' }
		]);
	});
});
