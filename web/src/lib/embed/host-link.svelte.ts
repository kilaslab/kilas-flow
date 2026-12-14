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

import { setEmbedUnauthorizedListener } from '#lib/api/http.js';
import { COMMAND_RESULT_TYPE, parseHostCommand, refuseOutsideEditor } from './commands';
import type { EmbedSession } from './session.svelte';

/** Tells the host what happened, always to its exact origin, never '*'. */
export function notifyHost(session: EmbedSession, type: string, detail: Record<string, unknown> = {}): void {
	window.parent.postMessage({ type: `kilasflow:${type}`, workflowId: session.workflowId, ...detail }, session.origin);
}

/**
 * Keeps the channel open for as long as the calling component is mounted.
 *
 * Called from a component's script: it installs effects. `session` is read
 * through a getter because a token refresh swaps the session object while the
 * surface stays mounted, and the 401 latch re-arms on the new token exactly as
 * the editor's does.
 */
export function linkToHost(session: () => EmbedSession, surface: 'trace' | 'executions'): void {
	let unauthorizedAnnounced = false;
	$effect(() => {
		void session().token;
		unauthorizedAnnounced = false;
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
			const reply = refuseOutsideEditor(command, surface);
			window.parent.postMessage({ ...reply, type: COMMAND_RESULT_TYPE, workflowId: current.workflowId }, current.origin);
		}
		window.addEventListener('message', onMessage);

		return () => {
			setEmbedUnauthorizedListener(null);
			window.removeEventListener('message', onMessage);
		};
	});
}
