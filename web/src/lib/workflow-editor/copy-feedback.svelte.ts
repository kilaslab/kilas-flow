/** How long a control shows its tick before it reads as it did. */
export const COPY_FEEDBACK_MS = 2000;

/**
 * The moment of feedback after a copy, for a set of controls that each copy
 * something different: the chat's session chip and every reply's Copy button
 * share one, keyed by what was copied, so only the control that was used
 * shows its tick.
 *
 * The writer copies and says whether the text reached the clipboard. The dock
 * passes `copyToClipboard`, whose toast tells success and failure alike, the
 * way every copy in the app confirms (FEAT-3ykb4v), so a control never prints
 * its own "Copied" line: it only shows the tick, and only after a copy that
 * worked. A copy that failed clears any tick, since the toast already says it
 * failed.
 */
export class CopyFeedback {
	/** Which control shows its tick, while one does. */
	key = $state<string | null>(null);

	#write: (text: string) => Promise<boolean>;
	#holdMs: number;
	#timer: ReturnType<typeof setTimeout> | undefined;

	constructor(write: (text: string) => Promise<boolean>, holdMs = COPY_FEEDBACK_MS) {
		this.#write = write;
		this.#holdMs = holdMs;
	}

	/** Whether the control copying `key` shows its tick. */
	copied(key: string): boolean {
		return this.key === key;
	}

	async copy(key: string, text: string): Promise<boolean> {
		clearTimeout(this.#timer);
		let copied: boolean;
		try {
			copied = await this.#write(text);
		} catch {
			copied = false;
		}
		if (!copied) {
			this.clear();
			return false;
		}
		this.key = key;
		// Two copies can be in flight at once: the one that lands later starts
		// the only timer, so the earlier one's cannot end the newer tick early.
		clearTimeout(this.#timer);
		this.#timer = setTimeout(() => this.clear(), this.#holdMs);
		return true;
	}

	clear(): void {
		clearTimeout(this.#timer);
		this.key = null;
	}
}
