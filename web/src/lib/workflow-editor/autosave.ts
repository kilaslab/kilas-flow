/**
 * Saves the editor's draft by itself once the edits pause.
 *
 * Each save is a new revision. On an active workflow that revision is a draft:
 * the live version stays the one published until Publish latest, so saving by
 * itself never changes what production runs.
 */

/** How long the edits must pause before the draft saves. */
export const AUTOSAVE_DELAY_MS = 1500;

export class Autosave<T> {
	#timer: ReturnType<typeof setTimeout> | null = null;
	/** The draft the timer will send. */
	#scheduled: T | null = null;
	/** The draft the server last refused: sending it again would fail the same way. */
	#refused: T | null = null;
	/** A save is on its way; scheduling waits for its outcome. */
	#inFlight = false;
	/** The last schedule call made while a save was in flight, replayed once it ends. */
	#latest: { draft: T; ready: boolean } | null = null;

	/** `save` resolves true once the draft took, false when it was refused. */
	constructor(
		private readonly save: (draft: T) => Promise<boolean>,
		private readonly delay = AUTOSAVE_DELAY_MS
	) {}

	/** Restarts the wait for `draft`; `ready` false only cancels it. */
	schedule(draft: T, ready: boolean): void {
		this.cancel();
		// The outcome decides whether this draft may go again; the editor
		// reschedules before it is known, when its `saving` turns back.
		if (this.#inFlight) {
			this.#latest = { draft, ready };
			return;
		}
		if (!ready || draft === this.#refused) return;
		this.#scheduled = draft;
		this.#timer = setTimeout(() => {
			this.#timer = null;
			this.#scheduled = null;
			this.#inFlight = true;
			void this.save(draft)
				.then(
					(took) => {
						if (!took) this.#refused = draft;
					},
					() => {
						this.#refused = draft;
					}
				)
				.finally(() => {
					this.#inFlight = false;
					const latest = this.#latest;
					this.#latest = null;
					if (latest) this.schedule(latest.draft, latest.ready);
				});
		}, this.delay);
	}

	/** A save of `draft` the server refused, by hand or not: it waits for the next edit. */
	refuse(draft: T): void {
		this.#refused = draft;
		if (this.#scheduled === draft) this.cancel();
	}

	cancel(): void {
		if (this.#timer !== null) clearTimeout(this.#timer);
		this.#timer = null;
		this.#scheduled = null;
	}
}
