import { describe, expect, it } from 'vitest';

import type { PropertyDefinition } from '#lib/api/generated/models/index.js';
import { addOption } from './collection';
import {
	editableGroup,
	followRows,
	formValue,
	groupEntries,
	groupFields,
	newGroupEntry,
	repeatedGroup,
	rowsShow,
	singleGroup,
	visibleGroupFields,
	writeGroupEntries,
	writeGroupField
} from './fixed-collection';

/** The Schedule Trigger's rule, cut down to the fields this test needs. */
const rule: PropertyDefinition = {
	key: 'rule',
	label: 'Trigger Rules',
	kind: 'fixedCollection',
	required: false,
	typeOptions: { multipleValues: true },
	groups: [
		{
			key: 'interval',
			label: 'Trigger Interval',
			fields: [
				{ key: 'field', label: 'Trigger Interval', kind: 'options', required: false, default: 'days' },
				{
					key: 'secondsInterval',
					label: 'Seconds Between Triggers',
					kind: 'number',
					required: false,
					default: 30,
					visibleWhen: [{ key: 'field', equals: 'seconds' }]
				},
				{
					key: 'triggerAtHour',
					label: 'Trigger at Hour',
					kind: 'number',
					required: false,
					default: 0,
					visibleWhen: [{ key: 'field', equals: 'days' }]
				}
			]
		}
	]
};

describe('repeatedGroup', () => {
	it('recognises a single-group repeatable collection', () => {
		expect(repeatedGroup(rule)?.key).toBe('interval');
	});

	it('declines a collection that is not repeatable', () => {
		expect(repeatedGroup({ ...rule, typeOptions: {} })).toBeNull();
	});

	// n8n's multi-group form lets the user choose which kind of entry to add.
	// A control that guessed at that would look finished while being unable to
	// express half the shape, so it stays on the JSON fallback instead.
	it('declines a collection with more than one group', () => {
		expect(
			repeatedGroup({
				...rule,
				groups: [...(rule.groups ?? []), { key: 'other', label: 'Other', fields: [] }]
			})
		).toBeNull();
	});
});

describe('groupEntries', () => {
	const group = repeatedGroup(rule)!;

	it('reads the stored entries', () => {
		const entries = groupEntries(group, { interval: [{ field: 'days' }, { field: 'seconds' }] });
		expect(entries).toHaveLength(2);
		expect(entries[1].field).toBe('seconds');
	});

	// A node that has never been configured, and one whose value arrived as
	// something else entirely, both render as an empty list rather than
	// throwing in the middle of the panel.
	it.each([[undefined], [null], [{}], ['0 * * * *'], [{ interval: 'nonsense' }]])(
		'reads %o as no entries',
		(value) => {
			expect(groupEntries(group, value)).toEqual([]);
		}
	);

	it('skips an entry that is not an object', () => {
		expect(groupEntries(group, { interval: [{ field: 'days' }, 'oops', null, []] })).toHaveLength(1);
	});
});

describe('visibleGroupFields', () => {
	const group = repeatedGroup(rule)!;

	// The property that matters: each entry answers for itself. Evaluating
	// against the node's parameters would show every unit's field on every
	// entry, and against the first entry's would make every later one a copy.
	it('scopes visibility to the entry rather than the node', () => {
		const daily = visibleGroupFields(group, { field: 'days' }).map((field) => field.key);
		const seconds = visibleGroupFields(group, { field: 'seconds' }).map((field) => field.key);

		expect(daily).toEqual(['field', 'triggerAtHour']);
		expect(seconds).toEqual(['field', 'secondsInterval']);
	});

	// An entry stored before a field existed has no value for it, and its
	// declared default is what it means.
	it('reads a missing controlling value as its default', () => {
		expect(visibleGroupFields(group, {}).map((field) => field.key)).toEqual(['field', 'triggerAtHour']);
	});
});

describe('newGroupEntry', () => {
	it('starts at the declared defaults so the form is usable at once', () => {
		expect(newGroupEntry(repeatedGroup(rule)!)).toEqual({
			field: 'days',
			secondsInterval: 30,
			triggerAtHour: 0
		});
	});
});

describe('writeGroupEntries', () => {
	it('keeps sibling keys the property already carried', () => {
		const group = repeatedGroup(rule)!;
		expect(writeGroupEntries(group, { note: 'kept' }, [{ field: 'hours' }])).toEqual({
			note: 'kept',
			interval: [{ field: 'hours' }]
		});
	});
});

describe('a single group of fields', () => {
	const limit = {
		key: 'limitWaitTime',
		label: 'Limit wait time',
		kind: 'fixedCollection',
		required: false,
		groups: [
			{
				key: 'values',
				label: 'Limit',
				fields: [
					{ key: 'limitType', label: 'Limit type', kind: 'options', required: false, default: 'afterTimeInterval' },
					{ key: 'resumeAmount', label: 'Limit amount', kind: 'number', required: false, default: 1 },
					{ key: 'maxDateAndTime', label: 'Limit at', kind: 'string', required: false }
				]
			}
		]
	} as PropertyDefinition;

	it('is told apart from a repeatable group and from several groups', () => {
		expect(singleGroup(limit)?.key).toBe('values');
		expect(repeatedGroup(limit)).toBeNull();
		expect(singleGroup(rule)).toBeNull();
		expect(singleGroup({ ...limit, groups: [...limit.groups!, ...limit.groups!] })).toBeNull();
	});

	it('is written as an object under the group, keeping the other fields', () => {
		const group = singleGroup(limit)!;
		const once = writeGroupField(group, undefined, 'resumeAmount', 45);
		expect(once).toEqual({ values: { resumeAmount: 45 } });
		expect(writeGroupField(group, once, 'resumeUnit', 'minutes')).toEqual({ values: { resumeAmount: 45, resumeUnit: 'minutes' } });
	});

	it('is not edited field by field when its fields are one expression', () => {
		expect(editableGroup(limit, undefined)?.key).toBe('values');
		expect(editableGroup(limit, { values: { resumeAmount: 1 } })?.key).toBe('values');
		expect(editableGroup(limit, { values: { mode: 'expression', value: '{{ $json.limit }}' } })).toBeNull();
	});

	it('starts with its fields at their defaults when added to a collection', () => {
		expect(addOption({ memoryConnection: true }, limit)).toEqual({
			memoryConnection: true,
			limitWaitTime: { values: { limitType: 'afterTimeInterval', resumeAmount: 1 } }
		});
	});
});

