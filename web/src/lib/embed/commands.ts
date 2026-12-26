/**
 * Host → editor commands, embed protocol v2.
 *
 * The frame half only parses and shapes; embed-editor.svelte owns what a
 * command actually does, because that is where the editor instance, the
 * scopes and the failure banners live. Parsing is strict — a message that is
 * not a well-formed command of ours is ignored outright, so a host page's
 * stray postMessage never invents a reply — but a *recognized* request with a
 * command the frame does not carry is answered, because the host is waiting
 * on a promise for exactly that request id.
 */

import type { RunSkip } from '#lib/workflow-editor/run-trigger.js';

export const COMMAND_TYPE = 'kilasflow:command';
export const COMMAND_RESULT_TYPE = 'kilasflow:command-result';

export type HostCommand =
	| { command: 'save'; requestId: string }
	| { command: 'run'; requestId: string }
	| { command: 'focusNode'; requestId: string; nodeId: string };

/** A well-formed request naming a command this frame does not carry. */
export type UnknownCommand = { command: 'unknown'; requestId: string; name: string };

export type ParsedCommand = HostCommand | UnknownCommand;

/** Why a command was refused, as the host's `code` reads it. */
export type CommandFailureCode =
	| 'unknown-command'
	| 'not-ready'
	| 'forbidden'
	| 'unknown-node'
	| 'save-failed'
	| 'conflict'
	| 'run-failed'
	| 'refresh-failed'
	| 'unavailable';

export type CommandReply =
	| { requestId: string; ok: true; saved?: boolean; dirty?: boolean; revision?: number; executionId?: string | null; status?: string }
	| { requestId: string; ok: false; code: CommandFailureCode; message?: string; dirty?: boolean; executionId?: string | null };

/**
 * Reads one host command off a message's data.
 *
 * Returns `null` for anything that is not ours to answer: a message of
 * another type is another protocol's business, and a missing or empty request
 * id has no promise to resolve.
 */
export function parseHostCommand(data: unknown): ParsedCommand | null {
	if (!data || typeof data !== 'object') return null;
	const raw = data as Record<string, unknown>;
	if (raw.type !== COMMAND_TYPE) return null;
	const requestId = typeof raw.requestId === 'string' ? raw.requestId : '';
	if (!requestId) return null;

	switch (raw.command) {
		case 'save':
		case 'run':
			return { command: raw.command, requestId };
		case 'focusNode':
			return typeof raw.nodeId === 'string' && raw.nodeId !== '' ? { command: 'focusNode', requestId, nodeId: raw.nodeId } : null;
		default:
			return { command: 'unknown', requestId, name: typeof raw.command === 'string' ? raw.command : '' };
	}
}

/**
 * The answer to a host whose run the editor did not start, with the reason.
 *
 * Passed on as `ok` with no execution, it read as a run that started.
 */
export function refuseRun(requestId: string, reason: 'forbidden' | Exclude<RunSkip, 'unsaved'>): CommandReply {
	const refused = (code: CommandFailureCode, message: string): CommandReply => ({ requestId, ok: false, code, message });
	switch (reason) {
		case 'forbidden':
			return refused('forbidden', 'This session carries no workflow:run scope.');
		case 'hidden':
			return refused(
				'unavailable',
				'This session was minted with branding.hideRun, so its editor starts no run. Start it from your server, or mint the session without hideRun.'
			);
		case 'running':
			return refused('not-ready', 'The editor is still following another run of this workflow.');
		case 'previewing':
			return refused('not-ready', 'The user is looking at an earlier version of this workflow, and the editor runs only the latest. Ask again when they have left it.');
	}
}

/**
 * The answer a frame that is not the editor gives every command.
 *
 * A trace and a run list carry no canvas, so `save`, `run` and `focusNode`
 * have nothing to act on there. They are still answered — the host's SDK
 * holds a promise for each request id, and `run` has no default timeout, so
 * a command a trace ignored would leave that promise pending for as long as
 * the page lives. `unavailable` tells the host the frame heard it and which
 * end the refusal came from.
 */
export function refuseOutsideEditor(command: ParsedCommand, surface: 'trace' | 'executions' | 'datastore'): CommandReply {
	const where =
		surface === 'trace' ? 'a read-only trace of one run' : surface === 'executions' ? 'the run list' : 'a data table grid';
	const name = command.command === 'unknown' ? command.name : command.command;
	return {
		requestId: command.requestId,
		ok: false,
		code: command.command === 'unknown' ? 'unknown-command' : 'unavailable',
		message: `This frame shows ${where}, which has no '${name}' command.`
	};
}

/**
 * Whether a parsed command is the data table grid's `refresh` (FEAT-9ep5pw).
 *
 * The grid's one command is not in `HostCommand`, which is the editor's
 * vocabulary: the parser reads it as a well-formed unknown command, and the
 * grid claims it by name, so the editor keeps answering `refresh` as unknown.
 */
export function isRefreshCommand(command: ParsedCommand): command is UnknownCommand & { name: 'refresh' } {
	return command.command === 'unknown' && command.name === 'refresh';
}

/**
 * The grid's answer to `refresh`: success only when the table's definition
 * and its first page were both reread. A reread that failed is on the grid's
 * screen already; the host hears it as `refresh-failed`, not as success.
 */
export function refreshReply(requestId: string, reread: boolean): CommandReply {
	return reread
		? { requestId, ok: true }
		: { requestId, ok: false, code: 'refresh-failed', message: 'The data table could not be reread; the grid shows why.' };
}
