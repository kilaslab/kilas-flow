import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { ApiError, ServerUnreachableError } from '#lib/api/http.js';
import * as m from '#lib/paraglide/messages.js';

import type { ExecutionEvent } from './event-stream.svelte';

const api = vi.hoisted(() => ({ getExecution: vi.fn(), cancelExecution: vi.fn() }));
const stream = vi.hoisted(() => ({ watchExecutionEvents: vi.fn() }));
vi.mock('#lib/api/generated/executions/executions.js', () => api);
vi.mock('./execution-watch', () => stream);

import { followRun } from './follow-run';
import { RunLog } from './run-log.svelte';

let emit: (event: Partial<ExecutionEvent>) => void;
let end: () => void;
let closed: boolean;

/** The run's record, one answer per poll; the last one stays. */
function records(...answers: Record<string, unknown>[]) {
	let index = 0;
	api.getExecution.mockImplementation(async () => ({ status: 200, data: { id: 'ex_1', ...answers[Math.min(index++, answers.length - 1)] } }));
}

beforeEach(() => {
	vi.useFakeTimers();
	closed = false;
	stream.watchExecutionEvents.mockImplementation((_id: string, onEvent: (event: ExecutionEvent) => void) => {
		emit = (event) => onEvent(event as ExecutionEvent);
		return { terminal: new Promise<void>((resolve) => (end = resolve)), close: () => (closed = true) };
	});
});

afterEach(() => {
	vi.useRealTimers();
	vi.resetAllMocks();
});

const asking = { status: 'waiting', waitingChatMessage: 'Which size?' };

