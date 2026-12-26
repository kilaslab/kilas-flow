/** The shortest time between two notices to the host that its session was refused. */
export const REANNOUNCE_MS = 10_000;

/**
 * Tells the host that the server refused the frame's session, and that again
 * while requests are still refused.
 *
 * Every request shares one token, so the first refusal says what the others of
 * that moment would repeat. A host whose own backend failed just then hands
 * nothing over, and it hears of the next save that was refused: told once, it
 * never asked again, and the edits in the frame could not be saved.
 *
 * A new session does not end the wait. One that is refused as well, from a host
 * that keeps a dead one or for a workflow that is gone, would be answered with
 * the next as fast as the host can make them.
 */
export function unauthorizedNotice(announce: () => void) {
	let last: number | null = null;
	let waiting: ReturnType<typeof setTimeout> | undefined;
	function say(): void {
		waiting = undefined;
		last = Date.now();
		announce();
	}
	return {
		refused(): void {
			if (waiting !== undefined) return;
			const since = last === null ? REANNOUNCE_MS : Date.now() - last;
			// A clock that was set back must not silence the frame.
			if (since < 0 || since >= REANNOUNCE_MS) say();
			else waiting = setTimeout(say, REANNOUNCE_MS - since);
		},
		/** The host handed over a new session, or the frame is gone: what waits to be said is no longer so. */
		settled(): void {
			clearTimeout(waiting);
			waiting = undefined;
		}
	};
}