// A Switch's rules were a JSON list before they were rows, and an import still
// writes them as one.
describe('a repeatable group stored as a bare list', () => {
	const group = rule.groups![0];

	it('is read as the group\'s entries', () => {
		expect(groupEntries(group, [{ field: 'seconds' }, 'text', { field: 'days' }])).toEqual([{ field: 'seconds' }, { field: 'days' }]);
	});

	it('is stored under the group once it is edited, with nothing left of the list', () => {
		expect(writeGroupEntries(group, [{ field: 'seconds' }], [{ field: 'days' }])).toEqual({ interval: [{ field: 'days' }] });
	});
});

describe('a value from when the field was a JSON box', () => {
	const group = rule.groups![0];
	const entry = { field: 'days', note: 'kept' };

	const whole = { ...rule, typeOptions: { multipleValues: true, jsonValue: true } };

	it('is read from its text where the node reads that too', () => {
		for (const text of [JSON.stringify({ interval: [entry] }), JSON.stringify([entry])]) {
			expect(rowsShow(whole, formValue(whole, text))).toBe(true);
			expect(groupEntries(group, formValue(whole, text))).toEqual([entry]);
			// A Switch refuses rules that are text, so no rows are shown over them.
			expect(rowsShow(rule, formValue(rule, text))).toBe(false);
		}
		expect(writeGroupEntries(group, formValue(whole, JSON.stringify({ interval: [entry], other: 1 })), [entry, entry])).toEqual({ interval: [entry, entry], other: 1 });
	});

	it('has no rows for an entry that says more than a row, where it is sent as written', () => {
		const more = [[{ field: { name: 'x' } }], [{ field: 'days', footer: { text: 'x' } }], { interval: [entry, { fields: [{ name: 'x' }] }] }];
		for (const value of more) expect(rowsShow(whole, value)).toBe(false);
		// An expression, a key without a field and a number are the row's own.
		expect(rowsShow(whole, [{ field: { mode: 'expression', value: '{{ $json.unit }}' }, note: 'kept', secondsInterval: 5 }])).toBe(true);
		// Other nodes keep keys the form has no field for, and run by their rows.
		for (const value of more) expect(rowsShow(rule, value)).toBe(true);
	});

	it('has rows only when they show all of it', () => {
		for (const nothing of [undefined, null, '', ' ', {}, [], { interval: null }, { interval: [] }]) expect(rowsShow(rule, nothing)).toBe(true);
		for (const other of ['not json', { interval: 'text' }, { interval: { mode: 'expression', value: '{{ $json.rows }}' } }, { interval: [entry, 'text'] }, [{ mode: 'expression', value: '{{ $json.row }}' }], { elsewhere: [] }]) {
			expect(rowsShow(rule, other)).toBe(false);
		}
	});

	it('is one set of fields too', () => {
		const single = { ...rule, typeOptions: { jsonValue: true } };
		const stored = formValue(single, { interval: JSON.stringify(entry) });
		expect(formValue(single, JSON.stringify(stored))).toEqual(stored);
		expect(editableGroup({ ...rule, typeOptions: {} }, { interval: JSON.stringify(entry) })).toBeNull();
		expect(editableGroup(single, stored)).toBe(group);
		expect(groupFields(group, stored)).toEqual(entry);
		expect(writeGroupField(group, stored, 'field', 'weeks')).toEqual({ interval: { field: 'weeks', note: 'kept' } });
		expect(editableGroup(single, 'not json')).toBeNull();
		expect(editableGroup(single, { interval: 'not json' })).toBeNull();
	});
});

describe('the rows the editor follows', () => {
	let made = 0;
	const follow = (before: Parameters<typeof followRows>[0], ...entries: unknown[]) => followRows(before, entries, () => ++made);
	const ids = (rows: ReturnType<typeof followRows>) => rows.map((row) => row.id);

	it('keep their own controls when one above them is removed, and when it comes back', () => {
		const remove = { action: 'delete', object: 'contentRange' };
		const table = { action: 'insert', object: 'table' };
		const both = follow([], remove, table);
		const [, second] = ids(both);
		const one = follow(both, table);
		expect(ids(one)).toEqual([second]);
		const again = follow(one, { ...remove }, { ...table });
		expect(ids(again)[1]).toBe(second);
		expect(ids(both)).not.toContain(ids(again)[0]);
	});

	it('keep them while they are edited, though they become the same as another', () => {
		const rows = follow([], { text: 'a' }, { text: 'ab' });
		const typed = follow(rows, { text: 'ab' }, { text: 'ab' });
		expect(ids(typed)).toEqual(ids(rows));
		expect(ids(follow(typed, { text: 'ab' }, { text: 'abc' }))).toEqual(ids(rows));
		expect(new Set(ids(follow(typed, { text: 'ab' }, { text: 'ab' }, { text: 'ab' }))).size).toBe(3);
	});
});
