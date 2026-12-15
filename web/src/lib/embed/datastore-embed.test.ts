import { readFileSync } from 'node:fs';

import { afterEach, describe, expect, it } from 'vitest';

import { setEmbedToken } from '#lib/api/http.js';
import { COMMAND_TYPE, isRefreshCommand, parseHostCommand, refreshReply, refuseOutsideEditor } from './commands';
import {
	SCOPE_DATASTORE_READ,
	SCOPE_DATASTORE_WRITE,
	acceptEmbedSession,
	scopeAllows,
	sessionSubject,
	subjectFields,
	type EmbedSession
} from './session.svelte';

// The embedded data table grid (FEAT-9ep5pw): the frame at
// /embed/datastores/{id} accepts a datastore session for exactly its table,
// and the workflow surfaces refuse a datastore session.

const ORIGIN = 'https://host.example';
const datastoreMessage = {
	type: 'kilasflow:embed-session',
	token: 'tok-ds',
	datastoreId: 'datastore_1',
	scopes: [SCOPE_DATASTORE_WRITE],
	branding: { name: 'Acme', accent: '#ff6600', theme: 'dark', radius: 4 }
};

afterEach(() => setEmbedToken(null));

describe('a datastore session at the grid', () => {
	it('is accepted for exactly the table the URL names, branding and all', () => {
		const attached: [string | null, string | null][] = [];
		const accepted = acceptEmbedSession(datastoreMessage, { kind: 'datastore', id: 'datastore_1' }, ORIGIN, (token, parent) =>
			attached.push([token, parent])
		);
		expect('session' in accepted).toBe(true);
		if (!('session' in accepted)) return;
		expect(accepted.session).toMatchObject({ token: 'tok-ds', workflowId: '', datastoreId: 'datastore_1', scopes: [SCOPE_DATASTORE_WRITE] });
		expect(accepted.session.branding).toMatchObject({ name: 'Acme', accent: '#ff6600', theme: 'dark', radius: 4 });
		expect(attached).toEqual([['tok-ds', ORIGIN]]);
		expect(sessionSubject(accepted.session)).toEqual({ kind: 'datastore', id: 'datastore_1' });
	});

	it('is refused for another table, for no table, for a workflow session and without a datastore scope', () => {
		const expected = { kind: 'datastore' as const, id: 'datastore_1' };
		const refusals = [
			{ ...datastoreMessage, datastoreId: 'datastore_2' },
			{ ...datastoreMessage, datastoreId: undefined },
			{ ...datastoreMessage, datastoreId: undefined, workflowId: 'wf-1', scopes: ['workflow:write'] },
			{ ...datastoreMessage, workflowId: 'wf-1' },
			{ ...datastoreMessage, scopes: ['workflow:read'] }
		];
		for (const message of refusals) {
			const attached: unknown[] = [];
			const answer = acceptEmbedSession(message, expected, ORIGIN, (token) => attached.push(token));
			expect('error' in answer, JSON.stringify(message)).toBe(true);
			expect('notSessionMessage' in answer).toBe(false);
			// A refused session never reaches the wire.
			expect(attached).toEqual([]);
		}
	});

	it('is refused by the workflow surfaces', () => {
		for (const message of [datastoreMessage, { ...datastoreMessage, datastoreId: undefined }]) {
			const answer = acceptEmbedSession(message, 'wf-1', ORIGIN, () => undefined);
			expect('error' in answer).toBe(true);
		}
		// The host SDK names the frame's own workflow on every session
		// message, a setSession swap included, so a datastore session can
		// arrive carrying workflowId: its datastore scope alone refuses it.
		for (const scopes of [[SCOPE_DATASTORE_READ], [SCOPE_DATASTORE_WRITE], ['workflow:read', SCOPE_DATASTORE_READ]]) {
			const attached: unknown[] = [];
			const answer = acceptEmbedSession(
				{ type: 'kilasflow:embed-session', token: 'tok-ds', workflowId: 'wf-1', scopes },
				'wf-1',
				ORIGIN,
				(token) => attached.push(token)
			);
			expect('error' in answer, scopes.join(',')).toBe(true);
			expect(attached).toEqual([]);
		}
		// A workflow session naming its workflow is still accepted.
		const named = acceptEmbedSession({ type: 'kilasflow:embed-session', token: 't', workflowId: 'wf-1', scopes: ['workflow:write'] }, 'wf-1', ORIGIN, () => undefined);
		expect('session' in named).toBe(true);
		// A workflow session without a workflowId (protocol v1) still opens its workflow.
		const legacy = acceptEmbedSession({ type: 'kilasflow:embed-session', token: 't', scopes: ['workflow:read'] }, 'wf-1', ORIGIN, () => undefined);
		expect('session' in legacy).toBe(true);
	});

	it('reads datastore:write as datastore:read, and nothing else as either', () => {
		const session = (scopes: string[]): EmbedSession => ({
			token: 't',
			workflowId: '',
			datastoreId: 'datastore_1',
			scopes,
			branding: {},
			locale: 'en',
			origin: ORIGIN,
			expiresAt: null
		});
		expect(scopeAllows(session([SCOPE_DATASTORE_WRITE]), SCOPE_DATASTORE_READ)).toBe(true);
		expect(scopeAllows(session([SCOPE_DATASTORE_READ]), SCOPE_DATASTORE_WRITE)).toBe(false);
		expect(scopeAllows(session(['workflow:write']), SCOPE_DATASTORE_READ)).toBe(false);
		expect(scopeAllows(session([SCOPE_DATASTORE_WRITE]), 'workflow:read')).toBe(false);
	});

	it('names its subject the way the host SDK reads it', () => {
		expect(subjectFields({ kind: 'datastore', id: 'datastore_1' })).toEqual({ datastoreId: 'datastore_1' });
		expect(subjectFields('wf-1')).toEqual({ workflowId: 'wf-1' });
	});
});

