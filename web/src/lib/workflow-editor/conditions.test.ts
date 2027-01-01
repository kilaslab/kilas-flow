import { describe, expect, it } from 'vitest';

import {
	moveCondition,
	newCondition,
	operandFromTyping,
	operandText,
	OPERATIONS_BY_TYPE,
	operationsFor,
	operatorForType,
	readConditions,
	readFilterValue,
	removeCondition,
	toggleOperand,
	updateCondition,
	writeFilterValue,
	type Condition
} from './conditions';

const rows: Condition[] = [
	{ leftValue: 'a', operator: { type: 'string', operation: 'equals' }, rightValue: '1' },
	{ leftValue: 'b', operator: { type: 'string', operation: 'notEquals' }, rightValue: '2' },
	{ leftValue: 'c', operator: { type: 'string', operation: 'exists' } }
];

describe('readConditions', () => {
	it('reads every row in order', () => {
		expect(readConditions(rows).map((row) => row.leftValue)).toEqual(['a', 'b', 'c']);
	});

	it('reads an n8n filter object without losing the conditions', () => {
		const filter = {
			combinator: 'or',
			conditions: [{ leftValue: '{{ $json.greeting }}', operator: { type: 'string', operation: 'contains' }, rightValue: 'Hello' }],
			options: { caseSensitive: true }
		};
		const read = readFilterValue(filter);
		expect(read.combinator).toBe('or');
		expect(read.conditions).toHaveLength(1);
		expect(read.conditions[0].leftValue).toBe('{{ $json.greeting }}');
		expect(read.conditions[0].operator.operation).toBe('contains');
		// Round-trips: the panel must never overwrite a value it can parse.
		expect(writeFilterValue(read).conditions).toHaveLength(1);
	});

	it('opens a legacy flat array without losing it', () => {
		const legacy = [{ field: 'a', operator: 'equals', value: '1' }];
		expect(readConditions(legacy)[0].leftValue).toBe('a');
	});

	it('drops the value of an operator that takes none', () => {
		expect(readConditions([{ leftValue: 'a', operator: { type: 'string', operation: 'exists' }, rightValue: 'stale' }])[0]).toEqual({
			leftValue: 'a',
			operator: { type: 'string', operation: 'exists' }
		});
	});

	it.each([[undefined], [null], ['nonsense'], [{}]])('reads %o as no rows', (value) => {
		expect(readConditions(value)).toEqual([]);
	});

	it('keeps n8n-v2 numeric comparisons through a read+write cycle', () => {
		// BUG-a1648n: gt/gte/lt/lte were absent from KNOWN_OPERATIONS, so an
		// imported numeric comparison was coerced to equals on read and the
		// next save silently rewrote the comparison.
		const filter = {
			combinator: 'and',
			conditions: [
				{ leftValue: '{{ $json.count }}', operator: { type: 'number', operation: 'gt' }, rightValue: 5 },
				{ leftValue: '{{ $json.count }}', operator: { type: 'number', operation: 'gte' }, rightValue: 5 },
				{ leftValue: '{{ $json.count }}', operator: { type: 'number', operation: 'lt' }, rightValue: 5 },
				{ leftValue: '{{ $json.count }}', operator: { type: 'number', operation: 'lte' }, rightValue: 5 }
			],
			options: { caseSensitive: true }
		};
		const read = readFilterValue(filter);
		expect(read.conditions.map((row) => row.operator.operation)).toEqual(['gt', 'gte', 'lt', 'lte']);
		const written = writeFilterValue(read).conditions as { operator: { operation: string } }[];
		expect(written.map((row) => row.operator.operation)).toEqual(['gt', 'gte', 'lt', 'lte']);
	});

	it('folds the legacy larger/smaller spellings to the canonical vocabulary', () => {
		const read = readFilterValue({
			combinator: 'and',
			conditions: [
				{ leftValue: 'a', operator: { type: 'number', operation: 'larger' }, rightValue: 1 },
				{ leftValue: 'b', operator: { type: 'number', operation: 'largerEqual' }, rightValue: 2 },
				{ leftValue: 'c', operator: { type: 'number', operation: 'smaller' }, rightValue: 3 },
				{ leftValue: 'd', operator: { type: 'number', operation: 'smallerEqual' }, rightValue: 4 }
			],
			options: {}
		});
		expect(read.conditions.map((row) => row.operator.operation)).toEqual(['gt', 'gte', 'lt', 'lte']);
	});

	it('defaults an unrecognised operator rather than storing it', () => {
		expect(readConditions([{ leftValue: 'a', operator: { type: 'string', operation: 'sortOf' } }])[0].operator.operation).toBe('equals');
	});
});
describe('updateCondition', () => {
	it('edits one row and leaves the rest', () => {
		const next = updateCondition(rows, 1, { leftValue: 'renamed' });
		expect(next.map((row) => row.leftValue)).toEqual(['a', 'renamed', 'c']);
	});

	// A rule that becomes "exists" must not keep a value nothing reads: the
	// next person to open it would have to wonder whether it still applies.
	it('drops the value when the operator stops taking one', () => {
		expect(updateCondition(rows, 0, { operator: { type: 'string', operation: 'notExists' } })[0]).toEqual({
			leftValue: 'a',
			operator: { type: 'string', operation: 'notExists' }
		});
	});
});

