import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Definition, MapperColumn, Node, PropertyDefinition } from '#lib/api/generated/models/index.js';
import { localizeDefinitions } from '#lib/i18n/node-copy.js';

import { catalogEntries, kindSearchHint, searchCatalog } from './catalog';
import { strandedOptions } from './collection';
import { createWorkflowNode } from './document';
import { runWarnings } from './execution';
import { strayClosingBraces } from './expression-grammar';
import { declaredFieldPaths } from './expression-preview';
import { LOAD_DEBOUNCE_MS, listsOwnRecords, loadSoon } from './loader-cache';
import { typeOver } from './parameter';
import { emptyLocator } from './resource-locator';
import { incomingColumns, topLevelNames } from './resource-mapper';
import { savedNodeBinds, webhookAddress } from './webhook-address';

// What stopped people in their first hour; the flows are in
// e2e/tests/first-hour.spec.ts.

/** Types `keys` one by one the way the expression box does. */
function type(start: { value: string; caret: number }, keys: string): { value: string; caret: number } {
	let { value, caret } = start;
	for (const key of keys) {
		const over = typeOver(value, caret, key);
		if (over) ({ value, caret } = over);
		else {
			value = value.slice(0, caret) + key + value.slice(caret);
			caret += 1;
		}
	}
	return { value, caret };
}

describe('typeOver', () => {
	const opened = { value: '{{  }}', caret: 3 };

	it('steps over the braces the editor closed by itself', () => {
		for (const keys of [' $json.tier }}', '$json.tier }}', '$json.tier}}']) {
			expect(type(opened, keys)).toEqual({ value: '{{ $json.tier }}', caret: 16 });
		}
		expect(type(opened, '$json.a}} and b').value).toBe('{{ $json.a }} and b');
	});

	it('leaves braces that belong to the expression alone', () => {
		expect(type(opened, '({a: {b: 1}}).a.b }}').value).toBe('{{ ({a: {b: 1}}).a.b }}');
		expect(type(opened, `'}' + "{" }}`).value).toBe(`{{ '}' + "{" }}`);
	});

	it('types what is not already there', () => {
		expect(typeOver('{{ $json.a', 10, '}')).toBeNull();
		expect(typeOver('{{ $json.a }}', 13, '}')).toBeNull();
		expect(typeOver('plain }', 6, '}')).toBeNull();
		expect(typeOver('{{ $json.a }}', 10, ' ')).toBeNull();
	});
});

describe('strayClosingBraces', () => {
	it('finds the pair that became part of the value, and not the end of a JSON text', () => {
		expect(strayClosingBraces('{{ $json.tier }} }}')).toBe(true);
		expect(strayClosingBraces('{{ $json.tier }}')).toBe(false);
		expect(strayClosingBraces('{"a": {"b": {{ $json.x }}}}')).toBe(false);
		expect(strayClosingBraces('no expression }}')).toBe(false);
	});
});

describe('incomingColumns', () => {
	// The cases of internal/property/mapper_test.go: one rule on both sides.
	const columns = (...names: string[]) => [{ id: 'id', displayName: 'id', readOnly: true }, ...names.map((name) => ({ id: name, displayName: name }))] as MapperColumn[];
	const filled = (list: MapperColumn[], names: string[], loosely = true) => incomingColumns(list, names, loosely).filled.map((column) => column.id);

	it('matches by the rule of the server', () => {
		expect(filled(columns('nama_lengkap', 'email', 'no_hp'), ['Nama lengkap', 'E-mail', 'No HP'])).toEqual(['nama_lengkap', 'email', 'no_hp']);
		expect(filled(columns('email'), ['email', 'Email'])).toEqual(['email']);
		expect(filled(columns('email', 'e_mail'), ['email'])).toEqual(['email']);
		expect(filled(columns('full_name'), ['Full name', 'full-name'])).toEqual([]);
		expect(filled(columns('fullname', 'full_name'), ['Full Name'])).toEqual([]);
		expect(filled(columns('title'), ['ID'])).toEqual([]);
		expect(filled(columns('fullname', 'full_name'), ['full_name', 'Full Name'])).toEqual(['full_name']);
		expect(filled(columns('email'), ['Email'], false)).toEqual([]);
	});

	it('names the columns that get nothing, but not those the server fills', () => {
		expect(incomingColumns(columns('email', 'phone'), ['Email'], true).empty.map((column) => column.id)).toEqual(['phone']);
	});

	it('reads the names off the paths, and off the form that will send them', () => {
		expect(topLevelNames(['body', 'body.email', 'v1.0'])).toEqual(['body', 'v1.0']);
		const form = { type: 'kilasflow.formTrigger', parameters: { formFields: { values: [{ fieldLabel: 'Nama lengkap' }, { fieldLabel: 'Info', fieldType: 'html' }, { fieldLabel: '' }] } } };
		expect(declaredFieldPaths(form)).toEqual(['Nama lengkap']);
		expect(declaredFieldPaths({ type: 'kilasflow.webhook' })).toEqual([]);
	});
});