describe('the grid commands', () => {
	it('claims refresh and leaves it unknown to the editor', () => {
		const refresh = parseHostCommand({ type: COMMAND_TYPE, requestId: 'r1', command: 'refresh' });
		expect(refresh && isRefreshCommand(refresh)).toBe(true);
		const save = parseHostCommand({ type: COMMAND_TYPE, requestId: 'r2', command: 'save' });
		expect(save && isRefreshCommand(save)).toBe(false);
	});

	it('answers refresh with success only when the table was reread', () => {
		expect(refreshReply('r1', true)).toEqual({ requestId: 'r1', ok: true });
		expect(refreshReply('r1', false)).toMatchObject({ requestId: 'r1', ok: false, code: 'refresh-failed' });
	});

	it('wires the grid refresh outcome into the reply', () => {
		const embed = readFileSync(new URL('./embed-datastore.svelte', import.meta.url), 'utf8');
		expect(embed).toContain('return refreshReply(requestId, await grid.refresh());');
		const grid = readFileSync(new URL('../datastore/datastore-grid.svelte', import.meta.url), 'utf8');
		expect(grid).toContain('export async function refresh(): Promise<boolean>');
		expect(grid).toContain('return detailFailure === null && failure === null;');
	});

	it('answers the editor commands as unavailable on a grid', () => {
		const save = parseHostCommand({ type: COMMAND_TYPE, requestId: 'r2', command: 'save' })!;
		expect(refuseOutsideEditor(save, 'datastore')).toMatchObject({ requestId: 'r2', ok: false, code: 'unavailable', message: expect.stringMatching(/data table grid/) });
	});
});

describe('the embedded grid wiring', () => {
	const source = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8');

	it('is the dashboard grid with the column editor off and row writes on datastore:write', () => {
		const embed = source('./embed-datastore.svelte');
		expect(embed).toContain("import DatastoreGrid from '#lib/datastore/datastore-grid.svelte'");
		expect(embed).toContain('canManageColumns={false}');
		// Making a workflow is the dashboard's: no embed session may create one from a table.
		expect(embed).toContain('canCreateApi={false}');
		expect(embed).toContain('canWriteRows={canWrite}');
		expect(embed).toContain('scopeAllows(session, SCOPE_DATASTORE_WRITE)');
		// The dashboard renders the same component, so there is one grid.
		expect(source('../../routes/(dashboard)/datastores/[id]/+page.svelte')).toContain('<DatastoreGrid');
	});

	it('downloads a file cell on any session and uploads or clears one only on datastore:write', () => {
		const grid = source('../datastore/datastore-grid.svelte');
		// The cell's actions come from one gate, the grid's row-write one.
		expect(grid).toContain('fileCellActions(canWriteRows, file !== null, empty)');
		expect(grid).toContain('{#if actions.upload}');
		expect(grid).toContain('{#if actions.clear}');
		// The picker exists only where an upload may run, and the handlers check again.
		expect(grid).toMatch(/\{#if canWriteRows\}\s*<input bind:this=\{fileInput\} type="file"/);
		expect(grid).toContain('if (!canWriteRows || fileBusy !== null || !fileInput) return;');
	});

	it('opens only on a datastore session for the table the URL names', () => {
		const route = source('../../routes/embed/datastores/[id]/+page.svelte');
		expect(route).toContain('datastoreId={datastoreID}');
		expect(route).toContain('<EmbedDatastore {session} />');
	});
});
