/** How a copy to the clipboard ended. */
export type CopyOutcome = 'copied' | 'failed';

/** How long the confirmation stays before the control reads as it did. */
export const COPY_FEEDBACK_MS = 2000;

/**
 * A copy to the clipboard and the few seconds of feedback after it, for a set
 * of controls that each copy something different: the chat's session chip and
 * every message's Copy button share one, keyed by what was copied, so only the
 * control that was used says "Copied".
 *
 * A failure is named rather than ignored. A page served over plain HTTP has no
 * clipboard API at all, and saying "Copied" there would leave the person to
 * paste whatever was on the clipboard before.
 */
export class CopyFeedback {
	/** Which control the feedback is about, while there is any. */
	key = $state<string | null>(null);
	outcome = $state<CopyOutcome | null>(null);

	#write: (text: string) => Promise<void>;
	#holdMs: number;
	#timer: ReturnType<typeof setTimeout> | undefined;

	constructor(write: (text: string) => Promise<void> = (text) => navigator.clipboard.writeText(text), holdMs = COPY_FEEDBACK_MS) {
		this.#write = write;
		this.#holdMs = holdMs;
	}

	/** The outcome to show on the control copying `key`, or null for every other control. */
	for(key: string): CopyOutcome | null {
		return this.key === key ? this.outcome : null;
	}

	async copy(key: string, text: string): Promise<boolean> {
		clearTimeout(this.#timer);
		let copied: boolean;
		try {
			await this.#write(text);
			copied = true;
		} catch {
			copied = false;
		}
		this.key = key;
		this.outcome = copied ? 'copied' : 'failed';
		this.#timer = setTimeout(() => this.clear(), this.#holdMs);
		return copied;
	}

	clear(): void {
		clearTimeout(this.#timer);
		this.key = null;
		this.outcome = null;
	}
}
