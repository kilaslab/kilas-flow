import { describe, expect, it } from 'vitest';

import { AGENT_CHOICE, chosenScopes, describeKey, describeScopes, READ_ONLY_CHOICE } from './key-scopes';

describe('what a key may do', () => {
	it('is said in one line, in one order', () => {
		expect(describeScopes(['workflow:run', 'workflow:write', 'workflow:read'])).toBe('reads workflows, changes them, runs them');
		expect(describeScopes(['workflow:read', 'workflow:activate'])).toBe('reads workflows, switches on the ones it made');
		expect(describeScopes(['workflow:read', 'datastore:read', 'datastore:write'])).toBe('reads workflows, reads data tables, changes their rows');
	});

	it('names the reading that comes with another scope', () => {
		expect(describeScopes(['workflow:run'])).toBe('reads workflows, runs them');
		expect(describeScopes(['datastore:write'])).toBe('reads data tables, changes their rows');
	});

	it('shows a scope it does not know as it is, and claims nothing beside it', () => {
		expect(describeScopes(['workflow:later'])).toBe('workflow:later');
	});

	it('tells a key without scopes, and one held to a workflow', () => {
		expect(describeKey({})).toBe('does everything in this workspace');
		expect(describeKey({ scopes: null })).toBe('does everything in this workspace');
		expect(describeKey({ scopes: ['workflow:run'], workflowId: 'wf_1' })).toBe('reads workflows, runs them · one workflow only');
	});
});

describe('the scopes of a new key', () => {
	it('always include reading workflows', () => {
		expect(chosenScopes(READ_ONLY_CHOICE)).toEqual(['workflow:read']);
	});

	it('let an agent build and run, and not switch on', () => {
		expect(chosenScopes(AGENT_CHOICE)).toEqual(['workflow:read', 'workflow:write', 'workflow:run']);
	});

	it('hold switching on only beside making, as it reaches only what the key made', () => {
		expect(chosenScopes({ ...READ_ONLY_CHOICE, activate: true })).toEqual(['workflow:read']);
		expect(chosenScopes({ ...AGENT_CHOICE, activate: true })).toContain('workflow:activate');
	});

	it('read the data tables they change', () => {
		expect(chosenScopes({ ...READ_ONLY_CHOICE, readTables: true })).toEqual(['workflow:read', 'datastore:read']);
		expect(chosenScopes({ ...READ_ONLY_CHOICE, writeTables: true })).toEqual(['workflow:read', 'datastore:read', 'datastore:write']);
	});
});
