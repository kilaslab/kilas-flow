/** How long after the button turned a press still counts as meant for what it was. */
export const PRESS_GUARD_MS = 500;

/**
 * For the one button that is Execute, and Stop while a run goes.
 *
 * The second press of a double click on Execute landed on Stop and cancelled
 * the run it had just started, so a second press is never taken. A Stop that
 * landed just after the run had ended started another one, with its mails and
 * payments, so for a moment after the end no press starts anything. A press
 * from the keyboard does not say that it is the second one: it waits both ways.
 */
export type PressGuard = {
	/** Tells the guard whether the button stops a run now. */
	turned(stops: boolean): void;
	/** Whether this press is one to act on. */
	takes(event: { detail: number }): boolean;
};

export function createPressGuard(clock: () => number = () => performance.now(), hold = PRESS_GUARD_MS): PressGuard {
	let stops = false;
	let turnedAt = -Infinity;
	return {
		turned(next) {
			if (next !== stops) turnedAt = clock();
			stops = next;
		},
		takes(event) {
			if (event.detail > 1) return false;
			const settled = clock() - turnedAt >= hold;
			return settled || (stops && event.detail === 1);
		}
	};
}