describe('moveCondition', () => {
	it('moves a row and keeps the others in order', () => {
		expect(moveCondition(rows, 2, -1).map((row) => row.leftValue)).toEqual(['a', 'c', 'b']);
		expect(moveCondition(rows, 0, 1).map((row) => row.leftValue)).toEqual(['b', 'a', 'c']);
	});

	// Clamped rather than wrapped: wrapping would send the last row to the top
	// on a click meant to nudge it down.
	it('does nothing at either end', () => {
		expect(moveCondition(rows, 0, -1)).toEqual(rows);
		expect(moveCondition(rows, 2, 1)).toEqual(rows);
	});
});

describe('removeCondition', () => {
	it('removes one row', () => {
		expect(removeCondition(rows, 1).map((row) => row.leftValue)).toEqual(['a', 'c']);
	});
});

describe('newCondition', () => {
	it('starts at the control defaults', () => {
		expect(newCondition()).toEqual({ leftValue: '', operator: { type: 'string', operation: 'equals' }, rightValue: '' });
	});
});

describe('operators by type', () => {
	it('offers each type only the operations that compare in it', () => {
		const string = operationsFor('string');
		expect(string).toContain('startsWith');
		expect(string).not.toContain('true');
		expect(string).not.toContain('after');
		expect(string).not.toContain('gt');

		expect(operationsFor('number')).toEqual(['equals', 'notEquals', 'gt', 'lt', 'gte', 'lte', 'empty', 'notEmpty', 'exists', 'notExists']);
		expect(operationsFor('boolean').slice(0, 2)).toEqual(['true', 'false']);
		expect(operationsFor('dateTime')).toContain('afterOrEquals');
		expect(operationsFor('array')).toContain('lengthGt');
		expect(operationsFor('array')).not.toContain('startsWith');
		expect(operationsFor('object')).toEqual(['empty', 'notEmpty', 'exists', 'notExists']);
	});

	it('lists every operation under some type, and every type can test presence', () => {
		const listed = new Set(Object.values(OPERATIONS_BY_TYPE).flat());
		for (const operation of ['equals', 'regex', 'gte', 'true', 'before', 'beforeOrEquals', 'lengthLte'] as const) expect(listed.has(operation)).toBe(true);
		for (const operations of Object.values(OPERATIONS_BY_TYPE)) {
			expect(operations).toContain('exists');
			expect(operations).toContain('notExists');
			expect(new Set(operations).size).toBe(operations.length);
		}
	});

	it('keeps a stored operation the type does not run at the top of the list', () => {
		expect(operationsFor('string', 'gt')[0]).toBe('gt');
		expect(operationsFor('string', 'contains').filter((operation) => operation === 'contains')).toHaveLength(1);
	});

	it('keeps the operation across a type change when the new type runs it, and picks the first one otherwise', () => {
		expect(operatorForType('number', 'equals')).toEqual({ type: 'number', operation: 'equals' });
		expect(operatorForType('array', 'contains')).toEqual({ type: 'array', operation: 'contains' });
		expect(operatorForType('number', 'startsWith')).toEqual({ type: 'number', operation: 'equals' });
		expect(operatorForType('string', 'gt')).toEqual({ type: 'string', operation: 'equals' });
		expect(operatorForType('boolean', 'contains')).toEqual({ type: 'boolean', operation: 'true' });
		expect(operatorForType('object', 'equals')).toEqual({ type: 'object', operation: 'empty' });
		expect(operatorForType('array', 'startsWith')).toEqual({ type: 'array', operation: 'contains' });
	});

	it('carries the same question to a type that asks it in its own words', () => {
		expect(operatorForType('dateTime', 'gt')).toEqual({ type: 'dateTime', operation: 'after' });
		expect(operatorForType('number', 'beforeOrEquals')).toEqual({ type: 'number', operation: 'lte' });
		expect(operatorForType('array', 'gte')).toEqual({ type: 'array', operation: 'lengthGte' });
		expect(operatorForType('array', 'equals')).toEqual({ type: 'array', operation: 'lengthEquals' });
		expect(operatorForType('number', 'lengthNotEquals')).toEqual({ type: 'number', operation: 'notEquals' });
		expect(operatorForType('dateTime', 'lengthLt')).toEqual({ type: 'dateTime', operation: 'before' });
	});

	it('lists only what a field declares it runs, in its order, whatever the type', () => {
		expect(operationsFor('string', 'equals', ['equals', 'gt', 'like', 'ilike'])).toEqual(['equals', 'gt', 'like', 'ilike']);
		expect(operationsFor('boolean', 'equals', ['equals', 'gt'])).toEqual(['equals', 'gt']);
		// A stored operation the field does not run stays visible, first.
		expect(operationsFor('string', 'startsWith', ['equals', 'like'])).toEqual(['startsWith', 'equals', 'like']);
		// Names the editor does not know are dropped rather than shown raw.
		expect(operationsFor('string', 'equals', ['equals', 'sounds-like'])).toEqual(['equals']);
		// An empty declaration means no narrowing.
		expect(operationsFor('number', undefined, [])).toEqual(operationsFor('number'));
		expect(operationsFor('number', undefined, null)).toEqual(operationsFor('number'));
	});

	it('reads LIKE and ILIKE as written', () => {
		const [like, ilike] = readConditions([
			{ leftValue: 'name', operator: { type: 'string', operation: 'like' }, rightValue: 'A%' },
			{ leftValue: 'name', operator: { type: 'string', operation: 'ilike' }, rightValue: 'a%' }
		]);
		expect(like!.operator).toEqual({ type: 'string', operation: 'like' });
		expect(ilike!.operator).toEqual({ type: 'string', operation: 'ilike' });
	});

	it('reads date and list-length operations as written, instead of turning them into equals', () => {
		const [length, onOrAfter] = readConditions([
			{ leftValue: '={{ $json.tags }}', operator: { type: 'array', operation: 'lengthGt' }, rightValue: 2 },
			{ leftValue: '={{ $json.at }}', operator: { type: 'dateTime', operation: 'afterOrEquals' }, rightValue: '2026-01-01' }
		]);
		expect(length!.operator).toEqual({ type: 'array', operation: 'lengthGt' });
		expect(onOrAfter!.operator).toEqual({ type: 'dateTime', operation: 'afterOrEquals' });
	});
});

