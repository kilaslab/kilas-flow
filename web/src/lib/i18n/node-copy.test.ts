import { afterEach, describe, expect, it } from 'vitest';

import type { Definition, Port } from '#lib/api/generated/models/index.js';
import { catalogEntries, searchCatalog } from '#lib/workflow-editor/catalog.js';
import { nodeSubtitle } from '#lib/workflow-editor/node-visual.js';

import { setLocale } from './locale.svelte.js';
import { localizeDefinitions, portWords } from './node-copy';

// That the file holds every text of the types it names is nodes/node_copy_test.go's.

const SCHEDULE = {
	type: 'kilasflow.schedule',
	version: 1,
	displayName: 'Schedule',
	description: 'Starts a workflow on a schedule you set, such as every hour or every Monday.',
	category: 'Triggers',
	group: ['trigger'],
	source: 'builtin',
	inputs: [],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [
		{ key: 'day', label: 'Trigger on weekdays', kind: 'options', default: 'Sunday', options: [{ label: 'Sunday', value: 'Sunday' }] }
	],
	sharedSettings: [{ key: 'retry', label: 'Retry on fail', kind: 'boolean' }]
} as unknown as Definition;

const PACK = {
	...SCHEDULE,
	type: 'pack.shop',
	displayName: 'Shop',
	description: 'Sends and reads orders.',
	category: 'Shop',
	subtitle: '{{ $parameter.operation }}: {{ $parameter.resource }}',
	parameters: [
		{ key: 'resource', label: 'Resource', kind: 'options', options: [{ label: 'Pesanan', value: 'order' }, { label: 'Pelanggan', value: 'customer' }] },
		{ key: 'operation', label: 'Operation', kind: 'options', options: [{ label: 'Kirim', value: 'send' }], displayOptions: { show: [{ key: 'resource', values: ['order'] }] } },
		{ key: 'operation', label: 'Operation', kind: 'options', options: [{ label: 'Sapa', value: 'send' }], displayOptions: { show: [{ key: 'resource', values: ['customer'] }] } },
		{ key: 'path', label: 'Path', kind: 'string' }
	]
} as unknown as Definition;

describe('localizeDefinitions', () => {
	it('leaves the catalogue alone in the language it is written in', () => {
		const definitions = [SCHEDULE];
		expect(localizeDefinitions(definitions, 'en')).toBe(definitions);
	});

	it('translates the words and never a stored value', () => {
		const [schedule] = localizeDefinitions([SCHEDULE], 'id');
		expect(schedule).toMatchObject({ type: 'kilasflow.schedule', displayName: 'Schedule', category: 'Trigger' });
		expect(schedule.parameters?.[0]).toMatchObject({ key: 'day', label: 'Pada hari', default: 'Sunday', options: [{ label: 'Minggu', value: 'Sunday' }] });
		expect(schedule.sharedSettings?.[0].label).toBe('Coba lagi kalau gagal');
		expect(SCHEDULE.parameters?.[0].label).toBe('Trigger on weekdays');
	});

	it('keeps a pack in its own words, except for what the server added to it', () => {
		const [pack] = localizeDefinitions([PACK], 'id');
		expect(pack.displayName).toBe('Shop');
		// "Path" is translated for the Webhook node only: it means something else here.
		expect(pack.parameters?.map((parameter) => parameter.label)).toEqual(['Bagian', 'Aksi', 'Aksi', 'Path']);
	});

	it('keeps the name of the node, and is found by the Indonesian word for it', () => {
		const entries = catalogEntries(localizeDefinitions([SCHEDULE, PACK], 'id'));
		for (const word of ['schedule', 'jadwal']) {
			expect(searchCatalog(entries, word).map((entry) => entry.displayName)).toEqual(['Schedule']);
		}
		expect(SCHEDULE.codex).toBeUndefined();
	});
});

describe('portWords', () => {
	const port = (name: string, displayName?: string) => ({ name, displayName, kind: 'main' }) as Port;

	it('writes the name of a slot the server gave no label as words', () => {
		const slot = (name: string, displayName?: string) => ({ name, kind: 'ai_any', ...(displayName ? { displayName } : {}) });
		expect([slot('embedding'), slot('vectorStore'), slot('model', 'Chat Model')].map((entry) => portWords(entry, 'en'))).toEqual(['Embedding', 'Vector store', 'Chat Model']);
	});

	it('names the branches the canvas and the engine name', () => {
		expect([port('true'), port('false'), port('0', 'Rule 2'), port('1', 'Fallback')].map((entry) => portWords(entry, 'id'))).toEqual(['ya', 'tidak', 'Aturan 2', 'Cadangan']);
		expect([port('true'), port('0', 'Rule 2')].map((entry) => portWords(entry, 'en'))).toEqual(['true', 'Rule 2']);
	});

	it('leaves a branch its author named', () => {
		expect(portWords(port('0', 'Week'), 'id')).toBe('Week');
		expect(portWords(port('0', 'Gold 2'), 'id')).toBe('Gold 2');
	});
});

describe('the line under a node in another language', () => {
	afterEach(() => setLocale('en'));
	const node = (parameters: Record<string, unknown>) => ({ id: 'n', name: 'n', type: 'pack.shop', typeVersion: 1, position: { x: 0, y: 0 }, parameters });

	it('is the choice as the panel writes it, for the resource chosen', () => {
		expect(nodeSubtitle(node({ resource: 'customer', operation: 'send' }), PACK)).toBe('send: customer');
		setLocale('id');
		expect(nodeSubtitle(node({ resource: 'customer', operation: 'send' }), PACK)).toBe('Sapa: Pelanggan');
		expect(nodeSubtitle(node({ resource: 'order', operation: 'send' }), PACK)).toBe('Kirim: Pesanan');
	});

	it('does not say the resource twice', () => {
		setLocale('id');
		const table = { ...PACK, subtitle: '{{ $parameter.resource }}/{{ $parameter.operation }}', parameters: [
			{ key: 'resource', label: 'Resource', kind: 'options', options: [{ label: 'Baris', value: 'row' }] },
			{ key: 'operation', label: 'Operation', kind: 'options', options: [{ label: 'Baris: tambah', value: 'insert' }] }
		] } as unknown as Definition;
		expect(nodeSubtitle(node({ resource: 'row', operation: 'insert' }), table)).toBe('Baris: tambah');
	});
});