describe('a list that may have grown', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('is asked for again after an empty answer', async () => {
		const load = vi.fn(async () => [] as string[]);
		const cache = new Map<string, string[]>();
		for (let visit = 0; visit < 2; visit += 1) {
			loadSoon({ key: 'a', load, apply: () => {}, fail: () => [], cache, keep: (list) => list.length > 0 });
			await vi.advanceTimersByTimeAsync(LOAD_DEBOUNCE_MS);
		}
		expect(load).toHaveBeenCalledTimes(2);
	});

	it('is told from the list of somebody else’s service', () => {
		expect(listsOwnRecords({ source: 'internal', name: 'datastores' })).toBe(true);
		expect(listsOwnRecords({ source: 'internal', name: 'googleSheets.documents', credentialType: 'google' })).toBe(false);
		expect(listsOwnRecords({ source: 'http' })).toBe(false);
	});

	it('knows a picker with nothing chosen from one a run decides', () => {
		const locator = { key: 't', label: 'T', kind: 'resourceLocator', required: true, modes: [{ name: 'list', label: 'L', kind: 'options' }] } as PropertyDefinition;
		expect([undefined, '', { __rl: true, mode: 'list', value: '' }].map((stored) => emptyLocator(locator, stored))).toEqual([true, true, true]);
		expect([{ __rl: true, mode: 'list', value: 'x' }, { mode: 'expression', value: '{{ $json.t }}' }].map((stored) => emptyLocator(locator, stored))).toEqual([false, false]);
	});
});

describe('a new node', () => {
	const definition = {
		type: 'x', version: 1, displayName: 'X', category: 'C', group: [], inputs: [], outputs: [], sharedSettings: [],
		parameters: [
			{ key: 'table', label: 'Table', kind: 'string', required: false, default: 'old', initial: 'new' },
			{ key: 'mode', label: 'Mode', kind: 'string', required: false, default: 'plain' }
		]
	} as unknown as Definition;

	it('starts with the initial value where there is one, and shares nothing with the catalogue', () => {
		expect(createWorkflowNode(definition, { x: 0, y: 0 }).parameters).toEqual({ table: 'new', mode: 'plain' });
	});

	it('does not count an option left blank as one that no longer applies', () => {
		const options = { key: 'options', label: 'Options', kind: 'collection', required: false, fields: [{ key: 'text', label: 'Text', kind: 'string', required: false, visibleWhen: [{ key: 'mode', equals: 'a' }] }] } as unknown as PropertyDefinition;
		expect(strandedOptions(options, { text: '' }, { mode: 'b' })).toEqual([]);
		expect(strandedOptions(options, { text: 'thanks' }, { mode: 'b' })).toEqual(['text']);
	});
});

describe('the address of a chat', () => {
	const node = (open: boolean) => ({ id: 'n', name: 'Chat', type: 'kilasflow.chatTrigger', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { public: open } }) as Node;
	const declaration = { name: 'chat', staticPath: 'chat' };
	const kind = (now: Node, saved: Node) => webhookAddress({ declaration, node: now, saved, bindings: [], failed: false, origin: '', active: false }).kind;

	it('is explained by the switch that gives it one, then by the save', () => {
		expect(kind(node(false), node(false))).toBe('private');
		expect(kind(node(true), node(false))).toBe('needs-save');
		expect(savedNodeBinds(declaration, node(false))).toBe(false);
		expect(savedNodeBinds(declaration, node(true))).toBe(true);
	});
});

describe('the picker', () => {
	const memory = (kind: string, displayName: string) => ({ type: kind, version: 1, displayName, category: 'AI', group: ['transform'], outputs: [{ name: 'memory', kind: 'ai_memory' }] }) as unknown as Definition;

	it('offers the memory that needs no account first', () => {
		const entries = catalogEntries([memory('kilasflow.memoryPostgresChat', 'Postgres Chat Memory'), memory('kilasflow.memoryBuffer', 'Simple Memory')], { providesKind: 'ai_memory' });
		expect(entries.map((entry) => entry.displayName)).toEqual(['Simple Memory', 'Postgres Chat Memory']);
	});

	it('never says the name of a port', () => {
		for (const kind of ['ai_memory', 'ai_languageModel', 'ai_tool', 'ai_embedding']) expect(kindSearchHint(kind)).not.toContain('ai_');
	});

	it('finds a node by the Indonesian word for what it does', () => {
		const table = { ...memory('kilasflow.datastore', 'Data table'), outputs: [{ name: 'main', kind: 'main' }] } as Definition;
		const entries = catalogEntries(localizeDefinitions([table, { ...table, type: 'kilasflow.formTrigger', displayName: 'Form' }], 'id'));
		expect(searchCatalog(entries, 'simpan').map((entry) => entry.type)).toEqual(['kilasflow.datastore']);
		expect(searchCatalog(entries, 'formulir').map((entry) => entry.type)).toEqual(['kilasflow.formTrigger']);
	});
});

describe('runWarnings', () => {
	it('is what a step warned of, and not all it printed', () => {
		expect(runWarnings({ console: { lines: [{ level: 'log', text: 'a' }, { level: 'warn', text: 'b' }] } })).toEqual(['b']);
		expect(runWarnings({})).toEqual([]);
	});
});
