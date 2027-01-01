import { describe, expect, it } from 'vitest';

import type { PropertyDefinition } from '#lib/api/generated/models/index.js';
import {
	addOption,
	addableOptions,
	collectionValue,
	removeOption,
	setOption,
	setOptions,
	nothingToSet,
	strandedOptions,
	unreadable
} from './collection';

const options: PropertyDefinition = {
	key: 'options',
	label: 'Options',
	kind: 'collection',
	fields: [
		{ key: 'connectionTimeout', label: 'Connection timeout', kind: 'number', default: 30 },
		{ key: 'queryBatching', label: 'Query batching', kind: 'options', default: 'single' },
		{
			key: 'skipOnConflict',
			label: 'Skip on conflict',
			kind: 'boolean',
			default: false,
			displayOptions: { show: [{ key: 'operation', values: ['insert'] }] }
		},
		{ key: 'outputColumns', label: 'Output columns', kind: 'multiOptions' }
	]
} as PropertyDefinition;

describe('collectionValue', () => {
	it('reads a stored collection', () => {
		expect(collectionValue({ queryBatching: 'transaction' })).toEqual({ queryBatching: 'transaction' });
	});

	it('reads the JSON a node stored before this control existed', () => {
		expect(collectionValue('{"queryBatching":"transaction"}')).toEqual({ queryBatching: 'transaction' });
	});

	it('reads anything else as empty rather than throwing', () => {
		expect(collectionValue('[object Object]')).toEqual({});
		expect(collectionValue(null)).toEqual({});
		expect(collectionValue(['a'])).toEqual({});
	});
});

describe('unreadable', () => {
	it('names text this control cannot turn back into settings', () => {
		expect(unreadable('[object Object]')).toBe('[object Object]');
	});

	it('says nothing about a value it can read', () => {
		expect(unreadable('{"a":1}')).toBeNull();
		expect(unreadable({ a: 1 })).toBeNull();
		expect(unreadable('   ')).toBeNull();
	});

	// An n8n import can carry a node's options as one expression. Read as a
	// collection, its mode and value would show as two stranded options with
	// no way out; named as unreadable, the field offers its Clear button.
	it('names options that are one expression, and reads them as no members', () => {
		const expression = { mode: 'expression', value: '{{ $json.options }}' };
		expect(unreadable(expression)).toBe('{{ $json.options }}');
		expect(collectionValue(expression)).toEqual({});
		expect(strandedOptions(options, expression, { operation: 'select' })).toEqual([]);
		expect(setOptions(options, expression, { operation: 'select' })).toEqual([]);
		expect(setOption(expression, 'connectionTimeout', 5)).toEqual({ connectionTimeout: 5 });
	});

	it('still reads an object that only looks like an expression as members', () => {
		expect(unreadable({ mode: 'expression' })).toBeNull();
		expect(collectionValue({ mode: 'fixed', value: 'x' })).toEqual({ mode: 'fixed', value: 'x' });
	});
});

describe('which options are offered', () => {
	it('hides an option the current operation does not have', () => {
		const keys = addableOptions(options, {}, { operation: 'select' }).map((field) => field.key);
		expect(keys).toEqual(['connectionTimeout', 'queryBatching', 'outputColumns']);
	});

	it('offers it once the operation is the one it belongs to', () => {
		const keys = addableOptions(options, {}, { operation: 'insert' }).map((field) => field.key);
		expect(keys).toContain('skipOnConflict');
	});

	it('stops offering one already added', () => {
		const keys = addableOptions(options, { queryBatching: 'single' }, { operation: 'select' }).map(
			(field) => field.key
		);
		expect(keys).not.toContain('queryBatching');
	});

	it('lists the set ones in the order the definition declares them', () => {
		const keys = setOptions(
			options,
			{ outputColumns: [], connectionTimeout: 5 },
			{ operation: 'select' }
		).map((field) => field.key);
		expect(keys).toEqual(['connectionTimeout', 'outputColumns']);
	});
});

describe('editing the collection', () => {
	it('adds an option at its declared default', () => {
		expect(addOption({}, options.fields![0])).toEqual({ connectionTimeout: 30 });
	});

	it('adds one with no declared default at the empty value for its kind', () => {
		expect(addOption({}, options.fields![3])).toEqual({ outputColumns: [] });
	});

	it('keeps the other members when one changes', () => {
		const next = setOption({ connectionTimeout: 30 }, 'queryBatching', 'transaction');
		expect(next).toEqual({ connectionTimeout: 30, queryBatching: 'transaction' });
	});

	it('removes the key rather than blanking it, so the server default applies again', () => {
		const next = removeOption({ connectionTimeout: 5, queryBatching: 'single' }, 'connectionTimeout');
		expect(next).toEqual({ queryBatching: 'single' });
		expect('connectionTimeout' in next).toBe(false);
	});

	it('does not mutate what it was given', () => {
		const stored = { connectionTimeout: 30 };
		addOption(stored, options.fields![1]);
		removeOption(stored, 'connectionTimeout');
		setOption(stored, 'connectionTimeout', 5);
		expect(stored).toEqual({ connectionTimeout: 30 });
	});
});

