/**
 * Stopping the run the page follows, also before the server has named it.
 *
 * A Stop pressed in that moment has nothing to cancel yet. It is kept until
 * the run has a name, and what the caller waits for is that cancel's own
 * answer: one that failed has to reach the button that says "Stopping…".
 */
export type RunStop = {
	/** A run was asked for and has no name yet. */
	begin(): void;
	/** The server named it. */
	named(executionID: string): void;
	/** Nothing is running any more. */
	ended(): void;
	/** Settles with the cancel, or as soon as the run ended without needing one. */
	stop(): Promise<void>;
};

export function createRunStop(cancel: (executionID: string) => Promise<void>): RunStop {
	let current: string | null = null;
	let waiting: { resolve: (cancelled: void | Promise<void>) => void }[] = [];

	const settle = (answer?: Promise<void>) => {
		const asked = waiting;
		waiting = [];
		for (const { resolve } of asked) resolve(answer);
	};

	return {
		begin() {
			settle();
			current = null;
		},
		named(executionID) {
			current = executionID;
			if (waiting.length > 0) settle(cancel(executionID));
		},
		ended() {
			settle();
			current = null;
		},
		stop() {
			if (current) return cancel(current);
			return new Promise<void>((resolve) => waiting.push({ resolve }));
		}
	};
}
