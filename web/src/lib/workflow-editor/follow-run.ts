import { cancelExecution, getExecution } from '#lib/api/generated/executions/executions.js';
import { errorStatus, ServerUnreachableError } from '#lib/api/http.js';
import type { ExecutionResource } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { waitsForMemory, type ExecutionEvent } from './event-stream.svelte';
import { watchExecutionEvents } from './execution-watch';
import { statusLabel } from './run-words';
import { SHOWN_RUN } from './shown-run';

/**
 * How following a run ended. `asked`: it waits for the chat's reply, and the
 * Chat panel has it. `unanswerable`: it waits for a reply that nothing here
 * can send, so it was cancelled; `execution` is it after that. `stopped`: the
 * editor moved on to another run, or gave up on this one.
 */
export type RunOutcome =
	| { kind: 'finished'; execution: ExecutionResource }
	| { kind: 'asked'; execution: ExecutionResource }
	| { kind: 'unanswerable'; execution: ExecutionResource }
	| { kind: 'stopped' };

export type FollowOptions = {
	onEvent?: (event: ExecutionEvent) => void;
	/** What to say about the run while it goes on, and in the end. */
	onStatus?: (said: string) => void;
	/** The run as each look at it found it, for what it asks while it waits. */
	onExecution?: (execution: ExecutionResource) => void;
	/** Open the stream after this event: the pause of a run the chat resumes. */
	after?: number;
	/** The Chat panel started or answered the run, so its question is the panel's to answer. */
	chat?: boolean;
	/** False once the editor follows another run. */
	current: () => boolean;
};

export function isFinished(status: string): boolean {
	return ['succeeded', 'failed', 'cancelled'].includes(status);
}

function said(status: string, forMemory: boolean): string {
	if (status === 'succeeded') return m.workflows_run_succeeded();
	return forMemory && status === 'queued' ? m.executions_waiting_memory() : m.workflows_run_status({ status: statusLabel(status).toLowerCase() });
}

/** How long a run is followed with no answer about it: a line that drops, or a server that starts again, is back by then. */
const PATIENCE_MS = 5 * 60 * 1000;

/**
 * Whether a look at the run failed for a reason that says nothing about the
 * run: no answer, one from a server or a proxy that has none to give now, or a
 * session that ended. The host renews that, or the person signs in again
 * beside this page.
 */
function mayPass(error: unknown): boolean {
	const status = errorStatus(error);
	return error instanceof ServerUnreachableError || status === 401 || status === 429 || (status !== null && status >= 500);
}

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/**
 * Follows a queued or resumed run until it is over or asks the chat something.
 * One function for the dashboard and the embedded editor, so a chat behaves
 * the same in both.
 *
 * The live stream ends the wait the moment the run does, instead of up to a
 * poll later, and feeds the Chat panel its progress. The poll stays as the
 * fallback and as the source of truth. A run's own timeout is the runner's
 * business: the half hour here is only a stop for a poll that is never coming
 * back.
 */
export async function followRun(executionId: string, options: FollowOptions): Promise<RunOutcome> {
	const deadline = Date.now() + 30 * 60 * 1000;
	let forMemory = false;
	let paused: () => void = () => {};
	const pauseSeen = new Promise<void>((resolve) => (paused = resolve));
	const watch = watchExecutionEvents(
		executionId,
		(event) => {
			options.onEvent?.(event);
			if (event.type === 'execution.waiting') paused();
			if (event.type === 'execution.started') forMemory = waitsForMemory(event);
		},
		undefined,
		options.after ?? 0
	);
	let streamEnded = false;
	/** Since when the server has not answered. */
	let silentSince: number | null = null;
	const ended = watch.terminal.then(() => {
		streamEnded = true;
	});
	try {
		// A laptop that slept past the deadline is still told how the run ended,
		// once the server answers it again.
		while (options.current() && (Date.now() < deadline || silentSince !== null)) {
			// Once the stream has said the run ended, the trace may lag its
			// own event by a commit: poll briefly rather than race a promise
			// that is already settled, which would spin.
			await (streamEnded ? sleep(silentSince === null ? 250 : 1000) : Promise.race([sleep(1000), ended]));
			let signedOut = false;
			const response = await getExecution(executionId, SHOWN_RUN).catch((error: unknown) => {
				if (!mayPass(error)) throw error;
				signedOut = errorStatus(error) === 401;
			});
			if (!response) {
				// The run goes on without this page: it is asked again, not given up.
				silentSince ??= Date.now();
				if (Date.now() - silentSince > PATIENCE_MS) break;
				// Who must renew the session has been told where the request was refused.
				if (!signedOut) options.onStatus?.(m.workflows_run_no_answer());
				continue;
			}
			silentSince = null;
			if (response.status !== 200) throw new Error(m.workflows_unexpected_execution());
			const execution = response.data;
			options.onStatus?.(said(execution.status, forMemory));
			options.onExecution?.(execution);
			if (isFinished(execution.status)) return { kind: 'finished', execution };
			// Waiting for the chat's answer: the Chat panel shows the question
			// and its next message resumes the run.
			if (execution.status === 'waiting' && execution.waitingChatMessage !== undefined) {
				// Not the Chat panel's run (Execute with a chat message as its
				// sample input): nothing here can answer it, so it is cancelled
				// rather than left waiting until it expires.
				if (!options.chat) {
					const cancelled = await cancelExecution(executionId).catch(() => undefined);
					return { kind: 'unanswerable', execution: cancelled?.status === 202 ? { ...execution, status: cancelled.data.status } : execution };
				}
				// The stream gets a moment to deliver the pause itself, so the
				// panel knows where the run's answered part will start.
				await Promise.race([pauseSeen, sleep(2000)]);
				return { kind: 'asked', execution };
			}
		}
	} finally {
		watch.close();
	}
	return { kind: 'stopped' };
}
