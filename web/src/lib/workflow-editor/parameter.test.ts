import { describe, expect, it } from 'vitest';

import { asExpression, asFixed, choiceAfterMove, expressionFromTyping, expressionTemplate, shownText, flipMode, isExpression, needsMultiline, parameterMode } from './parameter';


describe('parameter mode', () => {
	it('recognizes only a well-formed expression marker', () => {
		expect(isExpression({ mode: 'expression', value: '{{ $json.a }}' })).toBe(true);
		expect(isExpression('{{ $json.a }}')).toBe(false);
		expect(isExpression({ mode: 'fixed', value: 'x' })).toBe(false);
		expect(isExpression({ mode: 'expression' })).toBe(false);
		expect(isExpression(null)).toBe(false);
	});

	it('reports the mode a value is in', () => {
		expect(parameterMode({ mode: 'expression', value: '' })).toBe('expression');
		expect(parameterMode('plain')).toBe('fixed');
		expect(parameterMode(undefined)).toBe('fixed');
	});
});

describe('switching modes', () => {
	it('carries a fixed value into the expression it becomes', () => {
		expect(asExpression('https://api.test')).toEqual({ mode: 'expression', value: 'https://api.test' });
		expect(asExpression(42)).toEqual({ mode: 'expression', value: '42' });
		expect(asExpression(undefined)).toEqual({ mode: 'expression', value: '' });
	});

	it('carries the template back out when switching to fixed', () => {
		expect(asFixed({ mode: 'expression', value: 'literal text' })).toBe('literal text');
		// Switching back must not leave the user staring at an expression they
		// can no longer edit as one.
		expect(asFixed({ mode: 'expression', value: '{{ $json.a }}' })).toBe('{{ $json.a }}');
		expect(asFixed('already fixed')).toBe('already fixed');
	});

	it('reads the template out of a marker', () => {
		expect(expressionTemplate({ mode: 'expression', value: '{{ $json.a }}' })).toBe('{{ $json.a }}');
		expect(expressionTemplate('plain')).toBe('');
	});
});

describe('needsMultiline', () => {
	it('upgrades a plain fixed string carrying a newline, whatever the definition asks', () => {
		expect(needsMultiline('## Title\n\nLine two')).toBe(true);
		expect(needsMultiline('single line')).toBe(false);
	});

	it('honours the definition rows request even for a single-line value', () => {
		expect(needsMultiline('single line', 3)).toBe(true);
		expect(needsMultiline('single line', 1)).toBe(false);
		expect(needsMultiline('single line')).toBe(false);
	});

	it('never upgrades non-strings: structured values render through their own controls', () => {
		expect(needsMultiline({ mode: 'expression', value: 'a\nb' })).toBe(false);
		expect(needsMultiline(undefined)).toBe(false);
	});
});