// A row's left and right values are parameters: typing `{{` stores the
// expression marker the engine resolves per item. Stored as plain text, the
// If node compared the literal "{{ $json.total }}" with 100 and always took
// the false branch.
describe('condition operands', () => {
	const total = { mode: 'expression', value: '{{ $json.total }}' };

	it('typing {{ into an empty left value stores an expression, closed and with the caret inside', () => {
		expect(operandFromTyping('', '{{', 2)).toEqual({ value: { mode: 'expression', value: '{{  }}' }, caret: 3 });
	});

	it('pasting a whole template into the left value stores it as an expression, not text', () => {
		const typed = '{{ $json.total }}';
		expect(operandFromTyping('', typed, typed.length)).toEqual({ value: total });
	});

	it('typing into an expression keeps it an expression with the new template', () => {
		expect(operandFromTyping(total, '{{ $json.total * 2 }}')).toEqual({ value: { mode: 'expression', value: '{{ $json.total * 2 }}' } });
	});

	it('the right value follows the same rule', () => {
		const rows = updateCondition(
			[{ leftValue: total, operator: { type: 'number', operation: 'gt' }, rightValue: '' }],
			0,
			{ rightValue: operandFromTyping('', '{{ $json.limit }}').value }
		);
		expect(rows[0]!.rightValue).toEqual({ mode: 'expression', value: '{{ $json.limit }}' });
	});

	it('a pasted n8n ={{ … }} is read as the expression n8n meant, without the =', () => {
		expect(operandFromTyping('', '={{ $json.total }}')).toEqual({ value: total, caret: 17 });
	});

	it('a plain number for a number row stays fixed text the evaluator converts', () => {
		expect(operandFromTyping('10', '100')).toEqual({ value: '100' });
	});

	it('a fixed value that already held braces stays fixed, which is how a literal {{ is kept', () => {
		expect(operandFromTyping('{{ not a template }}', '{{ not a template }}!')).toEqual({ value: '{{ not a template }}!' });
		expect(operandFromTyping('price', 'price {curly}')).toEqual({ value: 'price {curly}' });
	});

	it('shows an expression as its template, never as the marker object', () => {
		expect(operandText(total)).toBe('{{ $json.total }}');
		expect(operandText(100)).toBe('100');
		expect(operandText(false)).toBe('false');
		expect(operandText(undefined)).toBe('');
		expect(operandText(['a'])).toBe('["a"]');
	});

	it('the Fixed/Expression switch keeps the text either way', () => {
		expect(toggleOperand('{{ $json.total }}')).toEqual(total);
		expect(toggleOperand(total)).toBe('{{ $json.total }}');
		expect(toggleOperand(100)).toEqual({ mode: 'expression', value: '100' });
		expect(toggleOperand(undefined)).toEqual({ mode: 'expression', value: '' });
	});

	// The n8n importer turns `leftValue: "={{ $json.total }}"` into this marker,
	// and a workflow saved over the API in this shape already worked: both must
	// survive the editor reading and writing the filter untouched.
	it('a row already stored in the marker shape (saved over the API, or imported from n8n) is kept as it is', () => {
		const stored = {
			combinator: 'and',
			conditions: [{ id: 'c1', leftValue: total, operator: { type: 'number', operation: 'gt', singleValue: false }, rightValue: 100 }],
			options: { caseSensitive: true }
		};
		const written = writeFilterValue(readFilterValue(stored));
		expect(written.conditions).toEqual([{ leftValue: total, operator: { type: 'number', operation: 'gt' }, rightValue: 100 }]);
	});

	it('keeps the options it has no control for', () => {
		const options = { caseSensitive: false, typeValidation: 'strict', emptyLists: true };
		const filter = readFilterValue({ combinator: 'and', conditions: [], options });
		expect(writeFilterValue(filter).options).toEqual(options);
	});
});
