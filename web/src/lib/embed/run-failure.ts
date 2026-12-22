import { message } from '#lib/api/http.js';
import { chatReplyTooLate } from '#lib/workflow-editor/chat.js';

/** The `error` event a failed run posts to the host page. */
export type RunFailure = { code: 'run-failed'; message: string };

/**
 * What the host is told of a run that ended in `error`, or null when nothing
 * failed. `unanswered` is the chat reply the server had not taken when it did.
 *
 * A reply refused because its question's limit passed is no failure: the Chat
 * panel sends the message again as a new run, and the host hears of that run.
 */
export function runFailure(error: unknown, unanswered?: { until?: string }): RunFailure | null {
	if (unanswered && chatReplyTooLate(error, unanswered.until)) return null;
	return { code: 'run-failed', message: message(error) };
}
