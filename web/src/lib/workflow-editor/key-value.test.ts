import { describe, expect, it } from 'vitest';

import { keyValueObject, keyValueRows, renameKeyValue, repeatedNameValue, shownKeyValue, typedValue } from './key-value';

describe('key/value editor helpers', () => {
	it('keeps the existing value until a field-name edit is committed', () => {
		expect(renameKeyValue({ '': 'ready' }, '', 'status')).toEqual({ status: 'ready' });
	});

	it('drops blank names instead of creating an invalid assignment key', () => {
		expect(renameKeyValue({ status: 'ready' }, 'status', '   ')).toEqual({});
	});
});

describe('a field that may hold one name several times', () => {
	const refresh = { mode: 'expression', value: 'refresh={{ $json.refresh }}' };

	it('shows a list as one row per value and stores the rows as the list again', () => {
		const stored = { 'Set-Cookie': ['session=1', refresh], 'X-Id': '7' };
		const rows = keyValueRows(stored, true);
		expect(rows).toEqual([
			{ name: 'Set-Cookie', value: 'session=1' },
			{ name: 'Set-Cookie', value: refresh },
			{ name: 'X-Id', value: '7' }
		]);
		expect(keyValueObject(rows)).toEqual(stored);
	});

	it('goes back to a plain value when one row is left', () => {
		expect(keyValueObject(keyValueRows({ 'Set-Cookie': ['a', 'b'] }, true).slice(1))).toEqual({ 'Set-Cookie': 'b' });
	});

	it('leaves a list alone where names do not repeat, and one of objects everywhere', () => {
		const entries = { entries: [{ name: 'X-Id', value: '7' }] };
		expect(keyValueRows({ ids: [1, 2] }, false)).toEqual([{ name: 'ids', value: [1, 2] }]);
		expect(keyValueObject(keyValueRows(entries, true))).toEqual(entries);
		expect(keyValueObject(keyValueRows({ ids: [] }, true))).toEqual({ ids: [] });
		expect(keyValueRows({ ids: [1, 2] }, true)).toEqual([{ name: 'ids', value: [1, 2] }]);
	});

	it('reads the entries of an import back after an edit, and no other list', () => {
		// Half typed, the JSON was stored as text; the next keystroke completes it.
		const entries = '[{"name":"X-Id","value":"7"}]';
		expect(repeatedNameValue(entries, JSON.parse(entries))).toEqual([{ name: 'X-Id', value: '7' }]);
		expect(repeatedNameValue('["a","b"]', ['a', 'b'])).toBe('["a","b"]');
		expect(repeatedNameValue('7', 7)).toBe('7');
		expect(repeatedNameValue('[]', [])).toBe('[]');
	});
});

describe('a value typed letter by letter', () => {
	/** What the box shows and what is stored after each key, the box drawn from the stored value as the editor does. */
	function type(text: string) {
		let shown = '';
		let stored: unknown = '';
		for (const key of text) {
			const typed = shown + key;
			stored = typedValue(typed);
			shown = shownKeyValue(typed, stored);
		}
		return { shown, stored };
	}

	it.each([
		['1.05', 1.05],
		['10.05', 10.05],
		['-0.5', -0.5],
		['1.0', 1],
		['007', '007'],
		['true', true],
		['null', null],
		['{"a": 1, "b": 2}', { a: 1, b: 2 }]
	])('%s stays what was typed', (text, stored) => {
		expect(type(text)).toEqual({ shown: text, stored });
	});

	it('keeps an ID too long for a number as text, digit for digit', () => {
		expect(type('1234567890123456789')).toEqual({ shown: '1234567890123456789', stored: '1234567890123456789' });
	});

	it('keeps a number that is sent as text as it was typed', () => {
		expect(['1.10', '1.0', '1e5', '1.05', '7', '5 ', 'true', '007'].map((text) => typedValue(text, true))).toEqual(['1.10', '1.0', '1e5', 1.05, 7, 5, true, '007']);
	});

	it('shows what is stored once that is something else', () => {
		expect(shownKeyValue('1.0', 2)).toBe('2');
		expect(shownKeyValue(undefined, { a: 1 })).toBe('{"a":1}');
		expect(shownKeyValue('x', 'y')).toBe('y');
	});
});
