import { describe, expect, it } from 'vitest';

import type { UpdatesOutputBody } from '#lib/api/generated/models/index.js';

import { updateState } from './server-updates.js';

const known: UpdatesOutputBody = {
	version: 'v0.1.0',
	release: true,
	automatic: false,
	newer: false,
	newest: 'v0.1.0',
	checkedAt: '2027-01-01T00:00:00Z',
	faults: [],
	changelog: ''
};
const fault = { id: 'GHSA-1', severity: 'high', summary: 'A fault', url: '' };

describe('updateState', () => {
	it.each([
		['nobody asked', { checkedAt: undefined, newer: true, faults: [fault] }, 'unchecked'],
		['a fault comes before a newer version', { newer: true, faults: [fault] }, 'faults'],
		['a newer version', { newer: true, faults: null }, 'newer'],
		['the newest', {}, 'newest'],
		['a build of main', { release: false }, 'not-a-release']
	] as const)('%s', (_, change, state) => {
		expect(updateState({ ...known, ...change, faults: change && 'faults' in change && change.faults ? [...change.faults] : null })).toBe(state);
	});
});
