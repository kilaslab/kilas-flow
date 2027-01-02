import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { setExpressionGrammar } from './expression-grammar.js';
import { asMeant, writtenAsText } from './written-as-text.js';

describe('an expression that was written as plain text', () => {
	beforeAll(() => setExpressionGrammar({ roots: ['$json', '$now', '$('], functions: [] }));
	afterAll(() => setExpressionGrammar(undefined));

	it('is one that reads what only an expression knows', () => {
		for (const text of ['{{ $json.tier }}', 'Hi {{ $json.name }}!', "{{ $('Set').item.json.a }}", '={{ $now }}', '{\n"a": "{{ $json.a }}"\n}']) {
			expect(writtenAsText(text), text).toBe(true);
		}
	});

	it('is not another template, other text or a marked expression', () => {
		for (const value of ['Hi {{name}}', '{{ $name }}', '{{ $nowhere }}', '{{ $json5 | quote }}', '$json.tier', '{{ }} $json', '', 3, null, { mode: 'expression', value: '{{ $json.a }}' }]) {
			expect(writtenAsText(value), String(value)).toBe(false);
		}
	});

	it('becomes the expression without the sign of n8n', () => {
		expect(asMeant('={{ $json.a }}')).toEqual({ mode: 'expression', value: '{{ $json.a }}' });
		expect(asMeant('a = {{ $json.a }}')).toEqual({ mode: 'expression', value: 'a = {{ $json.a }}' });
	});
});
