import { afterEach, describe, expect, it } from 'vitest';

import { WorkflowTriggerResourceProblem, type Node, type WorkflowTriggerResource } from '#lib/api/generated/models/index.js';
import { setLocale } from '#lib/paraglide/runtime.js';

import { syncTriggerStatuses, triggerNotes, triggerRefetchInterval, triggerStatusText, triggerTone } from './trigger-status.svelte.js';

const now = new Date('2026-12-24T09:00:00');
const at = (time: string) => new Date(`2026-12-24T${time}:00`).toISOString();
const connection = (over: Partial<WorkflowTriggerResource> = {}): WorkflowTriggerResource => ({ nodeId: 'in', nodeType: 'kilasflow.rabbitmqTrigger', kind: 'connection', state: 'ok', ...over });
const poll = (over: Partial<WorkflowTriggerResource> = {}): WorkflowTriggerResource => ({ nodeId: 'mail', nodeType: 'kilasflow.emailReadImap', kind: 'poll', state: 'ok', lastCheckAt: at('08:55'), nextCheckAt: at('09:05'), ...over });

afterEach(() => setLocale('en', { reload: false }));

describe('triggerTone', () => {
	it('tells one that starts nothing from one that has a problem and works', () => {
		expect(triggerTone(connection())).toBe('ok');
		expect(triggerTone(connection({ state: 'failing', problem: 'login_refused' }))).toBe('failing');
		expect(triggerTone(connection({ problem: 'partition_offline' }))).toBe('warning');
		expect(triggerTone(connection({ state: 'starting' }))).toBe('pending');
		expect(triggerTone(connection({ state: 'waiting' }))).toBe('pending');
		// It waits for a place, and gets none until somebody makes one.
		expect(triggerTone(connection({ state: 'waiting', problem: 'over_limit' }))).toBe('failing');
	});
});

describe('triggerStatusText', () => {
	it('says when a trigger that works last did', () => {
		expect(triggerStatusText(connection({ since: at('08:12') }), now)).toMatch(/^Connected since 0?8:12/);
		expect(triggerStatusText(poll(), now)).toMatch(/^Last checked at 0?8:55.*next check at 0?9:05/);
		expect(triggerStatusText(poll({ nextCheckAt: at('08:59') }), now)).toMatch(/^Last checked at 0?8:55[^,]*\.$/);
		expect(triggerStatusText(poll({ state: 'starting', lastCheckAt: undefined }), now)).toBe('Checking for the first time…');
		expect(triggerStatusText(connection({ since: new Date('2026-12-20T08:12:00').toISOString() }), now)).toContain('Dec 20');
	});

	it('says what is wrong and when it is tried again', () => {
		expect(triggerStatusText(poll({ state: 'failing', problem: 'login_refused' }), now)).toMatch(/^The login was refused\. Check the credential\. Next try at 0?9:05/);
		expect(triggerStatusText(connection({ state: 'failing', problem: 'not_found' }), now)).toMatch(/It keeps trying by itself\.$/);
		// One that works in part has nothing to try again.
		expect(triggerStatusText(connection({ problem: 'partition_offline' }), now)).not.toContain('trying');
	});

	it('has a sentence for every problem in both languages, and one for a problem it does not know', () => {
		for (const locale of ['en', 'id'] as const) {
			setLocale(locale, { reload: false });
			const other = triggerStatusText(poll({ state: 'failing', problem: 'other' }), now);
			for (const problem of Object.values(WorkflowTriggerResourceProblem)) {
				const text = triggerStatusText(poll({ state: 'failing', problem }), now);
				expect(text).not.toContain('_');
				if (problem !== 'other') expect(text).not.toBe(other);
			}
			expect(triggerStatusText(poll({ state: 'failing', problem: 'from_a_newer_server' as never }), now)).toBe(other);
		}
	});
});

describe('triggerNotes', () => {
	const nodes = [{ id: 'mail', name: 'Support mail' }, { id: 'in', name: 'Orders' }] as Node[];

	it('says when a workspace without runs left starts again, and not that it tries', () => {
		const limited = { state: 'failing', problem: 'monthly_limit', kind: 'call', lastCheckAt: undefined } as const;
		expect(triggerStatusText(poll({ ...limited, nextCheckAt: new Date('2027-01-01T00:00:00Z').toISOString() }), now)).toMatch(/^This workspace has used its runs for this month\. Starts again: .*(Jan|Dec)/);
		expect(triggerStatusText(poll({ ...limited, nextCheckAt: undefined }), now)).toBe('This workspace has used its runs for this month.');
	});

	it('names a problem of its own beside the used up month', () => {
		const limited = poll({ state: 'failing', problem: 'monthly_limit', ownProblem: 'login_refused', nextCheckAt: undefined });
		expect(triggerStatusText(limited, now)).toBe('This workspace has used its runs for this month. It also has a problem of its own: The login was refused. Check the credential.');
		const note = (trigger: WorkflowTriggerResource) => triggerNotes([trigger], nodes, now)[0];
		expect(note(limited).problem).toContain('The login was refused');
		expect(note(limited).key).not.toBe(note({ ...limited, ownProblem: undefined }).key);
	});

	it('lists only problems, those that start nothing first', () => {
		const notes = triggerNotes([connection({ problem: 'partition_offline' }), connection({ nodeId: 'fine' }), poll({ state: 'failing', problem: 'timeout' }), connection({ nodeId: 'gone', state: 'failing', problem: 'tls' })], nodes, now);
		expect(notes.map((note) => [note.nodeID, note.tone])).toEqual([['mail', 'failing'], ['gone', 'failing'], ['in', 'warning']]);
		expect(notes[0].name).toBe('Support mail');
		expect(notes[0].problem).toBe("The server doesn't answer in time.");
		expect(notes[1].name).toBe('A trigger that is no longer on the canvas');
	});

	it('keeps the key of a problem while its next try moves, and gives another problem another one', () => {
		const key = (over: Partial<WorkflowTriggerResource>) => triggerNotes([poll({ state: 'failing', problem: 'timeout', since: at('08:00'), ...over })], nodes, now)[0].key;
		expect(key({ nextCheckAt: at('09:30') })).toBe(key({}));
		expect(key({ problem: 'tls' })).not.toBe(key({}));
		expect(key({ since: at('08:30') })).not.toBe(key({}));
	});
});

it('asks more often while a trigger starts, and seldom where there is none', () => {
	expect(triggerRefetchInterval(undefined)).toBe(false);
	expect(triggerRefetchInterval([])).toBe(60_000);
	expect(triggerRefetchInterval([poll()])).toBe(10_000);
	expect(triggerRefetchInterval([poll(), connection({ state: 'starting' })])).toBe(2_000);
	expect(triggerRefetchInterval([connection({ state: 'waiting' })])).toBe(10_000);
});

it('writes only the triggers that changed', () => {
	const held = new Map<string, WorkflowTriggerResource>();
	syncTriggerStatuses(held, [poll(), connection()]);
	const before = held.get('in');
	syncTriggerStatuses(held, [poll({ state: 'failing', problem: 'timeout' }), connection()]);
	expect(held.get('in')).toBe(before);
	expect(held.get('mail')?.state).toBe('failing');
	syncTriggerStatuses(held, []);
	expect(held.size).toBe(0);
});