describe('strandedOptions', () => {
	// The case that would otherwise be invisible: an option set for one
	// operation stays in the document when the operation changes, and the node
	// then behaves in a way nothing on screen explains.
	it('names a stored option the current operation does not show', () => {
		expect(strandedOptions(options, { skipOnConflict: true }, { operation: 'select' })).toEqual([
			'skipOnConflict'
		]);
	});

	it('names nothing that was added and never filled in', () => {
		expect(strandedOptions(options, { skipOnConflict: {} }, { operation: 'select' })).toEqual([]);
		expect(strandedOptions(options, { skipOnConflict: [] }, { operation: 'select' })).toEqual([]);
		expect(strandedOptions(options, { skipOnConflict: false }, { operation: 'select' })).toEqual(['skipOnConflict']);
	});

	it('names nothing when every stored option is shown', () => {
		expect(strandedOptions(options, { skipOnConflict: true }, { operation: 'insert' })).toEqual([]);
	});
});

describe('nothingToSet', () => {
	const bare: PropertyDefinition = { key: 'options', label: 'Options', kind: 'collection', required: false };
	const forInsert: PropertyDefinition = { ...bare, fields: [{ key: 'skip', label: 'Skip', kind: 'boolean', required: false, visibleWhen: [{ key: 'operation', equals: 'insert' }] }] };

	it('is true only where the panel would show a heading over nothing', () => {
		expect(nothingToSet(bare, undefined, {})).toBe(true);
		expect(nothingToSet(forInsert, {}, { operation: 'select' })).toBe(true);
		expect(nothingToSet(forInsert, {}, { operation: 'insert' })).toBe(false);
	});

	it('is false while anything is stored, so nothing set goes unseen', () => {
		expect(nothingToSet(bare, { ccList: 'a@example.com' }, {})).toBe(false);
		expect(nothingToSet(forInsert, { skip: true }, { operation: 'select' })).toBe(false);
		expect(nothingToSet(bare, 'not settings', {})).toBe(false);
	});

	const resource: PropertyDefinition = { key: 'resource', label: 'Resource', kind: 'options', required: true, default: 'message', options: [{ label: 'Message', value: 'message' }] };

	it('is true for a picker whose one choice is the one chosen', () => {
		expect(nothingToSet(resource, undefined, {})).toBe(true);
		expect(nothingToSet(resource, 'message', {})).toBe(true);
	});

	it("is true for the one operation of a pack, whose loader only narrows what is declared", () => {
		const loadOptions = { source: 'internal' as const, name: 'nodepack.pack.pay@1.operations', dependsOn: ['resource'] };
		expect(nothingToSet({ ...resource, key: 'operation', loadOptions }, 'message', { resource: 'payment' })).toBe(true);
	});

	it('is false for a picker with something to choose, or something else stored', () => {
		expect(nothingToSet({ ...resource, options: [...resource.options!, { label: 'File', value: 'file' }] }, 'message', {})).toBe(false);
		expect(nothingToSet({ ...resource, default: undefined }, undefined, {})).toBe(false);
		expect(nothingToSet(resource, 'removed', {})).toBe(false);
		expect(nothingToSet(resource, { mode: 'expression', value: '{{ $json.kind }}' }, {})).toBe(false);
		expect(nothingToSet({ ...resource, options: [] }, undefined, {})).toBe(false);
	});

	it('is false for a list that is loaded, or follows another setting', () => {
		expect(nothingToSet({ ...resource, loadOptions: { source: 'http', endpoint: '/kinds', valueField: 'id' } }, 'message', {})).toBe(false);
		expect(nothingToSet({ ...resource, loadOptions: { source: 'internal', name: 'datastores' } }, 'message', {})).toBe(false);
		const operation: PropertyDefinition = {
			...resource,
			key: 'operation',
			default: 'get',
			options: [
				{ label: 'Get', value: 'get' },
				{ label: 'Trash', value: 'trash', visibleWhen: [{ key: 'resource', equals: 'thread' }] }
			]
		};
		expect(nothingToSet(operation, 'get', { resource: 'message' })).toBe(false);
	});
});
