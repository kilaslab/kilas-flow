/** How long the host is left alone with a refusal before the next one is announced. */
export const REANNOUNCE_MS = 10_000;

/**
 * Tells the host that the server refused the frame's session, and that again
 * when no new session has come and more is refused later on.
 *
 * Every request shares one token, so the first refusal says what the others of
 * that moment would repeat. A host whose own backend failed just then hands
 * nothing over, and it hears of the next save that was refused: told once, it
 * never asked again, and the edits in the frame could not be saved.
 */
export function unauthorizedNotice(announce: () => void, now: () => number = Date.now) {
	let last: number | null = null;
	return {
		refused(): void {
			if (last !== null && now() - last < REANNOUNCE_MS) return;
			last = now();
			announce();
		},
		/** The host handed over a new session. */
		renewed(): void {
			last = null;
		}
	};
}
