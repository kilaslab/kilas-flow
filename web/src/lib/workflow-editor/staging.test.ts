import { describe, expect, it } from 'vitest';

import type { StagingNeedResource, StagingResource } from '#lib/api/generated/models/index.js';
import { canPromote, chosenByExpression, needKey, savedChoices, stageRequest, stagingChanges, unchosen } from './staging';

const nodes = [{ id: 'n1', name: 'Query' }];
const needs: StagingNeedResource[] = [
	{ kind: 'credential', id: 'db', name: 'Shop', nodes, using: 'db-test', usingName: 'Shop test', credentialType: 'postgres' },
	{ kind: 'dataTable', id: 'db', name: 'Orders', nodes },
	{ kind: 'workflow', id: 'child', name: 'Mail', nodes, using: 'child', usingName: 'Mail' },
	{ kind: 'collection', id: 'docs', name: 'docs', nodes },
	{ kind: 'shared', id: 'files', nodes },
	{ kind: 'dataTable', id: '', nodes }
];
const status = (over: Partial<StagingResource> = {}): StagingResource => ({
	workflowId: 'w',
	active: true,
	stageable: true,
	endpoints: [],
	notices: [],
	needs,
	latest: { id: 'v3', revision: 3 },
	staged: { id: 'v3', revision: 3 },
	production: { id: 'v2', revision: 2 },
	...over
});

describe('staging choices', () => {
	it('keeps what two kinds share an id for apart', () => {
		const choices = savedChoices(needs);
		expect(choices['credential:db']).toBe('db-test');
		expect(choices['dataTable:db']).toBe('');
		expect(Object.keys(choices)).not.toContain('dataTable:');
	});

	it('names what nobody has chosen, and not what an expression names', () => {
		expect(unchosen(needs, savedChoices(needs)).map(needKey)).toEqual(['dataTable:db', 'collection:docs', 'shared:files']);
		expect(unchosen(needs, { ...savedChoices(needs), 'collection:docs': '  ' }).map(needKey)).toContain('collection:docs');
		expect(chosenByExpression(needs)).toHaveLength(1);
	});

	it('sends each choice under its kind, and only what the revision uses', () => {
		const choices = { ...savedChoices(needs), 'dataTable:db': 'orders-test', 'collection:docs': ' docs-test ', 'shared:files': 'files', 'credential:gone': 'x' };
		expect(stageRequest('v3', needs, choices)).toEqual({
			versionId: 'v3',
			credentials: { db: 'db-test' },
			dataTables: { db: 'orders-test' },
			workflows: { child: 'child' },
			collections: { docs: 'docs-test' },
			allow: ['files']
		});
	});

	it('takes a shared thing back by leaving it off the list', () => {
		expect(stageRequest('v3', needs, { ...savedChoices(needs), 'shared:files': '' }).allow).toEqual([]);
	});
});

describe('staging actions', () => {
	it('has nothing to put on staging when it runs the newest revision with the same choices', () => {
		expect(stagingChanges(status(), savedChoices(needs))).toBe(false);
		expect(stagingChanges(status(), { ...savedChoices(needs), 'credential:db': 'db' })).toBe(true);
		expect(stagingChanges(status({ latest: { id: 'v4', revision: 4 } }), savedChoices(needs))).toBe(true);
		expect(stagingChanges(status({ active: false }), savedChoices(needs))).toBe(true);
	});

	it('promotes only what production does not run yet', () => {
		expect(canPromote(status())).toBe(true);
		expect(canPromote(status({ production: undefined }))).toBe(true);
		expect(canPromote(status({ production: { id: 'v3', revision: 3 } }))).toBe(false);
		expect(canPromote(status({ active: false }))).toBe(false);
		expect(canPromote(status({ staged: undefined, active: false }))).toBe(false);
	});
});