describe('followRun', () => {
	it('answers with the finished run, and stops listening', async () => {
		records({ status: 'running' }, { status: 'succeeded' });
		const said: string[] = [];
		const following = followRun('ex_1', { current: () => true, onStatus: (text) => said.push(text) });
		await vi.advanceTimersByTimeAsync(2000);
		expect(await following).toMatchObject({ kind: 'finished', execution: { status: 'succeeded' } });
		expect(said).toEqual([m.workflows_run_status({ status: 'running' }), m.workflows_run_succeeded()]);
		expect(closed).toBe(true);
	});

	it('says why a run is in the queue again', async () => {
		records({ status: 'queued' }, { status: 'queued' }, { status: 'running' }, { status: 'succeeded' });
		const said: string[] = [];
		const following = followRun('ex_1', { current: () => true, onStatus: (text) => said.push(text) });
		await vi.advanceTimersByTimeAsync(1100);
		emit({ type: 'execution.started', status: 'queued', data: { recovered: true } });
		await vi.advanceTimersByTimeAsync(1000);
		emit({ type: 'execution.started', status: 'running', data: { recovered: true } });
		await vi.advanceTimersByTimeAsync(2100);
		await following;
		expect(said).toEqual([m.workflows_run_status({ status: 'queued' }), m.executions_waiting_memory(), m.workflows_run_status({ status: 'running' }), m.workflows_run_succeeded()]);
	});

	it('goes on asking after a look that got no answer, and has the run\'s end', async () => {
		const answers: (() => unknown)[] = [
			() => ({ status: 200, data: { id: 'ex_1', status: 'running' } }),
			() => Promise.reject(new ServerUnreachableError(new TypeError('Failed to fetch'))),
			() => Promise.reject(new ApiError(502, 'Bad Gateway')),
			() => ({ status: 200, data: { id: 'ex_1', status: 'succeeded' } })
		];
		api.getExecution.mockImplementation(async () => answers.shift()!());
		const said: string[] = [];
		const following = followRun('ex_1', { current: () => true, onStatus: (text) => said.push(text) });
		await vi.advanceTimersByTimeAsync(4100);
		expect(await following).toMatchObject({ kind: 'finished', execution: { status: 'succeeded' } });
		expect(said).toEqual([m.workflows_run_status({ status: 'running' }), m.workflows_run_no_answer(), m.workflows_run_no_answer(), m.workflows_run_succeeded()]);
	});

	it('goes on after the session was renewed in the middle of the run', async () => {
		const answers: (() => unknown)[] = [
			() => ({ status: 200, data: { id: 'ex_1', status: 'running' } }),
			() => Promise.reject(new ApiError(401, 'the embed session has expired')),
			() => Promise.reject(new ApiError(401, 'the embed session has expired')),
			() => ({ status: 200, data: { id: 'ex_1', status: 'succeeded' } })
		];
		api.getExecution.mockImplementation(async () => answers.shift()!());
		const said: string[] = [];
		const following = followRun('ex_1', { current: () => true, onStatus: (text) => said.push(text) });
		await vi.advanceTimersByTimeAsync(4100);
		expect(await following).toMatchObject({ kind: 'finished', execution: { status: 'succeeded' } });
		expect(said).toEqual([m.workflows_run_status({ status: 'running' }), m.workflows_run_succeeded()]);
	});

	it('has the end of a run that a laptop slept through, once the session is renewed', async () => {
		records({ status: 'running' });
		const following = followRun('ex_1', { current: () => true });
		await vi.advanceTimersByTimeAsync(1100);
		vi.setSystemTime(Date.now() + 8 * 3_600_000);
		const answers: (() => unknown)[] = [
			() => Promise.reject(new ApiError(401, 'the embed session has expired')),
			() => Promise.reject(new ApiError(401, 'the embed session has expired')),
			() => ({ status: 200, data: { id: 'ex_1', status: 'succeeded' } })
		];
		api.getExecution.mockImplementation(async () => answers.shift()!());
		await vi.advanceTimersByTimeAsync(3100);
		expect(await following).toMatchObject({ kind: 'finished', execution: { status: 'succeeded' } });
	});

	it('gives up on a server that stays away, and at once on a run it may not read', async () => {
		api.getExecution.mockRejectedValue(new ServerUnreachableError(new TypeError('Failed to fetch')));
		const following = followRun('ex_1', { current: () => true });
		// The stream said the run ended: the looks must not turn into a tight loop.
		end();
		await vi.advanceTimersByTimeAsync(60_000);
		expect(api.getExecution.mock.calls.length).toBeLessThanOrEqual(61);
		await vi.advanceTimersByTimeAsync(5 * 60_000);
		expect(await following).toEqual({ kind: 'stopped' });
		expect(closed).toBe(true);

		api.getExecution.mockRejectedValue(new ApiError(404, 'Not found'));
		const refused = expect(followRun('ex_1', { current: () => true })).rejects.toThrow('Not found');
		await vi.advanceTimersByTimeAsync(1100);
		await refused;
	});

	it('shows a run that waits for a person as it is read, and keeps following it', async () => {
		records({ status: 'waiting', waitingQuestion: 'Refund?', resumeUrl: '/form-waiting/t' }, { status: 'running' }, { status: 'succeeded' });
		const log = new RunLog();
		const asked: (string | undefined)[] = [];
		const following = followRun('ex_1', {
			current: () => true,
			onExecution: (execution) => {
				log.watch(execution);
				asked.push(log.asking?.question);
			}
		});
		await vi.advanceTimersByTimeAsync(3100);
		expect(await following).toMatchObject({ kind: 'finished' });
		expect(asked).toEqual(['Refund?', undefined, undefined]);
	});

	it('hands the Chat panel its run back at a question, once the stream has delivered the pause', async () => {
		records(asking);
		const seen: string[] = [];
		const following = followRun('ex_1', { current: () => true, chat: true, after: 7, onEvent: (event) => seen.push(event.type) });
		let settled = false;
		void following.then(() => (settled = true));
		await vi.advanceTimersByTimeAsync(1100);
		expect(settled).toBe(false);
		emit({ id: 9, type: 'execution.waiting' });
		await vi.advanceTimersByTimeAsync(0);
		expect(await following).toMatchObject({ kind: 'asked', execution: { waitingChatMessage: 'Which size?' } });
		expect(seen).toEqual(['execution.waiting']);
		expect(stream.watchExecutionEvents.mock.calls[0][3]).toBe(7);
		expect(api.cancelExecution).not.toHaveBeenCalled();
	});

	it('cancels a question the Chat panel cannot answer', async () => {
		records(asking);
		api.cancelExecution.mockResolvedValue({ status: 202, data: { id: 'ex_1', status: 'cancelled' } });
		const following = followRun('ex_1', { current: () => true });
		await vi.advanceTimersByTimeAsync(1000);
		expect(await following).toMatchObject({ kind: 'unanswerable', execution: { status: 'cancelled' } });
		expect(api.cancelExecution).toHaveBeenCalledWith('ex_1');
	});

	it('goes on following a run that waits on anything else', async () => {
		records({ status: 'waiting' }, { status: 'waiting' }, { status: 'succeeded' });
		const following = followRun('ex_1', { current: () => true });
		await vi.advanceTimersByTimeAsync(3000);
		expect((await following).kind).toBe('finished');
		expect(api.cancelExecution).not.toHaveBeenCalled();
	});

	it('stops when the editor follows another run', async () => {
		records({ status: 'running' });
		let current = true;
		const following = followRun('ex_1', { current: () => current });
		await vi.advanceTimersByTimeAsync(1000);
		current = false;
		end();
		await vi.advanceTimersByTimeAsync(1000);
		expect(await following).toEqual({ kind: 'stopped' });
		expect(closed).toBe(true);
	});
});
