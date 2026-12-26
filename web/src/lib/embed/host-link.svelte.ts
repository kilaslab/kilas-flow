/**
 * The frame's half of the host channel for the surfaces that are not the
 * editor: the read-only trace of one run and the run list (FEAT-t58m89).
 *
 * The editor keeps its own wiring in embed-editor.svelte, because there every
 * command has something to do. Here none has, but the rest of protocol v2
 * still holds: events go to the host's verified origin and nowhere else, a
 * refused token is announced once, and every command is answered so no host
 * promise is left pending.
 */

import { untrack } from 'svelte';

import { setEmbedUnauthorizedListener } from '#lib/api/http.js';
import { COMMAND_RESULT_TYPE, parseHostCommand, refuseOutsideEditor, type CommandReply, type ParsedCommand } from './commands';
import { sessionSubject, subjectFields, type EmbedSession } from './session.svelte';

/**
 * Tells the host what happened, always to its exact origin, never '*'. Every
 * message names the frame's subject: `workflowId` from a workflow surface,
 * `datastoreId` from the data table grid.
 */
export function notifyHost(session: EmbedSession, type: string, detail: Record<string, unknown> = {}): void {
	window.parent.postMessage({ type: `kilasflow:${type}`, ...subjectFields(sessionSubject(session)), ...detail }, session.origin);
}

/**
 * Keeps the channel open for as long as the calling component is mounted.
 *
 * Called from a component's script: it installs effects. `session` is read
 * through a getter because a token refresh swaps the session object while the
 * surface stays mounted, and the 401 latch re-arms on the new token exactly as
 * the editor's does.
 */
export function linkToHost(
	session: () => EmbedSession,
	surface: 'trace' | 'executions' | 'datastore',
	/**
	 * The surface's own commands. It answers the commands it carries and
	 * returns null for the rest, which are refused as every non-editor
	 * surface refuses them.
	 */
	handle?: (command: ParsedCommand) => Promise<CommandReply> | null,
	/** Asks again for what only the ended session stood in the way of. */
	renewed?: () => void
): void {
	let unauthorizedAnnounced = false;
	let heldToken = untrack(() => session().token);
	$effect(() => {
		const token = session().token;
		unauthorizedAnnounced = false;
		if (token === heldToken) return;
		heldToken = token;
		untrack(() => renewed?.());
	});

	$effect(() => {
		setEmbedUnauthorizedListener(() => {
			if (unauthorizedAnnounced) return;
			unauthorizedAnnounced = true;
			notifyHost(session(), 'unauthorized');
		});

		// Both checks are load-bearing, as they are in the editor: the origin
		// is the parent the session came from, and only that window's
		// commands are answered.
		function onMessage(event: MessageEvent) {
			const current = session();
			if (event.origin !== current.origin || event.source !== window.parent) return;
			const command = parseHostCommand(event.data);
			if (!command) return;
			const answer = (reply: CommandReply) =>
				window.parent.postMessage({ ...reply, type: COMMAND_RESULT_TYPE, ...subjectFields(sessionSubject(current)) }, current.origin);
			const handled = handle?.(command) ?? null;
			if (handled) {
				void handled.then(answer, (error: unknown) =>
					answer({ requestId: command.requestId, ok: false, code: 'unavailable', message: error instanceof Error ? error.message : String(error) })
				);
				return;
			}
			answer(refuseOutsideEditor(command, surface));
		}
		window.addEventListener('message', onMessage);

		return () => {
			setEmbedUnauthorizedListener(null);
			window.removeEventListener('message', onMessage);
		};
	});
}
