import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Definition, Node as WorkflowNode } from '#lib/api/generated/models/index.js';

import {
	defaultSampleInput,
	parseSampleInput,
	SAMPLE_INPUT_STORAGE_LIMIT,
	sampleInputTrigger,
	storedSampleInput,
	storeSampleInput
} from './sample-input';

const webhook: Definition = {
	type: 'pack.webhook',
	version: 1,
	displayName: 'Webhook',
	category: 'Triggers',
	group: ['trigger'],
	source: 'builtin',
	inputs: [],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: [],
	webhook: { name: 'default' }
};
const schedule: Definition = { ...webhook, type: 'kilasflow.schedule', displayName: 'Schedule', webhook: undefined };
const set: Definition = { ...webhook, type: 'kilasflow.set', displayName: 'Set', group: ['transform'], webhook: undefined, inputs: [{ name: 'main', kind: 'main' }] };
const definitions = [webhook, schedule, set];

function node(id: string, type: string): WorkflowNode {
	return { id, name: `${id} name`, type, typeVersion: 1, position: { x: 0, y: 0 } };
}

describe('sampleInputTrigger', () => {
	it('asks for a sample when the only trigger is a webhook', () => {
		const nodes = [node('hook', 'pack.webhook'), node('step', 'kilasflow.set')];
		expect(sampleInputTrigger(nodes, definitions, undefined, undefined)?.id).toBe('hook');
	});

	it('asks for the trigger Execute names, and only when that one is a webhook', () => {
		const nodes = [node('hook', 'pack.webhook'), node('nightly', 'kilasflow.schedule')];
		expect(sampleInputTrigger(nodes, definitions, 'hook', undefined)?.id).toBe('hook');
		expect(sampleInputTrigger(nodes, definitions, 'nightly', undefined)).toBeUndefined();
	});

	it('does not ask when several triggers run together', () => {
		const nodes = [node('hook', 'pack.webhook'), node('nightly', 'kilasflow.schedule')];
		expect(sampleInputTrigger(nodes, definitions, undefined, undefined)).toBeUndefined();
	});

	it('does not ask for a trigger that is not a webhook', () => {
		expect(sampleInputTrigger([node('nightly', 'kilasflow.schedule')], definitions, undefined, undefined)).toBeUndefined();
	});

	it('does not ask when the trigger has pinned data, which already is its output', () => {
		const nodes = [node('hook', 'pack.webhook')];
		expect(sampleInputTrigger(nodes, definitions, undefined, { 'hook name': [{ json: {} }] })).toBeUndefined();
		expect(sampleInputTrigger(nodes, definitions, undefined, { other: [] })?.id).toBe('hook');
	});
});

describe('parseSampleInput', () => {
	it('starts from a request with headers, query and body', () => {
		expect(parseSampleInput(defaultSampleInput())).toEqual({ value: { headers: {}, query: {}, body: {} } });
	});

	it('takes one JSON object', () => {
		expect(parseSampleInput('{"body":{"order":42}}')).toEqual({ value: { body: { order: 42 } } });
	});

	it('refuses empty text, broken JSON and anything but an object', () => {
		expect(parseSampleInput('  ').error).toBeTruthy();
		expect(parseSampleInput('{"body":').error).toBeTruthy();
		for (const text of ['[]', '"text"', '42', 'null']) expect(parseSampleInput(text).error).toBeTruthy();
	});
});

describe('stored samples', () => {
	let store: Map<string, string>;

	beforeEach(() => {
		store = new Map();
		vi.stubGlobal('localStorage', {
			getItem: (key: string) => store.get(key) ?? null,
			setItem: (key: string, value: string) => void store.set(key, value),
			removeItem: (key: string) => void store.delete(key)
		});
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('keeps the last sample per workflow and trigger', () => {
		storeSampleInput('wf1', 'Webhook', '{"body":1}');
		expect(storedSampleInput('wf1', 'Webhook')).toBe('{"body":1}');
		expect(storedSampleInput('wf1', 'Other')).toBeUndefined();
		expect(storedSampleInput('wf2', 'Webhook')).toBeUndefined();
	});

	it('does not keep a sample over the limit, or one for an unsaved workflow', () => {
		storeSampleInput('wf1', 'Webhook', 'x'.repeat(SAMPLE_INPUT_STORAGE_LIMIT + 1));
		storeSampleInput('', 'Webhook', '{}');
		expect(store.size).toBe(0);
	});

	it('treats a storage that refuses as nothing kept', () => {
		vi.stubGlobal('localStorage', {
			getItem: () => {
				throw new Error('denied');
			},
			setItem: () => {
				throw new Error('full');
			}
		});
		expect(() => storeSampleInput('wf1', 'Webhook', '{}')).not.toThrow();
		expect(storedSampleInput('wf1', 'Webhook')).toBeUndefined();
	});
});