describe('typing into a fixed field', () => {
	it('opens an expression with the caret inside when {{ is typed', () => {
		expect(expressionFromTyping('', '{{')).toEqual({ value: { mode: 'expression', value: '{{  }}' }, caret: 3 });
		// Typed after text that was already there, the text is kept.
		expect(expressionFromTyping('https://api.test/', 'https://api.test/{{')).toEqual({
			value: { mode: 'expression', value: 'https://api.test/{{  }}' },
			caret: 20
		});
	});

	it('closes the braces only where nothing after the caret closes them', () => {
		// Typed in the middle: the closing braces go right after the caret, the rest follows.
		expect(expressionFromTyping('ab', 'a{{b', 3)).toEqual({ value: { mode: 'expression', value: 'a{{  }}b' }, caret: 4 });
		// The user typed the opening braces in front of a closing pair that is already there.
		expect(expressionFromTyping('a }}', 'a{{ }}', 3)).toEqual({ value: { mode: 'expression', value: 'a{{ }}' }, caret: 3 });
	});

	it('takes a pasted expression as it is', () => {
		expect(expressionFromTyping('', '{{ $json.id }}')).toEqual({ value: { mode: 'expression', value: '{{ $json.id }}' }, caret: 14 });
		expect(expressionFromTyping('id=', 'id={{ $json.id }}')).toEqual({ value: { mode: 'expression', value: 'id={{ $json.id }}' }, caret: 17 });
	});

	it('opens an empty expression on a lone = in an empty field', () => {
		expect(expressionFromTyping('', '=')).toEqual({ value: { mode: 'expression', value: '{{  }}' }, caret: 3 });
	});

	it('drops the = of a pasted n8n-style expression', () => {
		expect(expressionFromTyping('', '={{ $json.name }}')).toEqual({ value: { mode: 'expression', value: '{{ $json.name }}' }, caret: 16 });
		// Pasted over the field's text, as a select-all and paste does.
		expect(expressionFromTyping('https://old', '={{ $json.url }}')).toEqual({ value: { mode: 'expression', value: '{{ $json.url }}' }, caret: 15 });
	});

	it('leaves = alone anywhere but an empty field', () => {
		expect(expressionFromTyping('a', 'a=')).toBeNull();
		expect(expressionFromTyping('x', '=')).toBeNull();
		expect(expressionFromTyping('', '=x')).toBeNull();
	});

	it('keeps plain text fixed', () => {
		expect(expressionFromTyping('', 'h')).toBeNull();
		expect(expressionFromTyping('a {', 'a { b }')).toBeNull();
		expect(expressionFromTyping('', '{')).toBeNull();
	});

	it('keeps a field fixed when it already held braces, so a literal {{ can be kept', () => {
		// After switching back to Fixed, editing the text must not flip it again.
		expect(expressionFromTyping('{{ literal }}', '{{ literal }}!')).toBeNull();
		expect(expressionFromTyping('{{', '{{{')).toBeNull();
	});
});

describe('flipMode', () => {
	it.each([
		['keyValue', { Accept: 'application/json', 'X-Id': { mode: 'expression', value: '{{ $json.id }}' } }],
		['json', { a: [1, 2] }],
		['conditions', { combinator: 'and', conditions: [{ leftValue: 'a' }] }],
		['assignmentCollection', { assignments: [{ id: 'a', name: 'x', type: 'string', value: 'y' }] }],
		['number', 12],
		['string', 'plain text']
	])('gives a %s back as it was after a trip to Expression', (kind, value) => {
		const expression = flipMode(kind, value) as { value: string };
		expect(isExpression(expression)).toBe(true);
		expect(expression.value).not.toContain('[object Object]');
		expect(flipMode(kind, expression)).toEqual(value);
	});

	it('leaves a list empty, not full of text, when its expression is no JSON', () => {
		expect(flipMode('keyValue', { mode: 'expression', value: '{{ $json.headers }}' })).toBeUndefined();
		expect(flipMode('string', { mode: 'expression', value: '{{ $json.name }}' })).toBe('{{ $json.name }}');
	});
});

describe('choiceAfterMove', () => {
	const chat = [{ value: 'getChat' }, { value: 'leave' }];
	it('settles on the first of a list that no longer has the choice', () => {
		expect(choiceAfterMove('sendMessage', chat)).toBe('getChat');
	});
	it('leaves a choice the list has, an empty one, an expression, and any choice while there is no list', () => {
		expect(choiceAfterMove('leave', chat)).toBeUndefined();
		expect(choiceAfterMove('', chat)).toBeUndefined();
		expect(choiceAfterMove({ mode: 'expression', value: '{{ $json.op }}' }, chat)).toBeUndefined();
		expect(choiceAfterMove('sendMessage', [])).toBeUndefined();
	});
});

describe('shownText', () => {
	it('reads the ID out of a locator an import kept', () => {
		expect(shownText({ __rl: true, mode: 'list', value: 'folder-1', cachedResultName: 'Invoices' })).toBe('folder-1');
		expect(shownText({ __rl: true, mode: 'id', value: { mode: 'expression', value: '{{ $json.id }}' } })).toBe('{{ $json.id }}');
		expect(shownText({ __rl: true, mode: 'list' })).toBe('');
	});
	it('leaves every other value as it was shown', () => {
		expect([shownText('a'), shownText(3), shownText(undefined), shownText(null)]).toEqual(['a', '3', '', '']);
	});
});
